package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"media-fetcher/core/booksource"
	"media-fetcher/core/downloader"
	"media-fetcher/core/media"
	"media-fetcher/pkg/fsutil"
)

func handleBook(ctx context.Context, args []string) (runErr error) {
	if len(args) == 0 || args[0] != "inspect" && args[0] != "download" && args[0] != "search" {
		return errors.New("用法：book inspect|download|search -source RULE.json [选项] <URL或关键词>")
	}
	action := args[0]
	ctx = downloader.NewBudget(0).Task(ctx, downloader.MaxTaskConnections, true, 0)
	fs := flag.NewFlagSet("book "+action, flag.ContinueOnError)
	rule := fs.String("source", "", "本地书源 JSON")
	output := fs.String("output", ".", "输出目录")
	format := fs.String("format", "epub", "归档格式 epub/txt/md/docx")
	chapters := fs.String("chapters", "", "章节序号或区间，例如 1,4-7")
	resume := fs.Bool("resume", false, "保留并恢复已完成章节")
	exportPartial := fs.Bool("export-partial", false, "部分章节失败时显式将已获取章节导出为选集（默认不导出）")
	allowTun := fs.Bool("allow-tun-fakeip", false, "允许该书源域名在 TUN Fake IP（198.18.0.0/15）环境下访问")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *rule == "" || fs.NArg() != 1 {
		return errors.New("请提供本地书源和作品链接")
	}
	info, err := os.Stat(*rule)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("书源须为普通配置文件")
	}
	file, err := os.Open(*rule)
	if err != nil {
		return err
	}
	source, err := booksource.LoadWithOptions(file, booksource.Options{AllowTunFakeIP: *allowTun})
	file.Close()
	if err != nil {
		return err
	}
	if action == "search" {
		hits, err := source.Search(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(hits)
	}
	if action == "inspect" {
		book, err := source.Inspect(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(book)
	}
	out, err := filepath.Abs(*output)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(out, 0755); err != nil {
		return err
	}
	if *resume {
		work, cleanup, err := resumeWorkspace(append([]string{"book"}, args...), out)
		if err != nil {
			return err
		}
		defer func() { cleanup(runErr == nil) }()
		ctx = downloader.WithWorkspace(ctx, work)
	}
	book, err := source.Inspect(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	ids, err := selectBookChapters(ctx, source.Revision(), book, *chapters)
	if err != nil {
		return err
	}
	archiveCtx := ctx
	if *exportPartial && !downloader.PersistentWorkspace(archiveCtx) {
		tmpWork, err := os.MkdirTemp("", "mfetch-book-partial-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmpWork)
		archiveCtx = downloader.WithWorkspace(archiveCtx, tmpWork)
	}
	path, err := media.ArchiveBookSource(archiveCtx, source, book, ids, out, *format, func(p media.BookArchiveProgress) {
		if p.Publishing {
			fmt.Fprintf(os.Stderr, "正在生成最终文档（已成功 %d / %d 章）...\n", p.Ready, p.Total)
			return
		}
		if p.Ready > 0 && (p.Ready == p.Total || p.Ready%10 == 0) {
			fmt.Fprintf(os.Stderr, "已成功 %d / %d 章\n", p.Ready, p.Total)
		}
	})
	if err != nil {
		var bf *media.BookArchiveFailure
		if errors.As(err, &bf) && bf.Ready > 0 {
			if *exportPartial {
				fmt.Fprintf(os.Stderr, "%s，正在按 -export-partial 要求导出已获取的 %d 章为选集...\n", bf.UserMessage(), bf.Ready)
				exported, count, exportErr := media.ExportCachedBookArchive(archiveCtx, source, book, ids, out, *format, nil)
				if exportErr != nil {
					return fmt.Errorf("导出已获取章节失败: %w（原始原因：%v）", exportErr, bf)
				}
				fmt.Fprintf(os.Stderr, "已将已获取的 %d / %d 章导出为选集（跳过 %d 章未获取）\n", count, bf.Total, bf.Total-count)
				fmt.Fprintln(os.Stdout, exported)
				return nil
			}
			return fmt.Errorf("%s（未自动生成不完整成品；如需将已获取章节导出为选集，请显式附加 -export-partial）：%w", bf.UserMessage(), bf)
		}
		return err
	}
	fmt.Fprintln(os.Stdout, path)
	return nil
}

type bookSelection struct {
	Book, Revision string
	IDs            []string
}

func selectBookChapters(ctx context.Context, revision string, book booksource.Book, requested string) ([]string, error) {
	current := bookSelection{Book: book.ID, Revision: revision}
	var path string
	if downloader.PersistentWorkspace(ctx) {
		dir, _, err := downloader.ResourceWorkspace(ctx, "booksource-selection")
		if err != nil {
			return nil, err
		}
		path = filepath.Join(dir, "selection.json")
		file, err := os.Open(path)
		if err == nil {
			raw, err := io.ReadAll(io.LimitReader(file, (384<<10)+1))
			file.Close()
			if err != nil || len(raw) > 384<<10 || json.Unmarshal(raw, &current) != nil ||
				current.Book != book.ID || current.Revision != revision || len(current.IDs) == 0 || len(current.IDs) > len(book.Chapters) {
				return nil, errors.New("书源、作品或选章快照已变化")
			}
			return current.IDs, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	picks := map[int]bool{}
	if requested != "" {
		for _, part := range strings.Split(requested, ",") {
			first, last, hasRange := strings.Cut(strings.TrimSpace(part), "-")
			from, err := strconv.Atoi(first)
			to := from
			if hasRange && err == nil {
				to, err = strconv.Atoi(last)
			}
			if err != nil || from < 1 || to < from || to > len(book.Chapters) {
				return nil, errors.New("章节序号或区间无效")
			}
			for n := from; n <= to; n++ {
				picks[n] = true
			}
		}
	}
	for i, ch := range book.Chapters {
		if len(picks) > 0 && !picks[i+1] {
			continue
		}
		if ch.Locked || ch.ID == "" {
			if len(picks) > 0 {
				return nil, fmt.Errorf("第 %d 章不可下载", i+1)
			}
			continue
		}
		current.IDs = append(current.IDs, ch.ID)
	}
	if len(current.IDs) == 0 {
		return nil, errors.New("没有可下载的章节")
	}
	if path == "" {
		return current.IDs, nil
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".selection-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(current)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return current.IDs, fsutil.PublishFile(file.Name(), path, fsutil.StrategyCreateNew)
}

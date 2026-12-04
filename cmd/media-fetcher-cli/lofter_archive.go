package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/media"
	"media-fetcher/pkg/fsutil"
)

func downloadLofterArchive(ctx context.Context, ext extractor.Extractor, parsed *extractor.MediaInfo, dir, format, save, works string, creds *auth.CredentialService) error {
	if save != "separate" && save != "merge" {
		return errors.New("无效的合集保存方式")
	}
	opt := media.LofterArchiveOptions{Format: format, Merge: save == "merge"}
	var err error
	opt.WorkIDs, err = lofterArchiveSelection(ctx, parsed, opt, works)
	if err != nil {
		return err
	}
	fetch := media.LofterImageDownloader(creds.GetAnonymousClient(lofter.SiteID))
	skipped := 0
	result, err := media.ArchiveLofter(ctx, ext, parsed, dir, opt, fetch, func(out media.LofterArchiveOutput) {
		fmt.Println("下载完成:", out.Path)
	}, func(id string, failure error) {
		if failure == nil {
			skipped++
		} else {
			fmt.Fprintln(os.Stderr, "作品未能归档：", id)
		}
	}, nil)
	if parsed.LofterCollection != nil {
		if format == "images" && err == nil && result.Succeeded == 0 {
			fmt.Println("没有可下载的图片")
		} else if skipped > 0 {
			fmt.Printf("已跳过 %d 篇无图作品\n", skipped)
		}
		fmt.Printf("归档结果：成功 %d 篇，失败 %d 篇，未完成 %d 篇\n", result.Succeeded, result.Failed, result.Pending)
	}
	if result.CoverUnavailable {
		fmt.Fprintln(os.Stderr, "合集封面不可用，已保存正文。")
	}
	return err
}

func lofterArchiveSelection(ctx context.Context, parsed *extractor.MediaInfo, opt media.LofterArchiveOptions, requested string) ([]string, error) {
	var dir string
	type selection struct {
		Work string
		IDs  []string
	}
	snapshot := selection{Work: parsed.ID}
	if downloader.PersistentWorkspace(ctx) && opt.Merge && opt.Format == "epub" {
		if parsed.LofterCollection == nil {
			return nil, extractor.ErrUnsupportedMedia
		}
		var err error
		dir, _, err = downloader.ResourceWorkspace(ctx, "lofter-epub-selection")
		if err != nil {
			return nil, err
		}
		file, err := os.Open(filepath.Join(dir, "selection.json"))
		if err == nil {
			raw, err := io.ReadAll(io.LimitReader(file, (32<<10)+1))
			_ = file.Close()
			if err != nil || len(raw) > 32<<10 || json.Unmarshal(raw, &snapshot) != nil || snapshot.Work != parsed.ID || len(snapshot.IDs) == 0 {
				return nil, errors.New("无法确认 LOFTER EPUB 的原始选章")
			}
			opt.WorkIDs = snapshot.IDs
			return snapshot.IDs, media.ValidateLofterArchive(opt)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if requested != "" {
		if parsed.LofterCollection == nil {
			return nil, errors.New("作品序号仅适用于合集")
		}
		selected := make(map[int]bool)
		for _, raw := range strings.Split(requested, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil || n < 1 || n > len(parsed.LofterCollection.Works) || selected[n] {
				return nil, errors.New("无效的合集作品序号")
			}
			selected[n] = true
		}
		for i, item := range parsed.LofterCollection.Works {
			if selected[i+1] {
				snapshot.IDs = append(snapshot.IDs, item.ID)
			}
		}
	} else if dir != "" {
		for _, item := range parsed.LofterCollection.Works {
			snapshot.IDs = append(snapshot.IDs, item.ID)
		}
	}
	opt.WorkIDs = snapshot.IDs
	if err := media.ValidateLofterArchive(opt); err != nil {
		return nil, err
	}
	if dir == "" {
		return snapshot.IDs, nil
	}
	if len(snapshot.IDs) == 0 {
		return nil, extractor.ErrResourceExpired
	}
	file, err := os.CreateTemp(dir, ".selection-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(snapshot)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return snapshot.IDs, fsutil.PublishFile(file.Name(), filepath.Join(dir, "selection.json"), fsutil.StrategyCreateNew)
}

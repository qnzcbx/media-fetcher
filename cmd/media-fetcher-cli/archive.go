package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"media-fetcher/core/archive"
)

func handleArchive(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("用法: media-fetcher-cli archive list|extract [选项] <FILE>")
	}
	switch args[0] {
	case "list":
		return handleArchiveList(ctx, args[1:])
	case "extract":
		return handleArchiveExtract(ctx, args[1:])
	default:
		return fmt.Errorf("未知 archive 子命令: %s（支持 list / extract）", args[0])
	}
}

func handleArchiveList(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("archive list", flag.ContinueOnError)
	password := fs.String("password", "", "压缩包密码（仅本次进程内存使用，不写入磁盘）")
	dirPath := fs.String("dir", "", "逻辑子目录路径（留空浏览根目录）")
	page := fs.Int("page", 1, "分页页码（从 1 开始）")
	pageSize := fs.Int("size", 200, "每页条目数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("请提供一个本地压缩包或分卷文件路径")
	}
	target := fs.Arg(0)

	info, err := archive.Inspect(ctx, target, *password)
	if err != nil {
		return err
	}
	out := map[string]any{"archive": info}
	if !info.NeedsPasswordToList && len(info.MissingVolumes) == 0 {
		listing, listErr := archive.ListDirectory(ctx, target, *password, *dirPath, *page, *pageSize)
		if listErr != nil {
			return listErr
		}
		out["directory"] = listing
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func handleArchiveExtract(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("archive extract", flag.ContinueOnError)
	password := fs.String("password", "", "压缩包密码（仅本次进程内存使用，不写入磁盘）")
	outputDir := fs.String("output", "", "解压目标目录（留空则在压缩包同级创建独立同名文件夹）")
	intoCurrent := fs.Bool("into-current", false, "直接解压到压缩包所在目录（不覆盖已有文件）")
	entriesCSV := fs.String("entries", "", "仅解压指定条目路径，多个路径以英文逗号分隔")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("请提供一个本地压缩包或分卷文件路径")
	}
	target := fs.Arg(0)

	mode := archive.DestinationSibling
	if *intoCurrent {
		mode = archive.DestinationCurrent
	} else if strings.TrimSpace(*outputDir) != "" {
		mode = archive.DestinationCustom
	}
	var selected []string
	if strings.TrimSpace(*entriesCSV) != "" {
		for _, part := range strings.Split(*entriesCSV, ",") {
			if p := strings.TrimSpace(part); p != "" {
				selected = append(selected, p)
			}
		}
	}

	res, err := archive.Extract(ctx, target, archive.ExtractOptions{
		Mode:           mode,
		DestinationDir: strings.TrimSpace(*outputDir),
		SelectedPaths:  selected,
		Password:       *password,
	})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

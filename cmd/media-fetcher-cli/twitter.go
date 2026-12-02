package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/fsutil"
)

func downloadTwitter(ctx context.Context, client *http.Client, media *extractor.MediaInfo, dir, mode, audioFormat string, index int, key string) error {
	streams := media.ProgressiveStreams
	if key != "" {
		index = -1
		for i, f := range streams {
			if key == f.StreamKey {
				index = i
				break
			}
		}
	} else if index == -1 {
		index = 0
	}
	if index < 0 || index >= len(streams) {
		return fmt.Errorf("所选直连 MP4 不可用")
	}
	f := streams[index]
	if !f.HasAudio {
		if mode == "audio" {
			return fmt.Errorf("此资源没有音轨")
		}
		mode = "video"
	}
	client.Timeout = 0
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(dir, ".mfetch-x-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	path, err := downloader.New(client).Download(ctx, nil, f.URL, downloader.DownloadOptions{OutputDir: work, Filename: "source.mp4", Headers: f.Headers, ExpectedSize: f.Size, ChunkSize: f.ChunkSize})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("X 直连媒体下载失败，请检查网络或重新解析")
	}
	path, format, err := downloader.PrepareProgressiveMP4(ctx, path, work, mode, audioFormat, f.HasAudio, func(stage string) { fmt.Println(stage) })
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	title := downloader.SanitizeFilename(media.Title)
	for n := 0; n < 1000; n++ {
		name := title
		if n > 0 {
			name = fmt.Sprintf("%s (%d)", title, n)
		}
		out := filepath.Join(dir, name+"."+format)
		if _, err := os.Lstat(out); err == nil {
			continue
		}
		if err := fsutil.PublishFile(path, out, fsutil.StrategyNoOverwrite); err != nil {
			return err
		}
		fmt.Println("下载完成:", out)
		return nil
	}
	return fmt.Errorf("无法为文件分配可用名称")
}

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/instagram"
	"media-fetcher/core/extractor/tiktok"
	"media-fetcher/pkg/fsutil"
)

func downloadCollectionItem(ctx context.Context, site string, client *http.Client, media extractor.MediaItem, dir, mode, audioFormat string, index int, key string, download downloader.MediaPlanDownload) error {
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
		return fmt.Errorf("所选媒体规格不可用")
	}
	f := streams[index]
	if !f.HasAudio {
		if mode == "audio" {
			return fmt.Errorf("此资源没有音轨")
		}
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(dir, ".mfetch-media-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	format := f.Container
	var path string
	if site == instagram.SiteID || site == tiktok.SiteID {
		if download == nil {
			return extractor.ErrUnsupportedMedia
		}
		path, format, err = download(ctx, media, f, work, nil)
		if err != nil {
			return err
		}
	} else {
		options := downloader.DownloadOptions{OutputDir: work, Filename: "source.mp4", Headers: f.Headers, ExpectedSize: f.Size, ChunkSize: f.ChunkSize}
		if site == bluesky.SiteID {
			options.Filename = "source"
			options.MaxBytes = bluesky.DownloadLimit(f)
			client = bluesky.DownloadClient(f)
		}
		path, err = downloader.New(client).Download(ctx, nil, f.URL, options)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if site == bluesky.SiteID {
				return fmt.Errorf("Bluesky 直连媒体下载失败：%w", err)
			}
			return fmt.Errorf("直连媒体下载失败，请检查网络或重新解析")
		}
		if site == bluesky.SiteID {
			if err := bluesky.ValidateFile(ctx, path, f); err != nil {
				return err
			}
		} else {
			path, format, err = downloader.PrepareProgressiveMP4(ctx, path, work, mode, audioFormat, f.HasAudio, func(stage string) { fmt.Println(stage) })
			if err != nil {
				return err
			}
		}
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

package main

import (
	"context"
	"errors"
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
	if !f.HasAudio && mode == "audio" {
		return fmt.Errorf("此资源没有音轨")
	}
	work, err := os.MkdirTemp("", "mfetch-media-*")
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
	title := downloader.SanitizeFilename(media.Title)
	return publishDownload(ctx, path, dir, title+"."+format)
}

func publishDownload(ctx context.Context, src, dir, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return errors.New("无效的媒体文件名")
	}
	final, err := fsutil.PublishUnique(ctx, src, filepath.Join(dir, name))
	if err != nil {
		return fmt.Errorf("文件发布失败: %w", err)
	}
	fmt.Println("下载完成:", final)
	return nil
}

// downloadBatch 按原顺序执行，保留已经发布的文件，并报告单项失败及取消。
func downloadBatch(ctx context.Context, total int, downloadItem func(int) error) error {
	if total == 0 {
		return errors.New("没有可下载的媒体")
	}
	succeeded, failed := 0, 0
	for i := range total {
		if ctx.Err() != nil {
			break
		}
		err := downloadItem(i)
		if err == nil {
			succeeded++
		} else if ctx.Err() != nil {
			break
		} else {
			failed++
			fmt.Fprintln(os.Stderr, err)
		}
	}
	fmt.Printf("下载结果：成功 %d 项，失败 %d 项", succeeded, failed)
	if pending := total - succeeded - failed; pending > 0 {
		fmt.Printf("，未完成 %d 项", pending)
	}
	fmt.Println()
	if err := ctx.Err(); err != nil {
		return err
	}
	if failed > 0 {
		return errors.New("存在下载失败的项目")
	}
	return nil
}

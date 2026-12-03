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
	mediacore "media-fetcher/core/media"
	"media-fetcher/pkg/fsutil"
)

func downloadCollectionItem(ctx context.Context, site string, client *http.Client, media extractor.MediaItem, dir, mode, audioFormat string, index int, key string, download downloader.MediaPlanDownload) error {
	stream, err := mediacore.SelectStream(media.ProgressiveStreams, index, key)
	if err != nil {
		return err
	}
	if !stream.HasAudio && mode == "audio" {
		return errors.New("此资源没有音轨")
	}
	fetch := mediacore.CollectionFetcher(site, client, download, mode, audioFormat)
	final, err := mediacore.DownloadCollectionItem(ctx, media, stream, dir, fetch, fsutil.PublishUnique, func(stage string, _, _, _, _ int64) {
		if stage == "remuxing" || stage == "transcoding" {
			fmt.Println(stage)
		}
	})
	if err != nil {
		return err
	}
	fmt.Println("下载完成:", final)
	return nil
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
	result, err := mediacore.RunItems(ctx, total, func(i int) error {
		err := downloadItem(i)
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, err)
		}
		return err
	})
	fmt.Printf("下载结果：成功 %d 项，失败 %d 项", result.Succeeded, result.Failed)
	if pending := result.Pending; pending > 0 {
		fmt.Printf("，未完成 %d 项", pending)
	}
	fmt.Println()
	if err := ctx.Err(); err != nil {
		return err
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	if err != nil {
		return errors.New("存在下载失败的项目")
	}
	return nil
}

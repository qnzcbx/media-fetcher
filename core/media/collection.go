package media

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/pinterest"
	"media-fetcher/core/extractor/twitter"
)

func TwitterDownloadClient(base *http.Client) *http.Client {
	client := twitter.MediaClient(base)
	client.Timeout = 0
	return client
}

// CollectionFetcher 组合不同站点的下载与校验策略，共用外层单项执行。
func CollectionFetcher(site string, client *http.Client, batch downloader.MediaPlanDownload, mode, audioFormat string) downloader.MediaPlanDownload {
	if batch != nil {
		return batch
	}
	return func(ctx context.Context, item extractor.MediaItem, stream extractor.VideoStream, work string, progress downloader.MediaPlanProgress) (string, string, error) {
		opts := downloader.DownloadOptions{OutputDir: work, Filename: "source", Headers: stream.Headers, ExpectedSize: stream.Size, ChunkSize: stream.ChunkSize, Resume: downloader.PersistentWorkspace(ctx)}
		stage := "video"
		if CollectionKind(item, stream) == "image" {
			stage = "images"
		}
		if progress != nil {
			opts.OnProgress = func(n, size int64) { progress(stage, n, size, n, size) }
		}
		fetchClient := client
		switch site {
		case bluesky.SiteID:
			opts.MaxBytes = bluesky.DownloadLimit(stream)
			fetchClient = bluesky.DownloadClient(stream)
		case pinterest.SiteID:
			opts.MaxBytes = pinterest.DownloadLimit(stream)
			fetchClient = pinterest.DownloadClient()
		case twitter.SiteID:
			if CollectionKind(item, stream) == "image" {
				opts.MaxBytes = twitter.DownloadLimit(stream)
				fetchClient = twitter.DownloadClient(stream, client)
			} else {
				opts.Filename = "source.mp4"
			}
		default:
			return "", "", extractor.ErrUnsupportedMedia
		}
		path, err := downloader.New(fetchClient).Download(ctx, nil, stream.URL, opts)
		if err != nil {
			return "", "", err
		}
		if site == bluesky.SiteID {
			return path, stream.Container, bluesky.ValidateFile(ctx, path, stream)
		}
		if site == pinterest.SiteID {
			return path, stream.Container, pinterest.ValidateFile(ctx, path, stream)
		}
		if site == twitter.SiteID && CollectionKind(item, stream) == "image" {
			return path, stream.Container, twitter.ValidateImageFile(ctx, path, stream)
		}
		return downloader.PrepareProgressiveMP4(ctx, path, work, mode, audioFormat, stream.HasAudio, func(stage string) {
			if progress != nil {
				progress(stage, 0, 0, 0, 0)
			}
		})
	}
}

func CollectionKind(item extractor.MediaItem, stream extractor.VideoStream) string {
	if item.Type == extractor.MediaTypeImage || stream.Container == "gif" {
		return "image"
	}
	return "video"
}

func SelectStream(streams []extractor.VideoStream, index int, key string) (extractor.VideoStream, error) {
	if key != "" {
		var selected *extractor.VideoStream
		for _, stream := range streams {
			if stream.StreamKey == key {
				if selected != nil {
					return extractor.VideoStream{}, extractor.ErrResourceExpired
				}
				selected = &stream
			}
		}
		if selected != nil {
			return *selected, nil
		}
	} else {
		if index == -1 {
			index = 0
		}
		if index >= 0 && index < len(streams) {
			return streams[index], nil
		}
	}
	return extractor.VideoStream{}, extractor.ErrResourceExpired
}

func DownloadCollectionItem(ctx context.Context, item extractor.MediaItem, stream extractor.VideoStream, dir string, fetch downloader.MediaPlanDownload, publish func(context.Context, string, string) (string, error), progress downloader.MediaPlanProgress) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	work, cleanup, err := downloader.ResourceWorkspace(ctx, item.ID)
	if err != nil {
		return "", fmt.Errorf("%w: %v", downloader.ErrOutputFailed, err)
	}
	defer cleanup()
	path, format, err := fetch(ctx, item, stream, work, progress)
	if err != nil {
		return "", err
	}
	name := downloader.SanitizeFilename(item.Title) + "." + format
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return "", fmt.Errorf("%w: 无效的媒体文件名", downloader.ErrOutputFailed)
	}
	if progress != nil {
		progress("publishing", 0, 0, 0, 0)
	}
	return publish(ctx, path, filepath.Join(dir, name))
}

// BatchResult 记录文件交付结果。历史失败仅作为已交付文件的警告。
type BatchResult struct {
	Succeeded        int  `json:"succeeded"`
	Failed           int  `json:"failed"`
	Pending          int  `json:"pending"`
	HistoryWarnings  int  `json:"historyWarnings"`
	CoverUnavailable bool `json:"coverUnavailable,omitempty"`
}

// RunItems 顺序执行选择项，取消后保留未处理计数及已完成文件。
func RunItems(ctx context.Context, total int, work func(int) error) (BatchResult, error) {
	return RunItemsParallel(ctx, total, 1, work)
}

// RunItemsParallel 限定资源并发，并按所选次序汇总结果。
func RunItemsParallel(ctx context.Context, total, workers int, work func(int) error) (BatchResult, error) {
	result := BatchResult{Pending: total}
	type outcome struct {
		done bool
		err  error
	}
	outcomes := make([]outcome, total)
	workers = min(workers, total)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < total && ctx.Err() == nil; i += workers {
				err := work(i)
				if err != nil && ctx.Err() != nil {
					return
				}
				outcomes[i] = outcome{true, err}
			}
		})
	}
	wg.Wait()
	var firstError error
	for _, item := range outcomes {
		if !item.done {
			continue
		}
		result.Pending--
		if item.err == nil {
			result.Succeeded++
		} else {
			result.Failed++
			if firstError == nil {
				firstError = item.err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	return result, firstError
}

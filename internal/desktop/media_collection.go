package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/instagram"
	"media-fetcher/core/extractor/tiktok"
	"media-fetcher/core/extractor/twitter"
)

type MediaSelection struct {
	PostID    string
	MediaID   string
	StreamKey string
}

var twitterIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

func validateMediaSelections(selections []MediaSelection, site string) error {
	if len(selections) == 0 || len(selections) > 32 {
		return errors.New("无效的媒体数量")
	}
	seen := make(map[string]bool)
	postID := selections[0].PostID
	for _, selected := range selections {
		valid := bluesky.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		if site == "twitter" {
			valid = twitterIDPattern.MatchString(selected.PostID) && twitterIDPattern.MatchString(selected.MediaID) &&
				selected.StreamKey != "" && len(selected.StreamKey) <= 2048
		}
		if site == instagram.SiteID {
			valid = instagram.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		}
		if site == tiktok.SiteID {
			valid = tiktok.ValidSelection(selected.PostID, selected.MediaID, selected.StreamKey)
		}
		if !valid || selected.PostID != postID || seen[selected.MediaID] {
			return errors.New("无效的媒体选择")
		}
		seen[selected.MediaID] = true
	}
	return nil
}

func matchMediaSelection(site string, media *extractor.MediaInfo, selected MediaSelection) (extractor.MediaItem, extractor.VideoStream, error) {
	if media.SiteID == site && media.ID == selected.PostID {
		for _, item := range media.MediaItems {
			if item.ID != selected.MediaID || item.PostID != selected.PostID {
				continue
			}
			for _, stream := range item.ProgressiveStreams {
				if stream.StreamKey == selected.StreamKey && (stream.URL != "" || item.DownloadPlans[stream.StreamKey].Main.URL != "") {
					return item, stream, nil
				}
			}
		}
	}
	return extractor.MediaItem{}, extractor.VideoStream{}, errors.New("所选媒体或规格已失效，请重新解析")
}

// 整组任务共用一个取消信号和一次新解析，按选择顺序逐个下载。
func (s *DesktopService) doMediaCollectionDownload(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	var download downloader.MediaPlanDownload
	resolve := func(ctx context.Context, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
		return ext.Extract(ctx, params.URL, opt)
	}
	if inst, ok := ext.(*instagram.Extractor); ok {
		batch := instagram.NewDownloadBatch(inst, params.URL)
		resolve = batch.Extract
		download = batch.Download
	} else if ext.SiteID() == tiktok.SiteID {
		batch := tiktok.NewDownloadBatch(params.URL)
		defer batch.Close()
		resolve = batch.Extract
		download = batch.Download
	}
	media, err := resolve(ctx, extractor.ExtractOptions{})
	if err != nil {
		return &outputFailure{fmt.Errorf("解析失败：%w", err)}
	}
	site := ext.SiteID()
	var client *http.Client
	switch site {
	case "twitter":
		client = twitter.MediaClient(s.credService.GetAnonymousClient(site))
		client.Timeout = 0
	}
	for _, selected := range params.collection() {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, stream, err := matchMediaSelection(site, media, selected)
		if err == nil {
			err = s.downloadCollectionItem(ctx, params, site, item, stream, client, download)
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.emitDownload(params.TaskID, selected.MediaID, ProgressInfo{
				Stage: "item-error", Message: fmt.Sprintf("媒体下载失败：%v", err),
			})
		}
	}
	return ctx.Err()
}

func (s *DesktopService) downloadCollectionItem(ctx context.Context, params DownloadParams, site string, item extractor.MediaItem, stream extractor.VideoStream, client *http.Client, download downloader.MediaPlanDownload) error {
	createdAt := time.Now()
	workDir, err := os.MkdirTemp("", "media-fetcher-work-*")
	if err != nil {
		return errors.New("无法创建下载临时目录")
	}
	defer os.RemoveAll(workDir)
	kind, stage := "video", "video"
	if item.Type == extractor.MediaTypeImage || stream.Container == "gif" {
		kind, stage = "image", "images"
	}
	format := stream.Container
	var path string
	if site == instagram.SiteID || site == tiktok.SiteID {
		if download == nil {
			return extractor.ErrUnsupportedMedia
		}
		path, format, err = download(ctx, item, stream, workDir, func(stage string, n, total, overall, totalAll int64) {
			s.emitDownload(params.TaskID, item.ID, ProgressInfo{Stage: stage, Downloaded: n, Total: total, OverallDownloaded: overall, OverallTotal: totalAll})
		})
		if err != nil {
			return err
		}
	} else {
		options := downloader.DownloadOptions{
			OutputDir: workDir, Filename: "source", Headers: stream.Headers, ExpectedSize: stream.Size, ChunkSize: stream.ChunkSize,
			OnProgress: func(n, total int64) {
				s.emitDownload(params.TaskID, item.ID, ProgressInfo{Stage: stage, Downloaded: n, Total: total, OverallDownloaded: n, OverallTotal: total})
			},
		}
		if site == "twitter" {
			options.Filename = "source.mp4"
		} else {
			options.MaxBytes = bluesky.DownloadLimit(stream)
			client = bluesky.DownloadClient(stream)
		}
		path, err = downloader.New(client).Download(ctx, nil, stream.URL, options)
		if err != nil {
			if shouldRetryWithFreshExtract(err) {
				return errors.New("媒体地址已失效，请重试")
			}
			return errors.New("下载失败，请检查网络后重试")
		}
		if site == "twitter" {
			path, format, err = downloader.PrepareProgressiveMP4(ctx, path, workDir, "complete", "", stream.HasAudio, nil)
			if err != nil {
				return err
			}
		} else if err := bluesky.ValidateFile(ctx, path, stream); err != nil {
			return err
		}
	}
	s.emitDownload(params.TaskID, item.ID, ProgressInfo{Stage: "publishing"})
	if _, err := s.ValidateDownloadDirectory(params.OutputDir); err != nil {
		return err
	}
	final, err := publishUnique(ctx, path, filepath.Join(params.OutputDir, downloader.SanitizeFilename(item.Title)+"."+format))
	if err != nil {
		return err
	}
	params.URL, params.VideoCodec = item.SourceURL, stream.Codec
	s.completeDownload(ctx, params, &extractor.MediaInfo{SiteID: site, Title: item.Title, CoverURL: item.CoverURL},
		item.ID, kind, final, stream.ID, stream.Animated, createdAt)
	return nil
}

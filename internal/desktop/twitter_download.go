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
	"media-fetcher/core/extractor/twitter"
)

type TwitterSelection struct {
	PostID    string
	MediaID   string
	StreamKey string
}

var twitterIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

func validateTwitterSelections(selections []TwitterSelection) error {
	if len(selections) == 0 || len(selections) > 32 {
		return errors.New("无效的 X 媒体数量")
	}
	seen := make(map[string]bool)
	postID := selections[0].PostID
	for _, selected := range selections {
		if selected.PostID != postID || !twitterIDPattern.MatchString(selected.PostID) ||
			!twitterIDPattern.MatchString(selected.MediaID) || seen[selected.MediaID] ||
			selected.StreamKey == "" || len(selected.StreamKey) > 2048 {
			return errors.New("无效的 X 媒体选择")
		}
		seen[selected.MediaID] = true
	}
	return nil
}

func matchTwitterSelection(media *extractor.MediaInfo, selected TwitterSelection) (extractor.MediaItem, extractor.VideoStream, error) {
	if media.SiteID == "twitter" && media.ID == selected.PostID {
		for _, item := range media.MediaItems {
			if item.ID != selected.MediaID || item.PostID != selected.PostID {
				continue
			}
			for _, stream := range item.ProgressiveStreams {
				if stream.StreamKey == selected.StreamKey {
					return item, stream, nil
				}
			}
		}
	}
	return extractor.MediaItem{}, extractor.VideoStream{}, errors.New("所选 X 媒体或画质已失效，请重新解析")
}

// 整组任务共用一个取消信号和一次新解析，按选择顺序逐个下载。
func (s *DesktopService) doTwitterDownload(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	media, err := ext.Extract(ctx, params.URL, extractor.ExtractOptions{})
	if err != nil {
		return &outputFailure{fmt.Errorf("解析失败：%w", err)}
	}
	client := twitter.MediaClient(s.credService.GetAnonymousClient("twitter"))
	client.Timeout = 0
	for _, selected := range params.TwitterMedia {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, stream, err := matchTwitterSelection(media, selected)
		if err == nil {
			err = s.downloadTwitterItem(ctx, params, item, stream, client)
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.emitDownload(params.TaskID, selected.MediaID, ProgressInfo{
				Stage: "item-error", Message: fmt.Sprintf("X 媒体 %s：%v", selected.MediaID, err),
			})
		}
	}
	return ctx.Err()
}

func (s *DesktopService) downloadTwitterItem(ctx context.Context, params DownloadParams, item extractor.MediaItem, stream extractor.VideoStream, client *http.Client) error {
	createdAt := time.Now()
	workDir, err := os.MkdirTemp("", "media-fetcher-work-*")
	if err != nil {
		return errors.New("无法创建下载临时目录")
	}
	defer os.RemoveAll(workDir)
	d := downloader.New(client)
	path, err := d.Download(ctx, nil, stream.URL, downloader.DownloadOptions{
		OutputDir: workDir, Filename: "source.mp4", Headers: stream.Headers, ExpectedSize: stream.Size, ChunkSize: stream.ChunkSize,
		OnProgress: func(n, total int64) {
			s.emitDownload(params.TaskID, item.ID, ProgressInfo{Stage: "video", Downloaded: n, Total: total, OverallDownloaded: n, OverallTotal: total})
		},
	})
	if err != nil {
		if shouldRetryWithFreshExtract(err) {
			return errors.New("媒体地址已失效，请重试")
		}
		return errors.New("下载失败，请检查网络后重试")
	}
	s.emitDownload(params.TaskID, item.ID, ProgressInfo{Stage: "publishing"})
	staged, format, err := downloader.PrepareProgressiveMP4(ctx, path, workDir, "complete", "", stream.HasAudio, nil)
	if err != nil {
		return err
	}
	if _, err := s.ValidateDownloadDirectory(params.OutputDir); err != nil {
		return err
	}
	final, err := publishUnique(ctx, staged, filepath.Join(params.OutputDir, downloader.SanitizeFilename(item.Title)+"."+format))
	if err != nil {
		return err
	}
	params.URL, params.VideoCodec = item.SourceURL, stream.Codec
	s.completeDownload(ctx, params, &extractor.MediaInfo{SiteID: "twitter", Title: item.Title, CoverURL: item.CoverURL},
		item.ID, "video", final, stream.ID, stream.Animated, createdAt)
	return nil
}

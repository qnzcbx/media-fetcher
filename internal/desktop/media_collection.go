package desktop

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"media-fetcher/core/extractor"
	mediacore "media-fetcher/core/media"
)

// 整组任务共用一个取消信号和一次新解析，按选择顺序逐个下载。
func (s *DesktopService) doMediaCollectionDownload(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	resolve, download, closeBatch := mediacore.OpenBatch(ext, params.URL)
	defer closeBatch()
	media, err := resolve(ctx, extractor.ExtractOptions{})
	if err != nil {
		return err
	}
	if params.MediaID != "" && media.ID != params.MediaID {
		return extractor.ErrResourceExpired
	}
	site := ext.SiteID()
	var client *http.Client
	if site == "twitter" {
		client = mediacore.TwitterDownloadClient(s.credService.GetAnonymousClient(site))
	}
	fetch := mediacore.CollectionFetcher(site, client, download, "complete", "")
	var warnings atomic.Int32
	published := params.completed
	workers := 2
	if download != nil {
		// 这些 平台使用由平台适配器管理的批次会话和续租状态。
		workers = 1
	}
	createdAt := time.Now()
	result, err := mediacore.RunItemsParallel(ctx, len(params.MediaSelections), workers, func(i int) error {
		selected := params.MediaSelections[i]
		if published[selected.MediaID] {
			return nil
		}
		item, stream, err := mediacore.MatchSelection(site, media, selected)
		if err == nil {
			final, publishErr := mediacore.DownloadCollectionItem(ctx, item, stream, params.OutputDir, fetch, publishUnique, func(stage string, n, size, overall, overallSize int64) {
				s.emitDownload(params.TaskID, item.ID, ProgressInfo{Stage: stage, Downloaded: n, Total: size, OverallDownloaded: overall, OverallTotal: overallSize})
			})
			err = publishErr
			if err == nil {
				recordParams := params
				recordParams.URL, recordParams.VideoCodec = item.SourceURL, stream.Codec
				if s.completeDownload(context.WithoutCancel(ctx), recordParams, &extractor.MediaInfo{SiteID: site, Title: item.Title, CoverURL: item.CoverURL},
					item.ID, mediacore.CollectionKind(item, stream), final, stream.ID, stream.Animated, createdAt.Add(-time.Duration(i))) {
					warnings.Add(1)
				}
			}
		}
		if err != nil && ctx.Err() == nil {
			s.emitItemError(params.TaskID, selected.MediaID, err)
		}
		return err
	})
	result.HistoryWarnings = int(warnings.Load())
	if params.result != nil {
		*params.result = result
	}
	return err
}

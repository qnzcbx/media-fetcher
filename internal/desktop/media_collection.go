package desktop

import (
	"context"
	"net/http"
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
	site := ext.SiteID()
	var client *http.Client
	if site == "twitter" {
		client = mediacore.TwitterDownloadClient(s.credService.GetAnonymousClient(site))
	}
	fetch := mediacore.CollectionFetcher(site, client, download, "complete", "")
	warnings := 0
	result, err := mediacore.RunItems(ctx, len(params.MediaSelections), func(i int) error {
		selected := params.MediaSelections[i]
		item, stream, err := mediacore.MatchSelection(site, media, selected)
		if err == nil {
			createdAt := time.Now()
			final, publishErr := mediacore.DownloadCollectionItem(ctx, item, stream, params.OutputDir, fetch, publishUnique, func(stage string, n, size, overall, overallSize int64) {
				s.emitDownload(params.TaskID, item.ID, ProgressInfo{Stage: stage, Downloaded: n, Total: size, OverallDownloaded: overall, OverallTotal: overallSize})
			})
			err = publishErr
			if err == nil {
				params.URL, params.VideoCodec = item.SourceURL, stream.Codec
				if s.completeDownload(ctx, params, &extractor.MediaInfo{SiteID: site, Title: item.Title, CoverURL: item.CoverURL},
					item.ID, mediacore.CollectionKind(item, stream), final, stream.ID, stream.Animated, createdAt) {
					warnings++
				}
			}
		}
		if err != nil && ctx.Err() == nil {
			s.emitItemError(params.TaskID, selected.MediaID, err)
		}
		return err
	})
	result.HistoryWarnings = warnings
	if params.result != nil {
		*params.result = result
	}
	return err
}

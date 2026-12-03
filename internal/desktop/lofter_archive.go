package desktop

import (
	"context"
	"errors"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/media"
)

func (s *DesktopService) doLofterArchive(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	info, err := ext.Extract(ctx, params.URL, extractor.ExtractOptions{AccountID: params.AccountID})
	if err != nil {
		return err
	}
	if info.LofterCollection != nil && len(params.LofterArchive.WorkIDs) == 0 {
		return errors.New("请选择至少一篇合集作品")
	}
	fetch := media.LofterImageDownloader(s.credService.GetAnonymousClient(lofter.SiteID))
	kind := "document"
	if params.LofterArchive.Format == "images" {
		kind = "image"
	}
	// 同批次记录复用合集封面，失败也只尝试一次。
	covers := make(map[string]string)
	collectionCoverURL := ""
	if info.LofterCollection != nil {
		collectionCoverURL = info.LofterCollection.CoverURL
	}
	warnings := 0
	result, err := media.ArchiveLofter(ctx, ext, info, params.OutputDir, *params.LofterArchive, fetch, func(out media.LofterArchiveOutput) {
		recordParams := params
		recordParams.URL = out.Media.SourceURL
		recordParams.relatedFiles = out.Related
		if kind == "document" {
			recordParams.CoverPreview = ""
			coverURL := collectionCoverURL
			if coverURL == "" && out.Media.LofterWork != nil {
				coverURL = out.Media.LofterWork.CollectionCoverURL
			}
			if coverURL != "" && params.TaskID != "" {
				cover, ok := covers[coverURL]
				if !ok {
					coverCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
					cover, _ = s.fetchPreviewBase64(coverCtx, coverURL, lofter.SiteID)
					cancel()
					covers[coverURL] = cover
				}
				recordParams.CoverPreview = cover
			}
		}
		if s.completeDownload(ctx, recordParams, out.Media, out.ItemID, kind, out.Path, 1, false, time.Now()) {
			warnings++
		}
	}, func(id string, err error) {
		if err == nil {
			s.emitDownload(params.TaskID, id, ProgressInfo{Stage: "item-skipped"})
		} else {
			s.emitItemError(params.TaskID, id, err)
		}
	}, func(id string) {
		s.emitDownload(params.TaskID, id, ProgressInfo{Stage: "publishing"})
	})
	result.HistoryWarnings = warnings
	if params.result != nil && (err == nil || result.Succeeded+result.Failed+result.Pending > 0) {
		*params.result = result
	}
	return err
}

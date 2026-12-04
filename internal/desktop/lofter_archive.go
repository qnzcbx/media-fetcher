package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/media"
)

func (s *DesktopService) doLofterArchive(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	info, err := media.ResolveLofterArchive(ctx, ext, params.URL, extractor.ExtractOptions{AccountID: params.AccountID, RequireAuth: params.AccountID != ""}, *params.LofterArchive)
	if err != nil {
		return err
	}
	if params.MediaID != "" && params.MediaID != info.ID {
		return extractor.ErrResourceExpired
	}
	if params.AccountID != "" && params.AccountID != info.UsedAccountID {
		return extractor.ErrCredentialExpired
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
	var coverMu sync.Mutex
	collectionCoverURL := ""
	if info.LofterCollection != nil {
		collectionCoverURL = info.LofterCollection.CoverURL
	}
	var warnings atomic.Int32
	opt := *params.LofterArchive
	opt.Published = params.completed
	createdAt := time.Now()
	positions := make(map[string]int)
	if info.LofterCollection != nil {
		for i, work := range info.LofterCollection.Works {
			positions[work.ID] = i
		}
	}
	result, err := media.ArchiveLofter(ctx, ext, info, params.OutputDir, opt, fetch, func(out media.LofterArchiveOutput) {
		recordParams := params
		recordParams.URL = out.Media.SourceURL
		recordParams.relatedFiles = out.Related
		if kind == "document" {
			recordParams.CoverPreview = ""
			coverURL := collectionCoverURL
			if opt.Format != "epub" && coverURL == "" && out.Media.LofterWork != nil {
				coverURL = out.Media.LofterWork.CollectionCoverURL
			}
			if opt.Format == "epub" {
				coverURL = ""
				if out.EmbeddedCover != "" && params.TaskID != "" {
					recordParams.cover = func() string {
						data, err := os.ReadFile(out.EmbeddedCover)
						if err != nil {
							return ""
						}
						thumbnail, err := makeThumbnail(data)
						if err != nil {
							return ""
						}
						return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(thumbnail)
					}
				}
			}
			if coverURL != "" && params.TaskID != "" {
				recordParams.cover = func() string {
					coverMu.Lock()
					defer coverMu.Unlock()
					cover, ok := covers[coverURL]
					if !ok {
						coverCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
						cover, _ = s.fetchPreviewBase64(coverCtx, coverURL, lofter.SiteID)
						cancel()
						covers[coverURL] = cover
					}
					return cover
				}
			}
		}
		if s.completeDownload(context.WithoutCancel(ctx), recordParams, out.Media, out.ItemID, kind, out.Path, 1, false, createdAt.Add(-time.Duration(positions[out.ItemID]))) {
			warnings.Add(1)
		}
	}, func(id string, err error) {
		if err == nil {
			s.emitDownload(params.TaskID, id, ProgressInfo{Stage: "item-skipped"})
		} else {
			s.emitItemError(params.TaskID, id, err)
		}
	}, func(progress media.LofterArchiveProgress) {
		stage := "archiving"
		if progress.Publishing {
			stage = "publishing"
		}
		s.emitDownload(params.TaskID, progress.ItemID, ProgressInfo{Stage: stage, ArchiveReady: progress.Ready, ArchiveTotal: progress.Total})
	})
	result.HistoryWarnings = int(warnings.Load())
	if params.result != nil && (err == nil || result.Succeeded+result.Failed+result.Pending > 0) {
		*params.result = result
	}
	return err
}

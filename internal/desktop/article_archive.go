package desktop

import (
	"context"
	"encoding/base64"
	"os"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/core/media"
)

func (s *DesktopService) doArticleArchive(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	var (
		info *extractor.MediaInfo
		err  error
	)
	if params.snapshot != nil && params.snapshot.media != nil && params.snapshot.media.Article != nil &&
		(params.MediaID == "" || params.snapshot.media.ID == params.MediaID) {
		info = params.snapshot.media
	} else {
		info, err = ext.Extract(ctx, params.URL, extractor.ExtractOptions{
			AccountID:   params.AccountID,
			RequireAuth: params.AccountID != "",
		})
		if err != nil {
			return err
		}
	}
	if params.MediaID != "" && params.MediaID != info.ID {
		return extractor.ErrResourceExpired
	}
	if info.Article == nil {
		return extractor.ErrUnsupportedMedia
	}

	opt := *params.ArticleArchive
	fetch := media.ArticleImageDownloader(ext.SiteID(), s.credService.GetAnonymousClient(ext.SiteID()))
	createdAt := time.Now()
	historyWarn := 0

	result, err := media.ArchiveArticle(ctx, info, params.OutputDir, opt, fetch, func(out media.ArticleArchiveOutput) {
		recordParams := params
		recordParams.URL = info.SourceURL
		recordParams.relatedFiles = out.Related
		if opt.Format == "epub" && out.EmbeddedCover != "" && params.TaskID != "" {
			recordParams.CoverPreview = ""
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
		} else if info.Article.CoverURL != "" && recordParams.CoverPreview == "" && params.TaskID != "" {
			coverURL := info.Article.CoverURL
			siteID := ext.SiteID()
			recordParams.cover = func() string {
				coverCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
				defer cancel()
				cover, _ := s.fetchPreviewBase64(coverCtx, coverURL, siteID)
				return cover
			}
		}
		if s.completeDownload(context.WithoutCancel(ctx), recordParams, info, out.ItemID, "document", out.Path, 1, false, createdAt) {
			historyWarn++
		}
	}, func(progress media.ArticleArchiveProgress) {
		stage := "archiving"
		if progress.Publishing {
			stage = "publishing"
		}
		s.emitDownload(params.TaskID, progress.ItemID, ProgressInfo{
			Stage:        stage,
			ArchiveReady: progress.Ready,
			ArchiveTotal: progress.Total,
		})
	})

	result.HistoryWarnings = historyWarn
	if params.result != nil && (err == nil || result.Succeeded+result.Failed+result.Pending > 0) {
		*params.result = result
	}
	return err
}

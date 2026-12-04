package desktop

import (
	"context"
	"errors"

	"media-fetcher/core/extractor"
	"media-fetcher/core/media"
)

func (s *DesktopService) doBookSourceArchive(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	if params.completed["document"] {
		if params.result != nil {
			params.result.Succeeded, params.result.Pending = 1, 0
		}
		return nil
	}
	src, ok := ext.(*media.BookSources)
	if !ok {
		return extractor.ErrUnsupportedMedia
	}
	opts := *params.BookArchive
	source, book, err := src.ResolveDownload(ctx, params.URL, opts)
	if err != nil {
		if errors.Is(err, extractor.ErrNetworkFailed) {
			return errors.Join(media.ErrBookArchivePending, err)
		}
		return err
	}
	if book.ID != params.MediaID {
		return extractor.ErrResourceExpired
	}
	path, err := media.ArchiveBookSource(ctx, source, book, opts.ChapterIDs, params.OutputDir, opts.Format, func(done, total int, publishing bool) {
		stage := "archiving"
		if publishing {
			stage = "publishing"
		}
		s.emitDownload(params.TaskID, "document", ProgressInfo{Stage: stage, ArchiveReady: done, ArchiveTotal: total})
	})
	if err != nil {
		if errors.Is(err, extractor.ErrNetworkFailed) {
			return errors.Join(media.ErrBookArchivePending, err)
		}
		return err
	}
	data := &extractor.MediaInfo{Title: book.Title, Author: book.Author, SiteID: media.BookSourceSite, ID: book.ID, SourceURL: book.SourceURL, Type: extractor.MediaTypeDocument}
	params.URL = book.SourceURL
	if s.completeDownload(context.WithoutCancel(ctx), params, data, "document", "document", path, 1, false, s.now()) && params.result != nil {
		params.result.HistoryWarnings = 1
	}
	if params.result != nil {
		params.result.Succeeded, params.result.Pending = 1, 0
	}
	return nil
}

// MatchBookSource 只匹配本地配置，手动输入时不发出网络请求。
func (s *DesktopService) MatchBookSource(raw string) bool {
	ext, err := s.registry.Find(raw)
	return err == nil && ext.SiteID() == media.BookSourceSite
}

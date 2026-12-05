package desktop

import (
	"context"
	"errors"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/fanqie"
	"media-fetcher/core/media"
)

func (s *DesktopService) allowBookSourceTun() bool {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	return s.downloadSettings.AllowBookSourceTun
}

// SwitchBookSource 在原始平台与已显式绑定的备选书源之间互斥切换，始终重新加载目标来源的真实目录。
func (s *DesktopService) SwitchBookSource(originURL, targetSourceID, targetURL string) (MediaInfoResponse, error) {
	if originURL == "" || targetSourceID == "" {
		return MediaInfoResponse{}, classifyMediaError(extractor.ErrInvalidURL)
	}
	ext, err := s.registry.Find(originURL)
	if err != nil {
		return MediaInfoResponse{}, classifyMediaError(err)
	}
	generation := s.resetExtractSnapshot()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	// 先确认原始作品身份与元数据，绝不从任意前端传参凭空伪造原始作品。
	origMedia, err := ext.Extract(ctx, originURL, extractor.ExtractOptions{})
	if err != nil {
		return MediaInfoResponse{}, classifyMediaError(err)
	}
	if origMedia.BookSource == nil {
		return MediaInfoResponse{}, classifyMediaError(extractor.ErrUnsupportedMedia)
	}
	origBook := origMedia.BookSource
	if s.bookSources != nil {
		s.bookSources.AttachAlternatives(origBook)
	}
	// 切换回原始平台。
	if targetSourceID == origBook.SourceID && (targetURL == "" || targetURL == origBook.SourceURL) {
		s.saveExtractSnapshotForGeneration(generation, originURL, "", origMedia)
		return mediaResponseFromInfo(origMedia), nil
	}
	if s.bookSources == nil {
		return MediaInfoResponse{}, classifyMediaError(errors.New("未加载本地备选书源"))
	}
	origin := extractor.BookWorkOrigin{
		SiteID:       origMedia.SiteID,
		WorkID:       origBook.ID,
		Title:        origBook.Title,
		Author:       origBook.Author,
		SourceURL:    origBook.SourceURL,
		SourceName:   origBook.SourceName,
		ChapterCount: origBook.ChapterCount,
	}
	if origBook.Origin != nil {
		origin = *origBook.Origin
	}
	switched, err := s.bookSources.InspectAlternate(ctx, origin, origBook.SourceID, origBook.Revision, targetSourceID, targetURL)
	if err != nil {
		return MediaInfoResponse{}, classifyMediaError(err)
	}
	if switched.CoverPreview == "" {
		switched.CoverPreview = origBook.CoverPreview
	}
	// 保持顶层 SourceURL 为原链接以便下载任务恢复时能追溯原始身份，同时 BookSource.SourceURL 准确记录当前正文来源链接。
	switchedMedia := &extractor.MediaInfo{
		ID:          switched.ID,
		SiteID:      origMedia.SiteID,
		Title:       switched.Title,
		Author:      switched.Author,
		CoverURL:    switched.Cover,
		Type:        extractor.MediaTypeDocument,
		SourceURL:   origMedia.SourceURL,
		IsAnonymous: true,
		BookSource:  &switched,
	}
	s.saveExtractSnapshotForGeneration(generation, originURL, "", switchedMedia)
	return mediaResponseFromInfo(switchedMedia), nil
}

func mediaResponseFromInfo(m *extractor.MediaInfo) MediaInfoResponse {
	return MediaInfoResponse{
		BookSource:       m.BookSource,
		Type:             m.Type,
		LofterWork:       m.LofterWork,
		LofterCollection: m.LofterCollection,
		MediaItems:       m.MediaItems,
		UnavailableMedia: m.UnavailableMedia,
		Episodes:         m.Episodes,
		SourceURL:        m.SourceURL,
		SeasonTitle:      m.SeasonTitle,
		EpisodeTitle:     m.EpisodeTitle,
		SiteID:           m.SiteID,
		ID:               m.ID,
		Title:            m.Title,
		Author:           m.Author,
		CoverURL:         m.CoverURL,
		IsAnonymous:      m.IsAnonymous,
		UsedAccountID:    m.UsedAccountID,
		VideoStreams:     m.VideoStreams,
		AudioStreams:     m.AudioStreams,
		Images:           m.Images,
	}
}

func (s *DesktopService) doBookSourceArchive(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	if params.completed["document"] {
		if params.result != nil {
			params.result.Succeeded, params.result.Pending = 1, 0
		}
		return nil
	}
	opts := *params.BookArchive
	var (
		source media.BookChapterSource
		book   extractor.BookSourceWork
		siteID string
		err    error
	)

	// 明确按冻结的 SourceID 与来源类型解析实际正文来源，绝不静默切源或混用版本。
	if opts.SourceID == fanqie.SiteID && opts.ActiveSourceKind != "alternative" {
		fq, ok := ext.(*fanqie.Extractor)
		if !ok {
			return extractor.ErrUnsupportedMedia
		}
		if fq.Revision() != opts.Revision {
			return errors.New("番茄解析版本已变化，请重新解析并确认")
		}
		target, perr := fanqie.ParseURL(params.URL)
		if perr != nil {
			return perr
		}
		bookID := target.BookID
		if bookID == "" {
			bookID = params.MediaID
		}
		book, err = fq.InspectBook(ctx, bookID)
		if err == nil {
			source = fq.BookChapterAdapter(book.ID)
			siteID = fanqie.SiteID
		}
	} else {
		var bookSrcs *media.BookSources
		if direct, ok := ext.(*media.BookSources); ok {
			bookSrcs = direct
		} else {
			bookSrcs = s.bookSources
		}
		if bookSrcs == nil {
			return extractor.ErrUnsupportedMedia
		}
		var bs *media.BookSources = bookSrcs
		var resolvedSource media.BookChapterSource
		resolvedSource, book, err = bs.ResolveDownload(ctx, params.URL, opts)
		source = resolvedSource
		siteID = media.BookSourceSite
	}
	if err != nil {
		if errors.Is(err, extractor.ErrNetworkFailed) {
			return errors.Join(media.ErrBookArchivePending, err)
		}
		return err
	}
	if book.ID != params.MediaID {
		return extractor.ErrResourceExpired
	}
	path, err := media.ArchiveBookSource(ctx, source, book, opts.ChapterIDs, params.OutputDir, opts.Format, func(p media.BookArchiveProgress) {
		stage := "archiving"
		if p.Publishing {
			stage = "publishing"
		}
		s.emitDownload(params.TaskID, "document", ProgressInfo{
			Stage:          stage,
			ArchiveReady:   p.Ready,
			ArchiveTotal:   p.Total,
			ArchiveFailed:  p.Failed,
			ArchiveSkipped: p.Skipped,
		})
	})
	if err != nil {
		if errors.Is(err, extractor.ErrNetworkFailed) {
			return errors.Join(media.ErrBookArchivePending, err)
		}
		return err
	}
	data := &extractor.MediaInfo{
		Title:     book.Title,
		Author:    book.Author,
		SiteID:    siteID,
		ID:        book.ID,
		SourceURL: book.SourceURL,
		Type:      extractor.MediaTypeDocument,
	}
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

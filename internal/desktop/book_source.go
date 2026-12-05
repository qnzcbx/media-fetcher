package desktop

import (
	"context"
	"errors"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/fanqie"
	"media-fetcher/core/media"
)

type dynamicBookSources struct{ service *DesktopService }

func (*dynamicBookSources) SiteID() string { return media.BookSourceSite }

func (d *dynamicBookSources) Match(raw string) bool {
	if srcs := d.service.currentBookSources(); srcs != nil {
		return srcs.Match(raw)
	}
	return false
}

func (d *dynamicBookSources) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if srcs := d.service.currentBookSources(); srcs != nil {
		return srcs.Extract(ctx, raw, opt)
	}
	return nil, extractor.ErrUnsupportedMedia
}

func (s *DesktopService) currentBookSources() *media.BookSources {
	s.bookSourcesMu.RLock()
	defer s.bookSourcesMu.RUnlock()
	return s.bookSources
}

func (s *DesktopService) allowBookSourceTun() bool {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	return s.downloadSettings.AllowBookSourceTun
}

// BookDiscoveryResult 描述按需查询已配置书源后的候选列表与部分失败统计。
type BookDiscoveryResult struct {
	Sources       []extractor.BookTextSource `json:"sources"`
	FailedSources int                        `json:"failedSources"`
}

// DiscoverBookSources 根据当前作品原始元数据，按需查询已启用的可搜索本地书源；可随时取消。
func (s *DesktopService) DiscoverBookSources(originURL string) (BookDiscoveryResult, error) {
	if originURL == "" {
		return BookDiscoveryResult{}, classifyMediaError(extractor.ErrInvalidURL)
	}
	srcs := s.currentBookSources()
	if srcs == nil {
		return BookDiscoveryResult{}, nil
	}

	s.CancelBookSourceDiscovery()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	s.discoveryMu.Lock()
	s.discoveryCancel = cancel
	s.discoveryMu.Unlock()
	defer func() {
		s.discoveryMu.Lock()
		if s.discoveryCancel != nil {
			s.discoveryCancel = nil
		}
		s.discoveryMu.Unlock()
		cancel()
	}()

	var origBook *extractor.BookSourceWork
	s.snapshotMu.Lock()
	if s.snapshot != nil && s.snapshot.media != nil && s.snapshot.media.BookSource != nil {
		b := s.snapshot.media.BookSource
		if s.snapshot.canonicalURL == originURL || (b.Origin != nil && b.Origin.SourceURL == originURL) || b.SourceURL == originURL {
			cp := *b
			origBook = &cp
		}
	}
	s.snapshotMu.Unlock()

	if origBook == nil {
		ext, err := s.registry.Find(originURL)
		if err != nil {
			return BookDiscoveryResult{}, classifyMediaError(err)
		}
		m, err := ext.Extract(ctx, originURL, extractor.ExtractOptions{})
		if err != nil {
			return BookDiscoveryResult{}, classifyMediaError(err)
		}
		if m.BookSource == nil {
			return BookDiscoveryResult{}, classifyMediaError(extractor.ErrUnsupportedMedia)
		}
		origBook = m.BookSource
	}

	origin := extractor.BookWorkOrigin{
		SiteID:       origBook.SourceID,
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
	excludeID := origin.SiteID
	if origBook.ActiveSourceKind != "alternative" {
		excludeID = origBook.SourceID
	}

	discovered, failed := srcs.DiscoverAlternatives(ctx, origin, excludeID)
	if ctx.Err() != nil {
		return BookDiscoveryResult{}, classifyMediaError(ctx.Err())
	}

	// 合并：原始平台 + 既有显式绑定/当前激活源 + 新发现的候选（按 sourceId + sourceUrl 去重）。
	merged := make([]extractor.BookTextSource, 0, len(origBook.Sources)+len(discovered)+1)
	seen := map[string]bool{}
	add := func(item extractor.BookTextSource) {
		key := item.SourceID + "\x00" + item.SourceURL
		if seen[key] {
			return
		}
		seen[key] = true
		merged = append(merged, item)
	}
	if len(origBook.Sources) > 0 {
		for _, item := range origBook.Sources {
			add(item)
		}
	} else {
		add(extractor.BookTextSource{
			Kind:         "original",
			SourceID:     origBook.SourceID,
			SourceName:   origin.SourceName,
			SourceURL:    origin.SourceURL,
			Title:        origin.Title,
			Author:       origin.Author,
			ChapterCount: origin.ChapterCount,
			Edition:      origBook.Edition,
			Revision:     origBook.Revision,
			Active:       true,
		})
	}
	for _, item := range discovered {
		add(item)
	}
	if len(merged) <= 1 {
		return BookDiscoveryResult{Sources: nil, FailedSources: failed}, nil
	}
	return BookDiscoveryResult{Sources: merged, FailedSources: failed}, nil
}

// CancelBookSourceDiscovery 取消当前进行中的备选来源查询。
func (s *DesktopService) CancelBookSourceDiscovery() {
	s.discoveryMu.Lock()
	cancel := s.discoveryCancel
	s.discoveryCancel = nil
	s.discoveryMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// SwitchBookSource 在原始平台与已显式绑定或发现的备选书源之间互斥切换，始终重新加载目标来源的真实目录。
func (s *DesktopService) SwitchBookSource(originURL, targetSourceID, targetURL string) (MediaInfoResponse, error) {
	if originURL == "" || targetSourceID == "" {
		return MediaInfoResponse{}, classifyMediaError(extractor.ErrInvalidURL)
	}
	s.CancelBookSourceDiscovery()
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
	srcs := s.currentBookSources()
	if srcs != nil {
		srcs.AttachAlternatives(origBook)
	}
	// 切换回原始平台。
	if targetSourceID == origBook.SourceID && (targetURL == "" || targetURL == origBook.SourceURL) {
		s.saveExtractSnapshotForGeneration(generation, originURL, "", origMedia)
		return mediaResponseFromInfo(origMedia), nil
	}
	if srcs == nil {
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
	switched, err := srcs.InspectAlternate(ctx, origin, origBook.SourceID, origBook.Revision, targetSourceID, targetURL)
	if err != nil {
		return MediaInfoResponse{}, classifyMediaError(err)
	}
	if switched.CoverPreview == "" {
		switched.CoverPreview = origBook.CoverPreview
	}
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
			bookSrcs = s.currentBookSources()
		}
		if bookSrcs == nil {
			return extractor.ErrUnsupportedMedia
		}
		var resolvedSource media.BookChapterSource
		resolvedSource, book, err = bookSrcs.ResolveDownload(ctx, params.URL, opts)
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

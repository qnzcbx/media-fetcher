package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"media-fetcher/core/booksource"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/fanqie"
	"media-fetcher/core/extractor/jjwxc"
	"media-fetcher/core/media"
	"media-fetcher/pkg/fsutil"
)

const (
	frozenCatalogFile     = "catalog.json"
	maxFrozenCatalogBytes = 8 << 20
)

type frozenCatalogEnvelope struct {
	Data   json.RawMessage `json:"data"`
	Digest [32]byte        `json:"digest"`
}

type frozenBookCatalog struct {
	SourceID         string                     `json:"sourceId"`
	Revision         string                     `json:"revision"`
	WorkID           string                     `json:"workId"`
	Title            string                     `json:"title"`
	Author           string                     `json:"author,omitempty"`
	Description      string                     `json:"description,omitempty"`
	Cover            string                     `json:"cover,omitempty"`
	CoverPreview     string                     `json:"coverPreview,omitempty"`
	Language         string                     `json:"language,omitempty"`
	Edition          string                     `json:"edition,omitempty"`
	SourceName       string                     `json:"sourceName,omitempty"`
	SourceURL        string                     `json:"sourceUrl"`
	ActiveSourceKind string                     `json:"activeSourceKind,omitempty"`
	Origin           *extractor.BookWorkOrigin  `json:"origin,omitempty"`
	TotalChapters    int                        `json:"totalChapters"`
	Chapters         []frozenBookCatalogChapter `json:"chapters"`
}

type frozenBookCatalogChapter struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Volume       string `json:"volume,omitempty"`
	Order        int    `json:"order,omitempty"`
	URL          string `json:"url,omitempty"`
	AccessStatus string `json:"accessStatus,omitempty"`
}

func saveFrozenBookCatalog(workDir string, book extractor.BookSourceWork, selectedIDs []string) error {
	if workDir == "" || book.ID == "" || book.SourceID == "" || book.Revision == "" {
		return nil
	}
	want := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		want[id] = true
	}
	chapters := make([]frozenBookCatalogChapter, 0, len(selectedIDs))
	for _, ch := range book.Chapters {
		if len(want) > 0 && !want[ch.ID] {
			continue
		}
		if ch.Locked || ch.ID == "" {
			continue
		}
		chapters = append(chapters, frozenBookCatalogChapter{
			ID:           ch.ID,
			Title:        ch.Title,
			Volume:       ch.Volume,
			Order:        ch.Order,
			URL:          ch.URL,
			AccessStatus: ch.AccessStatus,
		})
	}
	if len(chapters) == 0 || (len(want) > 0 && len(chapters) != len(want)) {
		return nil
	}
	payload := frozenBookCatalog{
		SourceID:         book.SourceID,
		Revision:         book.Revision,
		WorkID:           book.ID,
		Title:            book.Title,
		Author:           book.Author,
		Description:      book.Description,
		Cover:            book.Cover,
		CoverPreview:     boundedCoverPreview(book.CoverPreview),
		Language:         book.Language,
		Edition:          book.Edition,
		SourceName:       book.SourceName,
		SourceURL:        book.SourceURL,
		ActiveSourceKind: book.ActiveSourceKind,
		Origin:           book.Origin,
		TotalChapters:    max(book.ChapterCount, len(book.Chapters)),
		Chapters:         chapters,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(frozenCatalogEnvelope{Data: data, Digest: sha256.Sum256(data)})
	if err != nil || len(raw) > maxFrozenCatalogBytes {
		return err
	}
	tmp, err := os.CreateTemp(workDir, ".catalog-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return fsutil.PublishFile(tmpName, filepath.Join(workDir, frozenCatalogFile), fsutil.StrategyReplace)
}

func loadFrozenBookCatalog(workDir string, opts media.BookArchiveOptions, workID string) (booksource.Book, bool) {
	if workDir == "" {
		return booksource.Book{}, false
	}
	f, err := os.Open(filepath.Join(workDir, frozenCatalogFile))
	if err != nil {
		return booksource.Book{}, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFrozenCatalogBytes+1))
	if err != nil || len(raw) > maxFrozenCatalogBytes {
		return booksource.Book{}, false
	}
	var env frozenCatalogEnvelope
	var cat frozenBookCatalog
	if json.Unmarshal(raw, &env) != nil || sha256.Sum256(env.Data) != env.Digest || json.Unmarshal(env.Data, &cat) != nil {
		return booksource.Book{}, false
	}
	if cat.SourceID != opts.SourceID || cat.Revision != opts.Revision || cat.WorkID != workID {
		return booksource.Book{}, false
	}
	if opts.ActiveSourceURL != "" && cat.SourceURL != opts.ActiveSourceURL {
		return booksource.Book{}, false
	}
	chapters := make([]extractor.BookSourceChapter, 0, len(cat.Chapters))
	byID := make(map[string]bool, len(cat.Chapters))
	for _, ch := range cat.Chapters {
		byID[ch.ID] = true
		chapters = append(chapters, extractor.BookSourceChapter{
			ID:           ch.ID,
			Title:        ch.Title,
			Volume:       ch.Volume,
			Order:        ch.Order,
			URL:          ch.URL,
			AccessStatus: ch.AccessStatus,
		})
	}
	for _, id := range opts.ChapterIDs {
		if !byID[id] {
			return booksource.Book{}, false
		}
	}
	return booksource.Book{
		ID:               cat.WorkID,
		Title:            cat.Title,
		Author:           cat.Author,
		Description:      cat.Description,
		Cover:            cat.Cover,
		CoverPreview:     cat.CoverPreview,
		Language:         cat.Language,
		Edition:          cat.Edition,
		ChapterCount:     max(cat.TotalChapters, len(chapters)),
		SourceID:         cat.SourceID,
		SourceName:       cat.SourceName,
		SourceURL:        cat.SourceURL,
		Revision:         cat.Revision,
		ActiveSourceKind: cat.ActiveSourceKind,
		Origin:           cat.Origin,
		Chapters:         chapters,
	}, true
}

func boundedCoverPreview(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "data:image/") || len(raw) > 512<<10 {
		return ""
	}
	return raw
}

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

func (s *DesktopService) cachedBookSnapshot(originURL string) (*extractor.MediaInfo, *extractor.BookSourceWork, string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.snapshot == nil || s.snapshot.media == nil || s.snapshot.media.BookSource == nil {
		return nil, nil, ""
	}
	b := s.snapshot.media.BookSource
	if s.snapshot.canonicalURL == originURL || (b.Origin != nil && b.Origin.SourceURL == originURL) || b.SourceURL == originURL {
		cpMedia := *s.snapshot.media
		cpBook := *b
		cpMedia.BookSource = &cpBook
		originCover := s.snapshot.originCover
		if originCover == "" && b.ActiveSourceKind != "alternative" {
			originCover = b.CoverPreview
		}
		return &cpMedia, &cpBook, originCover
	}
	return nil, nil, ""
}

func (s *DesktopService) saveBookSnapshotForGeneration(generation uint64, rawURL, originCover string, media *extractor.MediaInfo) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.snapshotGeneration != generation {
		return
	}
	s.clearSnapshotLocked()
	if media == nil || media.BookSource == nil {
		return
	}
	canonical := media.SourceURL
	if canonical == "" {
		canonical = rawURL
	}
	s.snapshot = &extractSnapshot{
		siteID:       strings.ToLower(media.SiteID),
		canonicalURL: canonical,
		originCover:  originCover,
		media:        media,
		expiresAt:    s.now().Add(10 * time.Minute),
	}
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

	_, origBook, _ := s.cachedBookSnapshot(originURL)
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

// SwitchBookSource 在原始平台与已显式绑定或发现的备选书源之间互斥切换；
// 优先复用后端已验证的原始作品元数据减少重复请求，且切源失败时不破坏此前已可用的快照。
func (s *DesktopService) SwitchBookSource(originURL, targetSourceID, targetURL string) (MediaInfoResponse, error) {
	if originURL == "" || targetSourceID == "" {
		return MediaInfoResponse{}, classifyMediaError(extractor.ErrInvalidURL)
	}
	s.CancelBookSourceDiscovery()
	ext, err := s.registry.Find(originURL)
	if err != nil {
		return MediaInfoResponse{}, classifyMediaError(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	srcs := s.currentBookSources()
	cachedMedia, cachedBook, cachedOriginCover := s.cachedBookSnapshot(originURL)

	// 判断是否切换回原始平台。
	isSwitchingToOrigin := false
	if cachedBook != nil {
		origID := cachedBook.SourceID
		origURL := cachedBook.SourceURL
		if cachedBook.Origin != nil {
			if cachedBook.ActiveSourceKind == "alternative" {
				origID = cachedBook.Origin.SiteID
				for _, item := range cachedBook.Sources {
					if item.Kind == "original" && item.SourceID != "" {
						origID = item.SourceID
						break
					}
				}
			}
			origURL = cachedBook.Origin.SourceURL
		}
		if targetSourceID == origID && (targetURL == "" || targetURL == origURL) {
			isSwitchingToOrigin = true
		}
	}

	// 切换回原始平台时，若当前快照并非原始平台目录，则重新提取原始平台目录。
	if isSwitchingToOrigin && cachedMedia != nil && cachedBook != nil && cachedBook.ActiveSourceKind != "alternative" {
		return mediaResponseFromInfo(cachedMedia), nil
	}

	var (
		origMedia      *extractor.MediaInfo
		origBook       *extractor.BookSourceWork
		origin         extractor.BookWorkOrigin
		originSourceID string
		originRevision string
		originCover    string
	)
	if cachedMedia != nil && cachedBook != nil && !isSwitchingToOrigin {
		// 切换至备选来源时复用已验证的原始作品元数据，不再重复请求原始平台。
		origMedia = cachedMedia
		origBook = cachedBook
		originCover = cachedOriginCover
		if originCover == "" && cachedBook.ActiveSourceKind != "alternative" {
			originCover = cachedBook.CoverPreview
		}
		if cachedBook.Origin != nil {
			origin = *cachedBook.Origin
		} else {
			origin = extractor.BookWorkOrigin{
				SiteID: cachedMedia.SiteID, WorkID: cachedBook.ID, Title: cachedBook.Title, Author: cachedBook.Author,
				SourceURL: cachedBook.SourceURL, SourceName: cachedBook.SourceName, ChapterCount: cachedBook.ChapterCount,
			}
		}
		originSourceID = cachedBook.SourceID
		originRevision = cachedBook.Revision
		if cachedBook.ActiveSourceKind == "alternative" {
			originSourceID = origin.SiteID
			originRevision = ""
			for _, item := range cachedBook.Sources {
				if item.Kind == "original" {
					if item.SourceID != "" {
						originSourceID = item.SourceID
					}
					originRevision = item.Revision
					break
				}
			}
		}
	} else {
		extracted, eerr := ext.Extract(ctx, originURL, extractor.ExtractOptions{})
		if eerr != nil {
			return MediaInfoResponse{}, classifyMediaError(eerr)
		}
		if extracted.BookSource == nil {
			return MediaInfoResponse{}, classifyMediaError(extractor.ErrUnsupportedMedia)
		}
		origMedia = extracted
		origBook = extracted.BookSource
		if srcs != nil {
			srcs.AttachAlternatives(origBook)
		}
		if targetSourceID == origBook.SourceID && (targetURL == "" || targetURL == origBook.SourceURL) {
			gen := s.resetExtractSnapshot()
			s.saveExtractSnapshotForGeneration(gen, originURL, "", origMedia)
			return mediaResponseFromInfo(origMedia), nil
		}
		originCover = origBook.CoverPreview
		originSourceID = origBook.SourceID
		originRevision = origBook.Revision
		origin = extractor.BookWorkOrigin{
			SiteID: origMedia.SiteID, WorkID: origBook.ID, Title: origBook.Title, Author: origBook.Author,
			SourceURL: origBook.SourceURL, SourceName: origBook.SourceName, ChapterCount: origBook.ChapterCount,
		}
		if origBook.Origin != nil {
			origin = *origBook.Origin
		}
	}

	if srcs == nil {
		return MediaInfoResponse{}, classifyMediaError(errors.New("未加载本地备选书源"))
	}
	switched, err := srcs.InspectAlternate(ctx, origin, originSourceID, originRevision, targetSourceID, targetURL)
	if err != nil {
		// 切源失败时不重置已有快照，保留用户原先已加载的目录。
		return MediaInfoResponse{}, classifyMediaError(err)
	}
	// 高置信同作品切源时优先采用已验证的原始平台封面（避免备选站错配封面覆盖全链路）；
	// 原平台无封面时再回退备选站封面；低置信/不匹配候选绝不强行套用原作品封面。
	activeHighConfidence := false
	for _, item := range switched.Sources {
		if item.Active && item.Kind == "alternative" && item.MatchConfidence == media.MatchHigh {
			activeHighConfidence = true
			break
		}
	}
	if activeHighConfidence && originCover != "" {
		switched.CoverPreview = originCover
		switched.Cover = ""
	} else if switched.CoverPreview == "" && activeHighConfidence {
		switched.CoverPreview = originCover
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
	// 仅在切源并成功取得目标目录后更新快照，并持续保留最初验证的原平台封面。
	gen := s.resetExtractSnapshot()
	s.saveBookSnapshotForGeneration(gen, originURL, originCover, switchedMedia)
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

	// 优先校验已冻结的后端目录快照，避免点击下载或暂停恢复时反复抓取数十页目录。
	frozen, hasFrozen := loadFrozenBookCatalog(params.workDir, opts, params.MediaID)

	if (opts.SourceID == fanqie.SiteID || opts.SourceID == jjwxc.SiteID) && opts.ActiveSourceKind != "alternative" {
		source, book, siteID, err = resolveNativeBookArchive(ctx, ext, params, opts, frozen, hasFrozen)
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
		if hasFrozen {
			prov, _, perr := bookSrcs.ResolveProvider(params.URL, opts)
			if perr != nil {
				err = perr
			} else {
				source = prov
				book = frozen
				siteID = media.BookSourceSite
			}
		} else {
			var resolvedSource media.BookProvider
			resolvedSource, book, err = bookSrcs.ResolveDownload(ctx, params.URL, opts)
			if err == nil {
				source = resolvedSource
				siteID = media.BookSourceSite
				_ = saveFrozenBookCatalog(params.workDir, book, opts.ChapterIDs)
			}
		}
	}
	if err != nil {
		log.Printf("[book-archive] task=%s stage=catalog source=%s err=%v", params.TaskID, opts.SourceID, err)
		if errors.Is(err, extractor.ErrNetworkFailed) {
			return errors.Join(media.ErrBookArchivePending, err)
		}
		return err
	}
	if book.ID != params.MediaID {
		return extractor.ErrResourceExpired
	}
	if book.CoverPreview == "" && params.CoverPreview != "" {
		book.CoverPreview = params.CoverPreview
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
		log.Printf("[book-archive] task=%s stage=archive source=%s err=%v", params.TaskID, opts.SourceID, err)
		if errors.Is(err, media.ErrBookArchivePending) {
			return err
		}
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
	if params.CoverPreview == "" && book.CoverPreview != "" {
		params.CoverPreview = book.CoverPreview
	}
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

// resolveNativeBookArchive 汇聚番茄小说与晋江文学城两个原生文学平台的目录与章节来源解析。
func resolveNativeBookArchive(
	ctx context.Context,
	ext extractor.Extractor,
	params DownloadParams,
	opts media.BookArchiveOptions,
	frozen extractor.BookSourceWork,
	hasFrozen bool,
) (media.BookChapterSource, extractor.BookSourceWork, string, error) {
	switch e := ext.(type) {
	case *fanqie.Extractor:
		if opts.SourceID != fanqie.SiteID {
			return nil, extractor.BookSourceWork{}, "", extractor.ErrUnsupportedMedia
		}
		if e.Revision() != opts.Revision {
			return nil, extractor.BookSourceWork{}, "", media.ErrBookSourceChanged
		}
		if hasFrozen {
			return e.BookChapterAdapter(frozen.ID), frozen, fanqie.SiteID, nil
		}
		target, perr := fanqie.ParseURL(params.URL)
		if perr != nil {
			return nil, extractor.BookSourceWork{}, "", perr
		}
		bookID := target.BookID
		if bookID == "" {
			bookID = params.MediaID
		}
		book, err := e.InspectBook(ctx, bookID)
		if err != nil {
			return nil, extractor.BookSourceWork{}, "", err
		}
		_ = saveFrozenBookCatalog(params.workDir, book, opts.ChapterIDs)
		return e.BookChapterAdapter(book.ID), book, fanqie.SiteID, nil
	case *jjwxc.Extractor:
		if opts.SourceID != jjwxc.SiteID {
			return nil, extractor.BookSourceWork{}, "", extractor.ErrUnsupportedMedia
		}
		if e.Revision() != opts.Revision {
			return nil, extractor.BookSourceWork{}, "", media.ErrBookSourceChanged
		}
		if hasFrozen {
			return e.BookChapterAdapter(frozen.ID), frozen, jjwxc.SiteID, nil
		}
		target, perr := jjwxc.ParseURL(params.URL)
		if perr != nil {
			return nil, extractor.BookSourceWork{}, "", perr
		}
		bookID := target.BookID
		if bookID == "" {
			bookID = params.MediaID
		}
		book, err := e.InspectBook(ctx, bookID)
		if err != nil {
			return nil, extractor.BookSourceWork{}, "", err
		}
		_ = saveFrozenBookCatalog(params.workDir, book, opts.ChapterIDs)
		return e.BookChapterAdapter(book.ID), book, jjwxc.SiteID, nil
	default:
		return nil, extractor.BookSourceWork{}, "", extractor.ErrUnsupportedMedia
	}
}

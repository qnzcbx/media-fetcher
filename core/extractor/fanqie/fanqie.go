package fanqie

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const (
	SiteID     = "fanqie"
	SourceName = "番茄小说"

	maxPageBytes      = 4 << 20
	maxDirectoryBytes = 8 << 20
	maxCoverBytes     = 2 << 20
	minRequestGap     = 250 * time.Millisecond
	browserUA         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	bookPathRe    = regexp.MustCompile(`^/page/([1-9][0-9]{0,23})/?$`)
	chapterPathRe = regexp.MustCompile(`^/reader/([1-9][0-9]{0,23})/?$`)
	numericIDRe   = regexp.MustCompile(`^[1-9][0-9]{0,23}$`)
	// 仅替换 JSON 属性值位置的裸 undefined，避免误改字符串正文。
	jsUndefinedRe = regexp.MustCompile(`(:\s*)undefined(\s*[,}\]])`)
	jsonLDRe      = regexp.MustCompile(`(?is)<script[^>]*type=["']application/ld\+json["'][^>]*>(.*?)</script>`)
)

// Target 描述解析后的番茄小说官方链接目标。
type Target struct {
	BookID    string
	ChapterID string
	Canonical string
}

// ParseURL 识别番茄小说官方作品页与章节阅读页链接。
func ParseURL(raw string) (Target, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Opaque != "" || u.Port() != "" {
		return Target{}, extractor.ErrInvalidURL
	}
	host := strings.ToLower(u.Hostname())
	if !officialHost(host) {
		return Target{}, extractor.ErrInvalidURL
	}
	if m := bookPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
		return Target{BookID: m[1], Canonical: "https://fanqienovel.com/page/" + m[1]}, nil
	}
	if m := chapterPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
		return Target{ChapterID: m[1], Canonical: "https://fanqienovel.com/reader/" + m[1]}, nil
	}
	return Target{}, extractor.ErrInvalidURL
}

// CleanSource 返回规范化的番茄小说官方作品或章节链接。
func CleanSource(raw string) string {
	t, err := ParseURL(raw)
	if err != nil {
		return ""
	}
	return t.Canonical
}

func officialHost(host string) bool {
	return host == "fanqienovel.com" || host == "www.fanqienovel.com"
}

// CoverHost 仅放行番茄官方封面常用的字节 CDN 域名。
func CoverHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return strings.HasSuffix(host, ".byteimg.com") ||
		strings.HasSuffix(host, ".fqnovelpic.com") ||
		strings.HasSuffix(host, ".fanqiesdkpic.com") ||
		strings.HasSuffix(host, ".pstatp.com")
}

// NormalizeCover 校验并规范化番茄封面地址。
func NormalizeCover(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	return httpguard.NormalizeCDN(raw, CoverHost)
}

func trustedHost(host string) bool {
	return officialHost(strings.ToLower(host)) || CoverHost(host)
}

// Extractor 实现番茄小说官方公开页的原生解析与允许归档章节正文读取。
type Extractor struct {
	client       *http.Client
	coverClient  *http.Client
	baseOrigin   string
	revision     string
	gate         chan struct{}
	mu           sync.Mutex
	next         time.Time
	minInterval  time.Duration
	skipCoverB64 bool
}

// New 创建番茄小说原生解析器。
func New() *Extractor {
	direct := httpguard.NewTransport(trustedHost)
	proxyBase := httpguard.NewProxyBaseTransport()
	transport := httpguard.WithProxy(direct, proxyBase)
	pageClient := &http.Client{
		Transport: transport,
		Timeout:   22 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 || req.URL.Scheme != "https" || !officialHost(strings.ToLower(req.URL.Hostname())) {
				return errors.New("番茄小说重定向超出官方域名范围")
			}
			return nil
		},
	}
	coverClient := &http.Client{
		Transport: transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 || req.URL.Scheme != "https" || !CoverHost(req.URL.Hostname()) {
				return errors.New("番茄封面重定向超出官方 CDN 范围")
			}
			return nil
		},
	}
	sum := sha256.Sum256([]byte("fanqie-native-v1:" + webFontID))
	return &Extractor{
		client:      pageClient,
		coverClient: coverClient,
		baseOrigin:  "https://fanqienovel.com",
		revision:    hex.EncodeToString(sum[:]),
		gate:        make(chan struct{}, 1),
		minInterval: minRequestGap,
	}
}

var _ extractor.NativeBookExtractor = (*Extractor)(nil)

func (*Extractor) SiteID() string     { return SiteID }
func (e *Extractor) Revision() string { return e.revision }

func (*Extractor) ParseBookID(raw string) (string, error) {
	target, err := ParseURL(raw)
	if err != nil {
		return "", err
	}
	return target.BookID, nil
}

func (*Extractor) Match(raw string) bool {
	_, err := ParseURL(raw)
	return err == nil
}

// Extract 解析作品链接或章节链接，返回作品元数据、完整有序目录与章节访问状态。
func (e *Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if opt.AccountID != "" || opt.RequireAuth {
		return nil, extractor.ErrAPIDenied
	}
	target, err := ParseURL(raw)
	if err != nil {
		return nil, err
	}
	bookID := target.BookID
	if bookID == "" && target.ChapterID != "" {
		bookID, err = e.resolveBookIDFromChapter(ctx, target.ChapterID)
		if err != nil {
			return nil, err
		}
	}
	book, err := e.InspectBook(ctx, bookID)
	if err != nil {
		return nil, err
	}
	if !e.skipCoverB64 && book.Cover != "" {
		if data, mime, cerr := e.Cover(ctx, book.Cover); cerr == nil && len(data) > 0 {
			book.CoverPreview = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
		}
	}
	return &extractor.MediaInfo{
		ID:          book.ID,
		SiteID:      SiteID,
		Title:       book.Title,
		Author:      book.Author,
		CoverURL:    book.Cover,
		Type:        extractor.MediaTypeDocument,
		SourceURL:   book.SourceURL,
		IsAnonymous: true,
		BookSource:  &book,
	}, nil
}

// InspectBook 获取指定番茄作品 ID 的元数据与完整目录。
func (e *Extractor) InspectBook(ctx context.Context, bookID string) (extractor.BookSourceWork, error) {
	if !numericIDRe.MatchString(bookID) {
		return extractor.BookSourceWork{}, extractor.ErrInvalidURL
	}
	pageURL := e.baseOrigin + "/page/" + bookID
	rawHTML, finalURL, err := e.get(ctx, pageURL, "", "text/html,application/xhtml+xml", maxPageBytes)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	if finalURL != nil {
		if t, perr := ParseURL(finalURL.String()); perr != nil || t.BookID != bookID {
			return extractor.BookSourceWork{}, fmt.Errorf("%w：作品页重定向到了非目标页面", extractor.ErrResourceExpired)
		}
	}
	meta, err := parseBookPageMetadata(rawHTML, bookID)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	chapters, err := e.fetchDirectory(ctx, bookID)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	book := extractor.BookSourceWork{
		ID:               bookID,
		Title:            meta.Title,
		Author:           meta.Author,
		Description:      meta.Description,
		Cover:            meta.Cover,
		Language:         "zh-CN",
		Status:           meta.Status,
		ChapterCount:     len(chapters),
		SourceID:         SiteID,
		SourceName:       SourceName,
		SourceURL:        "https://fanqienovel.com/page/" + bookID,
		Revision:         e.revision,
		ActiveSourceKind: "original",
		Origin: &extractor.BookWorkOrigin{
			SiteID:       SiteID,
			WorkID:       bookID,
			Title:        meta.Title,
			Author:       meta.Author,
			SourceURL:    "https://fanqienovel.com/page/" + bookID,
			SourceName:   SourceName,
			ChapterCount: len(chapters),
		},
		Chapters: chapters,
	}
	return book, nil
}

func (e *Extractor) resolveBookIDFromChapter(ctx context.Context, chapterID string) (string, error) {
	if !numericIDRe.MatchString(chapterID) {
		return "", extractor.ErrInvalidURL
	}
	readerURL := e.baseOrigin + "/reader/" + chapterID
	rawHTML, finalURL, err := e.get(ctx, readerURL, "", "text/html,application/xhtml+xml", maxPageBytes)
	if err != nil {
		return "", err
	}
	if finalURL != nil {
		if t, perr := ParseURL(finalURL.String()); perr != nil || t.ChapterID != chapterID {
			return "", fmt.Errorf("%w：章节链接已失效或跳转到非阅读页", extractor.ErrResourceExpired)
		}
	}
	cd, err := parseReaderChapterData(rawHTML)
	if err != nil {
		return "", err
	}
	if !numericIDRe.MatchString(cd.BookID) || (cd.ItemID != "" && cd.ItemID != chapterID) {
		return "", fmt.Errorf("%w：无法从官方章节页确认所属作品", extractor.ErrResourceExpired)
	}
	return cd.BookID, nil
}

// Body 读取单个已确认可访问章节的完整正文。锁定、付费、未知状态章节直接拒绝而不发出网络请求。
func (e *Extractor) Body(ctx context.Context, chapter extractor.BookSourceChapter, _ map[string]bool) (*html.Node, error) {
	return e.BodyForBook(ctx, "", chapter)
}

// BodyForBook 读取单个章节正文，并在提供 expectedBookID 时校验章节归属。
func (e *Extractor) BodyForBook(ctx context.Context, expectedBookID string, chapter extractor.BookSourceChapter) (*html.Node, error) {
	if chapter.Locked || !numericIDRe.MatchString(chapter.ID) {
		return nil, fmt.Errorf("%w：章节已锁定或不可访问", extractor.ErrAPIDenied)
	}
	if chapter.AccessStatus != "" &&
		chapter.AccessStatus != extractor.ChapterAccessAvailable &&
		chapter.AccessStatus != extractor.ChapterAccessAuthorized {
		return nil, fmt.Errorf("%w：章节访问状态不可归档（%s）", extractor.ErrAPIDenied, chapter.AccessStatus)
	}
	readerURL := e.baseOrigin + "/reader/" + chapter.ID
	referer := ""
	if expectedBookID != "" {
		referer = e.baseOrigin + "/page/" + expectedBookID
	}
	rawHTML, finalURL, err := e.get(ctx, readerURL, referer, "text/html,application/xhtml+xml", maxPageBytes)
	if err != nil {
		return nil, err
	}
	if finalURL != nil {
		if t, perr := ParseURL(finalURL.String()); perr != nil || t.ChapterID != chapter.ID {
			return nil, fmt.Errorf("%w：阅读页重定向到了非目标章节", extractor.ErrAPIDenied)
		}
	}
	cd, err := parseReaderChapterData(rawHTML)
	if err != nil {
		return nil, err
	}
	if cd.ItemID != "" && cd.ItemID != chapter.ID {
		return nil, fmt.Errorf("%w：返回的章节身份与请求不匹配", extractor.ErrResourceExpired)
	}
	if expectedBookID != "" && cd.BookID != "" && cd.BookID != expectedBookID {
		return nil, fmt.Errorf("%w：返回的章节不属于目标作品", extractor.ErrResourceExpired)
	}
	if isLockedReaderData(cd) {
		return nil, fmt.Errorf("%w：该章节在官方阅读页处于锁定或付费状态", extractor.ErrAPIDenied)
	}
	if strings.TrimSpace(cd.Content) == "" {
		return nil, fmt.Errorf("%w：官方阅读页未返回章节正文", extractor.ErrAPIDenied)
	}
	hasKnownFont := bytes.Contains(rawHTML, []byte(webFontID))
	paragraphs, totalRunes, err := extractParagraphs(cd.Content, hasKnownFont)
	if err != nil {
		return nil, err
	}
	if len(paragraphs) == 0 || totalRunes == 0 {
		return nil, errors.New("章节正文为空")
	}
	// 官方在部分受限场景下可能只返回约 200 字试读片段，结合字数声明做完整性校验。
	declaredWords := parseFlexInt(cd.ChapterWordNumber)
	if declaredWords >= 400 && totalRunes*3 < declaredWords {
		return nil, fmt.Errorf("%w：返回的正文过短（%d / 声明 %d 字），疑似试读片段而非完整正文", extractor.ErrAPIDenied, totalRunes, declaredWords)
	}
	root := &html.Node{Type: html.DocumentNode}
	for _, para := range paragraphs {
		p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
		p.AppendChild(&html.Node{Type: html.TextNode, Data: para})
		root.AppendChild(p)
	}
	return root, nil
}

// BookChapterAdapter 为特定作品固定 expectedBookID，满足 extractor.BookChapterSource 接口。
func (e *Extractor) BookChapterAdapter(bookID string) extractor.BookChapterSource {
	return &BookAdapter{ext: e, bookID: bookID}
}

type BookAdapter struct {
	ext    *Extractor
	bookID string
}

func (a *BookAdapter) Revision() string { return a.ext.Revision() }

func (a *BookAdapter) Body(ctx context.Context, chapter extractor.BookSourceChapter, _ map[string]bool) (*html.Node, error) {
	return a.ext.BodyForBook(ctx, a.bookID, chapter)
}

func (a *BookAdapter) Cover(ctx context.Context, raw string) ([]byte, string, error) {
	return a.ext.Cover(ctx, raw)
}

// Cover 读取官方封面并转换为 EPUB 兼容的 JPEG/PNG 字节。
func (e *Extractor) Cover(ctx context.Context, raw string) ([]byte, string, error) {
	normalized := NormalizeCover(raw)
	if normalized == "" {
		return nil, "", nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, normalized, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Referer", "https://fanqienovel.com/")
	req.Header.Set("Accept", "image/jpeg,image/png,image/webp,*/*")
	resp, err := downloader.Do(e.coverClient, req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("番茄封面请求失败（HTTP %d）", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxCoverBytes {
		return nil, "", errors.New("番茄封面响应无效或过大")
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 || cfg.Height > (8<<20)/cfg.Width {
		return nil, "", errors.New("番茄封面图片格式或尺寸不受支持")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	if kind == "jpeg" || kind == "png" {
		return data, "image/" + kind, nil
	}
	// 若 CDN 返回 WebP 等格式，转为 PNG 以便 EPUB 3 通用阅读器兼容。
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/png", nil
}

func (e *Extractor) get(ctx context.Context, rawURL, referer, accept string, limit int64) ([]byte, *url.URL, error) {
	select {
	case e.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	defer func() { <-e.gate }()

	e.mu.Lock()
	delay := time.Until(e.next)
	e.mu.Unlock()
	if delay > 0 {
		if delay > 2*time.Second {
			return nil, nil, fmt.Errorf("%w：番茄小说要求稍后重试", extractor.ErrNetworkFailed)
		}
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	defer func() {
		gap := e.minInterval
		if gap <= 0 {
			return
		}
		e.mu.Lock()
		if time.Until(e.next) < gap {
			e.next = time.Now().Add(gap)
		}
		e.mu.Unlock()
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := downloader.Do(e.client, req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, fmt.Errorf("%w：无法访问番茄小说（%v）", extractor.ErrNetworkFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		backoff := time.Now().Add(30 * time.Second)
		if retry := strings.TrimSpace(resp.Header.Get("Retry-After")); retry != "" {
			if at, err := http.ParseTime(retry); err == nil && at.After(backoff) {
				backoff = at
			} else if sec, err := strconv.Atoi(retry); err == nil && sec > 30 {
				backoff = time.Now().Add(time.Duration(sec) * time.Second)
			}
		}
		e.mu.Lock()
		e.next = backoff
		e.mu.Unlock()
		return nil, nil, fmt.Errorf("%w：番茄小说请求频率受限（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, nil, fmt.Errorf("%w：番茄小说作品或章节不存在（HTTP %d）", extractor.ErrResourceExpired, resp.StatusCode)
	}
	if resp.StatusCode >= 500 {
		return nil, nil, fmt.Errorf("%w：番茄小说服务暂不可用（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("%w：番茄小说拒绝访问（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, nil, fmt.Errorf("%w：读取番茄小说响应失败", extractor.ErrNetworkFailed)
	}
	if int64(len(data)) > limit {
		return nil, nil, errors.New("番茄小说响应超出大小限制")
	}
	return data, resp.Request.URL, nil
}

type bookMetadata struct {
	Title       string
	Author      string
	Description string
	Cover       string
	Status      string
}

type initialStateEnvelope struct {
	Page   *pageState   `json:"page"`
	Reader *readerState `json:"reader"`
}

type pageState struct {
	BookID         string          `json:"bookId"`
	BookName       string          `json:"bookName"`
	Author         string          `json:"author"`
	AuthorName     string          `json:"authorName"`
	Abstract       string          `json:"abstract"`
	Description    string          `json:"description"`
	ThumbURI       string          `json:"thumbUri"`
	ThumbURL       string          `json:"thumbUrl"`
	CreationStatus json.RawMessage `json:"creationStatus"`
}

type readerState struct {
	ChapterData *readerChapterData `json:"chapterData"`
}

type readerChapterData struct {
	BookID            string          `json:"bookId"`
	ItemID            string          `json:"itemId"`
	Title             string          `json:"title"`
	Content           string          `json:"content"`
	NeedPay           *int            `json:"needPay"`
	IsChapterLock     *bool           `json:"isChapterLock"`
	IsPaidPublication *bool           `json:"isPaidPublication"`
	IsPaidStory       *bool           `json:"isPaidStory"`
	ChapterWordNumber json.RawMessage `json:"chapterWordNumber"`
}

func parseFlexInt(raw json.RawMessage) int {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

func parseBookPageMetadata(rawHTML []byte, expectedBookID string) (bookMetadata, error) {
	hasKnownFont := bytes.Contains(rawHTML, []byte(webFontID))
	if stateJSON, err := extractInitialStateJSON(rawHTML); err == nil {
		var env initialStateEnvelope
		if err := json.Unmarshal(stateJSON, &env); err == nil && env.Page != nil {
			p := env.Page
			if p.BookID != "" && p.BookID != expectedBookID {
				return bookMetadata{}, fmt.Errorf("%w：作品页返回的 bookId 与链接不匹配", extractor.ErrResourceExpired)
			}
			title, err := decodeText(strings.TrimSpace(p.BookName), hasKnownFont)
			if err != nil {
				return bookMetadata{}, err
			}
			if title != "" {
				authorRaw := strings.TrimSpace(p.AuthorName)
				if authorRaw == "" {
					authorRaw = strings.TrimSpace(p.Author)
				}
				author, err := decodeText(authorRaw, hasKnownFont)
				if err != nil {
					return bookMetadata{}, err
				}
				descRaw := strings.TrimSpace(p.Abstract)
				if descRaw == "" {
					descRaw = strings.TrimSpace(p.Description)
				}
				desc, err := decodeText(descRaw, hasKnownFont)
				if err != nil {
					return bookMetadata{}, err
				}
				cover := NormalizeCover(p.ThumbURI)
				if cover == "" {
					cover = NormalizeCover(p.ThumbURL)
				}
				return bookMetadata{
					Title:       title,
					Author:      author,
					Description: desc,
					Cover:       cover,
					Status:      parseCreationStatus(p.CreationStatus),
				}, nil
			}
		}
	}
	// JSON-LD 回退（不虚构任何缺失字段）。
	for _, m := range jsonLDRe.FindAllSubmatch(rawHTML, -1) {
		var ld struct {
			Type        string `json:"@type"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Image       string `json:"image"`
			Author      struct {
				Name string `json:"name"`
			} `json:"author"`
		}
		if json.Unmarshal(bytes.TrimSpace(m[1]), &ld) == nil && strings.EqualFold(ld.Type, "Book") && strings.TrimSpace(ld.Name) != "" {
			title, err := decodeText(strings.TrimSpace(ld.Name), hasKnownFont)
			if err != nil {
				return bookMetadata{}, err
			}
			author, _ := decodeText(strings.TrimSpace(ld.Author.Name), hasKnownFont)
			desc, _ := decodeText(strings.TrimSpace(ld.Description), hasKnownFont)
			return bookMetadata{
				Title:       title,
				Author:      author,
				Description: desc,
				Cover:       NormalizeCover(ld.Image),
			}, nil
		}
	}
	return bookMetadata{}, errors.New("无法从番茄小说作品页解析书目信息")
}

func parseCreationStatus(raw json.RawMessage) string {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	switch s {
	case "0":
		return "已完结"
	case "1":
		return "连载中"
	default:
		return ""
	}
}

type directoryResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		VolumeNameList        []string               `json:"volumeNameList"`
		ChapterListWithVolume [][]directoryEntryItem `json:"chapterListWithVolume"`
	} `json:"data"`
}

type directoryEntryItem struct {
	ItemID            string `json:"itemId"`
	Title             string `json:"title"`
	VolumeName        string `json:"volume_name"`
	NeedPay           *int   `json:"needPay"`
	IsChapterLock     *bool  `json:"isChapterLock"`
	IsPaidPublication *bool  `json:"isPaidPublication"`
	IsPaidStory       *bool  `json:"isPaidStory"`
}

func (e *Extractor) fetchDirectory(ctx context.Context, bookID string) ([]extractor.BookSourceChapter, error) {
	endpoint := e.baseOrigin + "/api/reader/directory/detail?bookId=" + url.QueryEscape(bookID)
	referer := e.baseOrigin + "/page/" + bookID
	raw, _, err := e.get(ctx, endpoint, referer, "application/json", maxDirectoryBytes)
	if err != nil {
		return nil, err
	}
	return parseDirectoryJSON(raw)
}

func parseDirectoryJSON(raw []byte) ([]extractor.BookSourceChapter, error) {
	var resp directoryResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, errors.New("番茄小说目录响应格式无效")
	}
	if resp.Code != 0 {
		msg := strings.TrimSpace(resp.Message)
		if msg == "" {
			msg = fmt.Sprintf("code=%d", resp.Code)
		}
		return nil, fmt.Errorf("%w：番茄小说目录接口返回错误（%s）", extractor.ErrAPIDenied, msg)
	}
	var chapters []extractor.BookSourceChapter
	seen := make(map[string]bool)
	for volIdx, vol := range resp.Data.ChapterListWithVolume {
		defaultVol := ""
		if volIdx < len(resp.Data.VolumeNameList) {
			defaultVol = strings.TrimSpace(resp.Data.VolumeNameList[volIdx])
		}
		for _, item := range vol {
			id := strings.TrimSpace(item.ItemID)
			title := strings.TrimSpace(item.Title)
			if title == "" {
				continue
			}
			if decoded, err := decodeText(title, true); err == nil {
				title = decoded
			}
			volume := strings.TrimSpace(item.VolumeName)
			if volume == "" {
				volume = defaultVol
			}
			access, locked := classifyDirectoryAccess(id, item)
			if id != "" {
				if seen[id] {
					continue
				}
				seen[id] = true
			}
			chURL := ""
			if numericIDRe.MatchString(id) {
				chURL = "https://fanqienovel.com/reader/" + id
			}
			chapters = append(chapters, extractor.BookSourceChapter{
				ID:           id,
				Title:        title,
				Volume:       volume,
				Order:        len(chapters) + 1,
				URL:          chURL,
				Locked:       locked,
				AccessStatus: access,
			})
		}
	}
	if len(chapters) == 0 {
		return nil, errors.New("番茄小说目录为空")
	}
	return chapters, nil
}

func classifyDirectoryAccess(id string, item directoryEntryItem) (string, bool) {
	if !numericIDRe.MatchString(id) {
		return extractor.ChapterAccessUnavailable, true
	}
	if (item.IsChapterLock != nil && *item.IsChapterLock) ||
		(item.NeedPay != nil && *item.NeedPay != 0) ||
		(item.IsPaidPublication != nil && *item.IsPaidPublication) ||
		(item.IsPaidStory != nil && *item.IsPaidStory) {
		return extractor.ChapterAccessLocked, true
	}
	if item.IsChapterLock != nil && item.NeedPay != nil {
		return extractor.ChapterAccessAvailable, false
	}
	// 上游未明确返回权限标记时保持 unknown，绝不伪装成已确认可访问。
	return extractor.ChapterAccessUnknown, true
}

func isLockedReaderData(cd *readerChapterData) bool {
	if cd == nil {
		return true
	}
	if (cd.IsChapterLock != nil && *cd.IsChapterLock) ||
		(cd.NeedPay != nil && *cd.NeedPay != 0) ||
		(cd.IsPaidPublication != nil && *cd.IsPaidPublication) ||
		(cd.IsPaidStory != nil && *cd.IsPaidStory) {
		return true
	}
	return false
}

func parseReaderChapterData(rawHTML []byte) (*readerChapterData, error) {
	stateJSON, err := extractInitialStateJSON(rawHTML)
	if err != nil {
		return nil, err
	}
	var env initialStateEnvelope
	if err := json.Unmarshal(stateJSON, &env); err != nil {
		return nil, errors.New("无法解析番茄阅读页初始状态")
	}
	if env.Reader == nil || env.Reader.ChapterData == nil {
		return nil, errors.New("番茄阅读页缺少章节正文数据")
	}
	return env.Reader.ChapterData, nil
}

// extractInitialStateJSON 使用括号配对扫描 window.__INITIAL_STATE__ 的完整 JSON 对象，避免脆弱正则截断。
func extractInitialStateJSON(rawHTML []byte) ([]byte, error) {
	marker := []byte("window.__INITIAL_STATE__")
	idx := bytes.Index(rawHTML, marker)
	if idx < 0 {
		return nil, errors.New("页面不包含 window.__INITIAL_STATE__")
	}
	rest := rawHTML[idx+len(marker):]
	eq := bytes.IndexByte(rest, '=')
	if eq < 0 {
		return nil, errors.New("页面状态赋值格式无效")
	}
	rest = rest[eq+1:]
	start := bytes.IndexByte(rest, '{')
	if start < 0 {
		return nil, errors.New("页面状态对象起始无效")
	}
	rest = rest[start:]
	depth := 0
	inString := false
	escaped := false
	end := -1
	for i, b := range rest {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i + 1
			}
		}
		if end > 0 {
			break
		}
	}
	if end <= 0 {
		return nil, errors.New("页面状态对象未完整闭合")
	}
	obj := rest[:end]
	return jsUndefinedRe.ReplaceAll(obj, []byte(`${1}null${2}`)), nil
}

func extractParagraphs(rawContent string, knownFont bool) ([]string, int, error) {
	doc, err := html.Parse(strings.NewReader("<html><body>" + rawContent + "</body></html>"))
	if err != nil {
		return nil, 0, errors.New("章节正文 HTML 解析失败")
	}
	var paragraphs []string
	totalRunes := 0
	collectText := func(n *html.Node) string {
		var sb strings.Builder
		for cur := range n.Descendants() {
			if cur.Type == html.TextNode {
				sb.WriteString(cur.Data)
			}
		}
		return sb.String()
	}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "p" {
			continue
		}
		decoded, err := decodeText(collectText(n), knownFont)
		if err != nil {
			return nil, 0, err
		}
		cleaned := cleanParagraph(decoded)
		if cleaned == "" {
			continue
		}
		paragraphs = append(paragraphs, cleaned)
		for _, r := range cleaned {
			if !unicode.IsSpace(r) {
				totalRunes++
			}
		}
	}
	return paragraphs, totalRunes, nil
}

func decodeText(raw string, knownFont bool) (string, error) {
	hasPUA := false
	for _, r := range raw {
		if isPUA(r) {
			hasPUA = true
			break
		}
	}
	if !hasPUA {
		return raw, nil
	}
	if !knownFont {
		return "", errors.New("番茄阅读页字体版本已变更，无法可靠还原正文文本")
	}
	var sb strings.Builder
	sb.Grow(len(raw))
	for _, r := range raw {
		if isPUA(r) {
			mapped, ok := webFontMap[r]
			if !ok {
				return "", fmt.Errorf("番茄阅读页包含未识别的字体码点 U+%04X，拒绝保存乱码", r)
			}
			sb.WriteRune(mapped)
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String(), nil
}

func isPUA(r rune) bool {
	return r >= 0xE000 && r <= 0xF8FF
}

func cleanParagraph(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if r == '\uFEFF' || r == '\u200B' || r == '\u200C' || r == '\u200D' {
			continue
		}
		if unicode.IsControl(r) && r != '\t' {
			continue
		}
		sb.WriteRune(r)
	}
	return strings.TrimSpace(sb.String())
}

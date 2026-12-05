// Package qidian 实现起点中文网公开移动版 SSR 页面的原生解析与公开免费章节归档。
package qidian

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const (
	SiteID     = "qidian"
	SourceName = "起点中文网"

	maxPageBytes        = 8 << 20
	maxCoverBytes       = 2 << 20
	maxHTMLNodes        = 200000
	minRequestGap       = 250 * time.Millisecond
	defaultRetryAfter   = 3 * time.Second
	defaultMaxWaitDelay = 15 * time.Second
	mobileUA            = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
)

var (
	numericIDRe   = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	bookPathRe    = regexp.MustCompile(`^/book/([1-9][0-9]{0,18})(?:/catalog)?/?$`)
	legacyInfoRe  = regexp.MustCompile(`^/info/([1-9][0-9]{0,18})/?$`)
	chapterPathRe = regexp.MustCompile(`^/chapter/([1-9][0-9]{0,18})/([1-9][0-9]{0,18})/?$`)
	coverSizeRe   = regexp.MustCompile(`^(/qdbimg/[0-9]+/[0-9]+)/(?:90|150|180|300)$`)
	brTagRe       = regexp.MustCompile(`(?i)<br\s*/?>`)
)

// Target 描述解析后的起点中文网作品或章节链接目标。
type Target struct {
	BookID    string
	ChapterID string
	Canonical string
}

// ParseURL 识别起点中文网公开桌面/移动作品页、目录页与章节页链接。
func ParseURL(raw string) (Target, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Opaque != "" || u.Host != u.Hostname() {
		return Target{}, extractor.ErrInvalidURL
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "www.qidian.com", "qidian.com", "m.qidian.com":
		if m := chapterPathRe.FindStringSubmatch(u.Path); len(m) == 3 {
			return Target{
				BookID:    m[1],
				ChapterID: m[2],
				Canonical: "https://www.qidian.com/chapter/" + m[1] + "/" + m[2] + "/",
			}, nil
		}
		if m := bookPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return Target{
				BookID:    m[1],
				Canonical: "https://www.qidian.com/book/" + m[1] + "/",
			}, nil
		}
	case "book.qidian.com":
		if m := legacyInfoRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return Target{
				BookID:    m[1],
				Canonical: "https://www.qidian.com/book/" + m[1] + "/",
			}, nil
		}
	case "vipreader.qidian.com":
		if m := chapterPathRe.FindStringSubmatch(u.Path); len(m) == 3 {
			return Target{
				BookID:    m[1],
				ChapterID: m[2],
				Canonical: "https://www.qidian.com/chapter/" + m[1] + "/" + m[2] + "/",
			}, nil
		}
	}
	return Target{}, extractor.ErrInvalidURL
}

// CleanSource 将起点中文网作品或章节链接规整为干净的规范链接。
func CleanSource(raw string) string {
	target, err := ParseURL(raw)
	if err != nil {
		return ""
	}
	return target.Canonical
}

func officialPageHost(host string) bool {
	return strings.ToLower(host) == "m.qidian.com"
}

// CoverHost 限定起点官方封面域名白名单（阅文官方封面 CDN）。
func CoverHost(host string) bool {
	return strings.ToLower(host) == "bookcover.yuewen.com"
}

// NormalizeCover 规整起点官方封面地址，优先使用 600px 高清官方尺寸。
func NormalizeCover(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	} else if strings.HasPrefix(raw, "http://") {
		raw = "https://" + strings.TrimPrefix(raw, "http://")
	}
	normalized := httpguard.NormalizeCDN(raw, CoverHost)
	if normalized == "" {
		return ""
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return ""
	}
	if m := coverSizeRe.FindStringSubmatch(u.Path); len(m) == 2 {
		u.Path = m[1] + "/600"
		return u.String()
	}
	return normalized
}

func trustedHost(host string) bool {
	return officialPageHost(host) || CoverHost(host)
}

var errRedirectToRestricted = errors.New("起点页面重定向到受限或非目标区域")

// Extractor 实现起点中文网公开移动端 SSR 页面的解析与公开免费章节读取。
type Extractor struct {
	client       *http.Client
	coverClient  *http.Client
	baseOrigin   string
	revision     string
	gate         chan struct{}
	mu           sync.Mutex
	next         time.Time
	minInterval  time.Duration
	maxWaitDelay time.Duration
	skipCoverB64 bool
}

// New 创建起点中文网原生解析器。
func New() *Extractor {
	direct := httpguard.NewTransport(trustedHost)
	proxyBase := httpguard.NewProxyBaseTransport()
	transport := httpguard.WithProxy(direct, proxyBase)
	pageClient := &http.Client{
		Transport: transport,
		Timeout:   25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return extractor.ErrAPIDenied
			}
			host := strings.ToLower(req.URL.Hostname())
			path := strings.ToLower(req.URL.Path)
			if !officialPageHost(host) || strings.Contains(path, "login") || strings.Contains(path, "captcha") || strings.Contains(path, "verify") {
				return errRedirectToRestricted
			}
			req.Header.Del("Cookie")
			req.Header.Del("Authorization")
			return nil
		},
	}
	coverClient := &http.Client{
		Transport: transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !CoverHost(req.URL.Hostname()) {
				return extractor.ErrAPIDenied
			}
			return nil
		},
	}
	sum := sha256.Sum256([]byte("qidian-native-v1"))
	return &Extractor{
		client:      pageClient,
		coverClient: coverClient,
		baseOrigin:  "https://m.qidian.com",
		revision:    hex.EncodeToString(sum[:]),
		gate:        make(chan struct{}, 1),
		minInterval: minRequestGap,
	}
}

var _ extractor.NativeBookExtractor = (*Extractor)(nil)

func (*Extractor) SiteID() string     { return SiteID }
func (e *Extractor) Revision() string { return e.revision }

func (*Extractor) Match(raw string) bool {
	_, err := ParseURL(raw)
	return err == nil
}

func (*Extractor) ParseBookID(raw string) (string, error) {
	target, err := ParseURL(raw)
	if err != nil {
		return "", err
	}
	return target.BookID, nil
}

// Extract 解析起点作品页、目录页或章节页链接，返回作品元数据、完整有序目录与章节访问状态。
func (e *Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if opt.AccountID != "" || opt.RequireAuth {
		return nil, extractor.ErrAPIDenied
	}
	target, err := ParseURL(raw)
	if err != nil {
		return nil, err
	}
	book, err := e.InspectBook(ctx, target.BookID)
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

// InspectBook 获取指定起点作品 ID 的公开元数据、分卷及完整章节访问状态。
func (e *Extractor) InspectBook(ctx context.Context, bookID string) (extractor.BookSourceWork, error) {
	if !numericIDRe.MatchString(bookID) {
		return extractor.BookSourceWork{}, extractor.ErrInvalidURL
	}
	bookURL := e.baseOrigin + "/book/" + bookID + "/"
	bookHTML, finalBookURL, err := e.get(ctx, bookURL, "", "text/html,application/xhtml+xml,*/*;q=0.8", maxPageBytes)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	if finalBookURL != nil {
		if t, perr := ParseURL(finalBookURL.String()); perr != nil || t.BookID != bookID {
			return extractor.BookSourceWork{}, fmt.Errorf("%w：作品页重定向到了非目标页面", extractor.ErrResourceExpired)
		}
	}
	meta, err := parseBookPage(bookHTML, bookID)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}

	catURL := e.baseOrigin + "/book/" + bookID + "/catalog/"
	catHTML, finalCatURL, err := e.get(ctx, catURL, bookURL, "text/html,application/xhtml+xml,*/*;q=0.8", maxPageBytes)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	if finalCatURL != nil {
		if t, perr := ParseURL(finalCatURL.String()); perr != nil || t.BookID != bookID {
			return extractor.BookSourceWork{}, fmt.Errorf("%w：目录页重定向到了非目标页面", extractor.ErrResourceExpired)
		}
	}
	chapters, err := parseCatalogPage(catHTML, bookID)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	if len(chapters) == 0 {
		return extractor.BookSourceWork{}, errors.New("起点目录页未返回任何章节")
	}

	canonical := "https://www.qidian.com/book/" + bookID + "/"
	meta.SourceID = SiteID
	meta.SourceName = SourceName
	meta.SourceURL = canonical
	meta.Revision = e.revision
	meta.Language = "zh-CN"
	meta.ActiveSourceKind = "original"
	meta.ChapterCount = len(chapters)
	meta.Chapters = chapters
	meta.Origin = &extractor.BookWorkOrigin{
		SiteID:       SiteID,
		WorkID:       bookID,
		Title:        meta.Title,
		Author:       meta.Author,
		SourceURL:    canonical,
		SourceName:   SourceName,
		ChapterCount: len(chapters),
	}
	meta.Sources = []extractor.BookTextSource{{
		Kind:         "original",
		SourceID:     SiteID,
		SourceName:   SourceName,
		SourceURL:    canonical,
		Title:        meta.Title,
		Author:       meta.Author,
		ChapterCount: len(chapters),
		Revision:     e.revision,
		Active:       true,
	}}
	return meta, nil
}

// Body 读取单个已确认可访问的起点公开免费章节正文。
func (e *Extractor) Body(ctx context.Context, chapter extractor.BookSourceChapter, _ map[string]bool) (*html.Node, error) {
	if chapter.URL != "" {
		if target, err := ParseURL(chapter.URL); err == nil && target.BookID != "" {
			return e.BodyForBook(ctx, target.BookID, chapter)
		}
	}
	return nil, extractor.ErrInvalidURL
}

// BodyForBook 读取指定作品下单个公开免费章节的完整正文，严格拒绝 VIP、加密或截断试读内容。
func (e *Extractor) BodyForBook(ctx context.Context, expectedBookID string, chapter extractor.BookSourceChapter) (*html.Node, error) {
	if !numericIDRe.MatchString(expectedBookID) || chapter.Locked || !numericIDRe.MatchString(chapter.ID) {
		return nil, fmt.Errorf("%w：该章节为 VIP、已锁定或不可访问", extractor.ErrAPIDenied)
	}
	if chapter.AccessStatus != "" &&
		chapter.AccessStatus != extractor.ChapterAccessAvailable &&
		chapter.AccessStatus != extractor.ChapterAccessAuthorized {
		return nil, fmt.Errorf("%w：章节访问状态不可归档（%s）", extractor.ErrAPIDenied, chapter.AccessStatus)
	}
	chapterURL := e.baseOrigin + "/chapter/" + expectedBookID + "/" + chapter.ID + "/"
	referer := e.baseOrigin + "/book/" + expectedBookID + "/catalog/"
	rawHTML, finalURL, err := e.get(ctx, chapterURL, referer, "text/html,application/xhtml+xml,*/*;q=0.8", maxPageBytes)
	if err != nil {
		return nil, err
	}
	if finalURL != nil {
		t, perr := ParseURL(finalURL.String())
		if perr != nil || t.BookID != expectedBookID || t.ChapterID != chapter.ID {
			return nil, fmt.Errorf("%w：章节页面跳转到受限或非目标页面", extractor.ErrAPIDenied)
		}
	}
	return parseChapterPage(rawHTML, chapter.ID)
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

// Cover 读取起点官方封面 CDN 图像并校验格式与尺寸，必要时转换为 EPUB 通用 PNG。
func (e *Extractor) Cover(ctx context.Context, raw string) ([]byte, string, error) {
	normalized := NormalizeCover(raw)
	if normalized == "" {
		return nil, "", nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, normalized, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", mobileUA)
	req.Header.Set("Referer", "https://m.qidian.com/")
	req.Header.Set("Accept", "image/jpeg,image/png,image/webp,*/*")
	resp, err := downloader.Do(e.coverClient, req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("起点封面请求失败（HTTP %d）", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxCoverBytes {
		return nil, "", errors.New("起点封面响应无效或过大")
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !ebook.ValidImageConfig(cfg) || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, "", errors.New("起点封面图片格式或尺寸不受支持")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	if kind == "jpeg" || kind == "png" || kind == "gif" {
		return data, "image/" + kind, nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/png", nil
}

func (e *Extractor) maxCooldownWait() time.Duration {
	if e.maxWaitDelay > 0 {
		return e.maxWaitDelay
	}
	return defaultMaxWaitDelay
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
		if delay > e.maxCooldownWait() {
			return nil, nil, &extractor.RateLimitError{
				StatusCode: http.StatusTooManyRequests,
				RetryAfter: delay,
				Message:    fmt.Sprintf("起点中文网限频冷却中（需等待约 %d 秒）", int(delay.Seconds())+1),
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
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
	req.Header.Set("User-Agent", mobileUA)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Accept-Encoding", "gzip")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := downloader.Do(e.client, req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if errors.Is(err, errRedirectToRestricted) {
			return nil, nil, fmt.Errorf("%w：起点页面跳转到验证或受限区域", extractor.ErrAPIDenied)
		}
		return nil, nil, fmt.Errorf("%w：请求起点中文网失败（%v）", extractor.ErrNetworkFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		retryAfter := extractor.ParseRetryAfter(resp.Header.Get("Retry-After"), defaultRetryAfter)
		e.mu.Lock()
		if until := time.Now().Add(retryAfter); until.After(e.next) {
			e.next = until
		}
		e.mu.Unlock()
		return nil, nil, &extractor.RateLimitError{
			StatusCode: resp.StatusCode,
			RetryAfter: retryAfter,
			Message:    fmt.Sprintf("起点中文网暂缓响应（HTTP %d）", resp.StatusCode),
		}
	}
	if resp.StatusCode == http.StatusAccepted {
		return nil, nil, fmt.Errorf("%w：起点触发站点风控验证（HTTP 202），已停止重试", extractor.ErrAPIDenied)
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, nil, fmt.Errorf("%w：起点作品或章节不存在（HTTP %d）", extractor.ErrResourceExpired, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, nil, fmt.Errorf("%w：起点拒绝匿名访问（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}
	if resp.StatusCode >= 500 {
		return nil, nil, fmt.Errorf("%w：起点服务端异常（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("%w：起点返回异常状态（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}

	wire, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, fmt.Errorf("%w：读取起点页面响应失败（%v）", extractor.ErrNetworkFailed, err)
	}
	if int64(len(wire)) > limit {
		return nil, nil, errors.New("起点页面响应超过大小上限")
	}

	isGzip := strings.Contains(strings.ToLower(resp.Header.Get("Content-Encoding")), "gzip") ||
		(len(wire) >= 2 && wire[0] == 0x1f && wire[1] == 0x8b)
	if isGzip {
		gr, gerr := gzip.NewReader(bytes.NewReader(wire))
		if gerr != nil {
			return nil, nil, fmt.Errorf("%w：解压起点响应失败（%v）", extractor.ErrNetworkFailed, gerr)
		}
		defer gr.Close()
		body, rerr := io.ReadAll(io.LimitReader(gr, limit+1))
		if rerr != nil {
			return nil, nil, fmt.Errorf("%w：读取解压后的起点响应失败（%v）", extractor.ErrNetworkFailed, rerr)
		}
		if int64(len(body)) > limit {
			return nil, nil, errors.New("起点解压后页面超过大小上限")
		}
		return body, resp.Request.URL, nil
	}
	return wire, resp.Request.URL, nil
}

// ---------- SSR 页面 JSON 结构 ----------

type ssrEnvelope struct {
	PageContext struct {
		ErrorMsg  any `json:"errorMsg"`
		PageProps struct {
			PageData json.RawMessage `json:"pageData"`
		} `json:"pageProps"`
	} `json:"pageContext"`
}

type bookPageData struct {
	BookInfo *struct {
		BookID       json.Number `json:"bookId"`
		BookName     string      `json:"bookName"`
		AuthorName   string      `json:"authorName"`
		ActionStatus string      `json:"actionStatus"`
		BookStatus   string      `json:"bookStatus"`
		Desc         string      `json:"desc"`
	} `json:"bookInfo"`
}

type catalogPageData struct {
	BookID json.Number `json:"bookId"`
	VS     []struct {
		VN string `json:"vN"`
		VS int    `json:"vS"`
		CS []struct {
			ID  json.Number `json:"id"`
			CN  string      `json:"cN"`
			SS  int         `json:"sS"`
			Cnt int         `json:"cnt"`
		} `json:"cs"`
	} `json:"vs"`
}

type chapterPageData struct {
	RiskBE *struct {
		BE      int    `json:"be"`
		Message string `json:"message"`
	} `json:"riskbe"`
	ChapterInfo *struct {
		ChapterID   json.Number `json:"chapterId"`
		ChapterName string      `json:"chapterName"`
		VIPStatus   int         `json:"vipStatus"`
		IsBuy       int         `json:"isBuy"`
		LimitFree   int         `json:"limitFree"`
		CES         int         `json:"cES"`
		FEnS        int         `json:"fEnS"`
		WordsCount  int         `json:"wordsCount"`
		Content     string      `json:"content"`
		AuthorSay   string      `json:"authorSay"`
	} `json:"chapterInfo"`
}

// extractSSRPageData 从起点移动端 SSR HTML 中提取 vite-plugin-ssr_pageContext 的 pageData JSON，
// 同时可选提取 og:image 封面地址。
func extractSSRPageData(rawHTML []byte) (json.RawMessage, string, error) {
	doc, err := html.Parse(bytes.NewReader(rawHTML))
	if err != nil {
		return nil, "", err
	}
	var (
		ssrJSON string
		ogImage string
		nodes   int
	)
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n == nil || nodes >= maxHTMLNodes {
			return
		}
		nodes++
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Script:
				if attrValue(n, "id") == "vite-plugin-ssr_pageContext" {
					ssrJSON = strings.TrimSpace(textContent(n))
				}
			case atom.Meta:
				if ogImage == "" && strings.EqualFold(attrValue(n, "property"), "og:image") {
					ogImage = strings.TrimSpace(attrValue(n, "content"))
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if ssrJSON == "" {
		return nil, ogImage, fmt.Errorf("%w：未在起点公开页面中找到 SSR 数据（可能触发了验证页）", extractor.ErrAPIDenied)
	}
	var env ssrEnvelope
	dec := json.NewDecoder(strings.NewReader(ssrJSON))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil {
		return nil, ogImage, fmt.Errorf("解析起点 SSR 数据失败: %w", err)
	}
	if len(env.PageContext.PageProps.PageData) == 0 {
		return nil, ogImage, fmt.Errorf("%w：起点作品或章节不存在或已下架", extractor.ErrResourceExpired)
	}
	return env.PageContext.PageProps.PageData, ogImage, nil
}

func parseBookPage(rawHTML []byte, bookID string) (extractor.BookSourceWork, error) {
	pageData, ogImage, err := extractSSRPageData(rawHTML)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	var data bookPageData
	dec := json.NewDecoder(bytes.NewReader(pageData))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return extractor.BookSourceWork{}, fmt.Errorf("解析起点作品数据失败: %w", err)
	}
	if data.BookInfo == nil || strings.TrimSpace(data.BookInfo.BookName) == "" {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：起点作品不存在或未公开", extractor.ErrResourceExpired)
	}
	gotID := strings.TrimSpace(data.BookInfo.BookID.String())
	if gotID != "" && gotID != "0" && gotID != bookID {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：返回作品 ID 与目标不一致", extractor.ErrResourceExpired)
	}

	status := normalizeBookStatus(data.BookInfo.BookStatus, data.BookInfo.ActionStatus)
	cover := NormalizeCover(ogImage)
	if cover == "" {
		cover = NormalizeCover("https://bookcover.yuewen.com/qdbimg/349573/" + bookID + "/600")
	}

	return extractor.BookSourceWork{
		ID:          bookID,
		Title:       strings.TrimSpace(data.BookInfo.BookName),
		Author:      strings.TrimSpace(data.BookInfo.AuthorName),
		Description: cleanDescription(data.BookInfo.Desc),
		Status:      status,
		Cover:       cover,
	}, nil
}

func parseCatalogPage(rawHTML []byte, bookID string) ([]extractor.BookSourceChapter, error) {
	pageData, _, err := extractSSRPageData(rawHTML)
	if err != nil {
		return nil, err
	}
	var data catalogPageData
	dec := json.NewDecoder(bytes.NewReader(pageData))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return nil, fmt.Errorf("解析起点目录数据失败: %w", err)
	}
	var chapters []extractor.BookSourceChapter
	seen := make(map[string]bool)
	order := 0
	for _, vol := range data.VS {
		volName := strings.TrimSpace(vol.VN)
		for _, ch := range vol.CS {
			cid := strings.TrimSpace(ch.ID.String())
			title := strings.TrimSpace(ch.CN)
			if title == "" {
				continue
			}
			order++
			access := extractor.ChapterAccessLocked
			locked := true
			if !numericIDRe.MatchString(cid) {
				access = extractor.ChapterAccessLocked
				cid = fmt.Sprintf("locked-%d", order)
			} else if vol.VS == 0 && ch.SS == 1 {
				access = extractor.ChapterAccessAvailable
				locked = false
			}
			if seen[cid] {
				continue
			}
			seen[cid] = true
			chURL := ""
			if !locked {
				chURL = "https://www.qidian.com/chapter/" + bookID + "/" + cid + "/"
			}
			chapters = append(chapters, extractor.BookSourceChapter{
				ID:           cid,
				Title:        title,
				Volume:       volName,
				Order:        order,
				URL:          chURL,
				Locked:       locked,
				AccessStatus: access,
			})
		}
	}
	return chapters, nil
}

func parseChapterPage(rawHTML []byte, expectedChapterID string) (*html.Node, error) {
	pageData, _, err := extractSSRPageData(rawHTML)
	if err != nil {
		return nil, err
	}
	var data chapterPageData
	dec := json.NewDecoder(bytes.NewReader(pageData))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return nil, fmt.Errorf("解析起点章节数据失败: %w", err)
	}
	if data.RiskBE != nil && data.RiskBE.BE != 0 {
		return nil, fmt.Errorf("%w：起点章节触发风控校验（%s）", extractor.ErrAPIDenied, strings.TrimSpace(data.RiskBE.Message))
	}
	ci := data.ChapterInfo
	if ci == nil {
		return nil, fmt.Errorf("%w：未在起点章节页找到正文信息", extractor.ErrAPIDenied)
	}
	gotCID := strings.TrimSpace(ci.ChapterID.String())
	if gotCID != "" && gotCID != "0" && gotCID != expectedChapterID {
		return nil, fmt.Errorf("%w：返回的章节 ID 与目标不一致", extractor.ErrAPIDenied)
	}
	if ci.VIPStatus != 0 && ci.IsBuy == 0 && ci.LimitFree == 0 {
		return nil, fmt.Errorf("%w：该章节为起点 VIP 付费章节，匿名模式下不可归档", extractor.ErrAPIDenied)
	}
	if ci.CES != 0 || ci.FEnS != 0 {
		return nil, fmt.Errorf("%w：该章节正文受平台字体或内容加密保护，暂不支持匿名归档", extractor.ErrAPIDenied)
	}

	paragraphs := extractParagraphs(ci.Content)
	if len(paragraphs) == 0 {
		return nil, fmt.Errorf("%w：起点章节正文为空或需要订阅", extractor.ErrAPIDenied)
	}
	totalRunes := 0
	for _, p := range paragraphs {
		if isBlockedPlaceholder(p) {
			return nil, fmt.Errorf("%w：该章节返回了付费订阅提示而非完整正文", extractor.ErrAPIDenied)
		}
		totalRunes += utf8.RuneCountInString(p)
	}
	// 防止服务端返回试读截断片段被静默保存为完整正文。
	if ci.WordsCount >= 400 && totalRunes*3 < ci.WordsCount {
		return nil, fmt.Errorf("%w：返回的正文过短（%d / 声明 %d 字），疑似试读片段而非完整正文", extractor.ErrAPIDenied, totalRunes, ci.WordsCount)
	}

	root := &html.Node{Type: html.DocumentNode}
	for _, para := range paragraphs {
		p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
		p.AppendChild(&html.Node{Type: html.TextNode, Data: para})
		root.AppendChild(p)
	}
	if noteLines := cleanMultilineText(ci.AuthorSay); len(noteLines) > 0 {
		header := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
		header.AppendChild(&html.Node{Type: html.TextNode, Data: "作者说："})
		root.AppendChild(header)
		for _, line := range noteLines {
			p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
			p.AppendChild(&html.Node{Type: html.TextNode, Data: line})
			root.AppendChild(p)
		}
	}
	return root, nil
}

func extractParagraphs(contentHTML string) []string {
	contentHTML = strings.TrimSpace(contentHTML)
	if contentHTML == "" {
		return nil
	}
	doc, err := html.Parse(strings.NewReader("<html><body>" + contentHTML + "</body></html>"))
	if err != nil {
		return cleanMultilineText(contentHTML)
	}
	var out []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n == nil {
			return
		}
		if n.Type == html.ElementNode && (n.DataAtom == atom.P || n.DataAtom == atom.Div) {
			// 仅收集叶级段落，避免外层容器重复收集内层 <p>。
			hasBlockChild := false
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && (c.DataAtom == atom.P || c.DataAtom == atom.Div) {
					hasBlockChild = true
					break
				}
			}
			if !hasBlockChild {
				for _, line := range splitParagraphNode(n) {
					out = append(out, line)
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if len(out) == 0 {
		return cleanMultilineText(textContent(doc))
	}
	return out
}

func splitParagraphNode(n *html.Node) []string {
	var parts []string
	var cur strings.Builder
	flush := func() {
		s := trimParagraphSpaces(cur.String())
		cur.Reset()
		if s != "" {
			parts = append(parts, s)
		}
	}
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node == nil {
			return
		}
		if node.Type == html.ElementNode && node.DataAtom == atom.Br {
			flush()
			return
		}
		if node.Type == html.ElementNode && (node.DataAtom == atom.Script || node.DataAtom == atom.Style) {
			return
		}
		if node.Type == html.TextNode {
			cur.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	flush()
	return parts
}

func cleanDescription(raw string) string {
	lines := cleanMultilineText(raw)
	return strings.Join(lines, "\n")
}

func cleanMultilineText(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	replaced := brTagRe.ReplaceAllString(raw, "\n")
	replaced = html.UnescapeString(replaced)
	replaced = strings.ReplaceAll(replaced, "\r\n", "\n")
	replaced = strings.ReplaceAll(replaced, "\r", "\n")
	var out []string
	for _, line := range strings.Split(replaced, "\n") {
		if s := trimParagraphSpaces(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func trimParagraphSpaces(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\u3000' || r == '\u00a0'
	})
}

func normalizeBookStatus(bookStatus, actionStatus string) string {
	raw := strings.TrimSpace(bookStatus)
	if raw == "" {
		raw = strings.TrimSpace(actionStatus)
	}
	switch {
	case strings.Contains(raw, "完本") || strings.Contains(raw, "完结"):
		return "已完结"
	case strings.Contains(raw, "连载"):
		return "连载中"
	default:
		return raw
	}
}

func isBlockedPlaceholder(s string) bool {
	return strings.Contains(s, "请订阅后阅读") ||
		strings.Contains(s, "订阅本章节") ||
		strings.Contains(s, "本章节为VIP章节")
}

func attrValue(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func textContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node == nil {
			return
		}
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

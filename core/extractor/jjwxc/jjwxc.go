// Package jjwxc 实现晋江文学城官方公开网页的原生解析与公开免费章节归档。
package jjwxc

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/simplifiedchinese"

	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const (
	SiteID     = "jjwxc"
	SourceName = "晋江文学城"

	maxPageBytes        = 6 << 20
	maxCoverBytes       = 2 << 20
	maxHTMLNodes        = 180000
	minRequestGap       = 250 * time.Millisecond
	defaultRetryAfter   = 3 * time.Second
	defaultMaxWaitDelay = 15 * time.Second
	browserUA           = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	numericIDRe     = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	mobileBookRe    = regexp.MustCompile(`^/book2/([1-9][0-9]{0,18})/?$`)
	mobileChapterRe = regexp.MustCompile(`^/book2/([1-9][0-9]{0,18})/([1-9][0-9]{0,18})/?$`)
	whitespaceRe    = regexp.MustCompile(`\s+`)
)

// Target 描述解析后的晋江文学城官方作品或章节链接目标。
type Target struct {
	BookID    string
	ChapterID string
	Canonical string
}

// ParseURL 识别已实测验证的晋江官方桌面页与移动页作品/章节链接。
func ParseURL(raw string) (Target, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Opaque != "" || u.Port() != "" {
		return Target{}, extractor.ErrInvalidURL
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "www.jjwxc.net", "jjwxc.net":
		if strings.ToLower(strings.TrimRight(u.Path, "/")) != "/onebook.php" {
			return Target{}, extractor.ErrInvalidURL
		}
		q := u.Query()
		novelID := strings.TrimSpace(q.Get("novelid"))
		if !numericIDRe.MatchString(novelID) {
			return Target{}, extractor.ErrInvalidURL
		}
		chapterID := strings.TrimSpace(q.Get("chapterid"))
		if chapterID != "" {
			if !numericIDRe.MatchString(chapterID) {
				return Target{}, extractor.ErrInvalidURL
			}
			return Target{
				BookID:    novelID,
				ChapterID: chapterID,
				Canonical: "https://www.jjwxc.net/onebook.php?novelid=" + novelID + "&chapterid=" + chapterID,
			}, nil
		}
		return Target{
			BookID:    novelID,
			Canonical: "https://www.jjwxc.net/onebook.php?novelid=" + novelID,
		}, nil
	case "m.jjwxc.net", "wap.jjwxc.net":
		if m := mobileChapterRe.FindStringSubmatch(u.Path); len(m) == 3 {
			return Target{
				BookID:    m[1],
				ChapterID: m[2],
				Canonical: "https://www.jjwxc.net/onebook.php?novelid=" + m[1] + "&chapterid=" + m[2],
			}, nil
		}
		if m := mobileBookRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return Target{
				BookID:    m[1],
				Canonical: "https://www.jjwxc.net/onebook.php?novelid=" + m[1],
			}, nil
		}
		return Target{}, extractor.ErrInvalidURL
	default:
		return Target{}, extractor.ErrInvalidURL
	}
}

// CleanSource 返回规范化的晋江文学城官方作品或章节链接。
func CleanSource(raw string) string {
	t, err := ParseURL(raw)
	if err != nil {
		return ""
	}
	return t.Canonical
}

func officialPageHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "www.jjwxc.net" || h == "jjwxc.net"
}

// CoverHost 仅放行晋江官方静态封面子域，拒绝第三方外链图片域。
func CoverHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "static.jjwxc.net" || strings.HasSuffix(h, "-static.jjwxc.net")
}

// NormalizeCover 校验并规范化晋江官方封面地址。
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
	return httpguard.NormalizeCDN(raw, CoverHost)
}

func trustedHost(host string) bool {
	return officialPageHost(host) || CoverHost(host)
}

var errRedirectToRestricted = errors.New("晋江页面重定向到需登录或 VIP 区域")

// Extractor 实现晋江文学城官方公开页面的解析与公开免费章节读取。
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

// New 创建晋江文学城原生解析器。
func New() *Extractor {
	direct := httpguard.NewTransport(trustedHost)
	proxyBase := httpguard.NewProxyBaseTransport()
	transport := httpguard.WithProxy(direct, proxyBase)
	pageClient := &http.Client{
		Transport: transport,
		Timeout:   22 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			host := strings.ToLower(req.URL.Hostname())
			path := strings.ToLower(req.URL.Path)
			if host == "my.jjwxc.net" || strings.Contains(path, "onebook_vip.php") || strings.Contains(path, "login") {
				return errRedirectToRestricted
			}
			if len(via) >= 4 || (req.URL.Scheme != "https" && req.URL.Scheme != "http") || !officialPageHost(host) {
				return errors.New("晋江文学城重定向超出官方公开域名范围")
			}
			return nil
		},
	}
	coverClient := &http.Client{
		Transport: transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 || req.URL.Scheme != "https" || !CoverHost(req.URL.Hostname()) {
				return errors.New("晋江封面重定向超出官方静态域范围")
			}
			return nil
		},
	}
	sum := sha256.Sum256([]byte("jjwxc-native-v1"))
	return &Extractor{
		client:      pageClient,
		coverClient: coverClient,
		baseOrigin:  "https://www.jjwxc.net",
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

// Extract 解析晋江作品页或章节页链接，返回作品元数据、完整有序目录与章节访问状态。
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

// InspectBook 获取指定晋江作品 ID 的元数据、分卷及章节访问状态列表。
func (e *Extractor) InspectBook(ctx context.Context, bookID string) (extractor.BookSourceWork, error) {
	if !numericIDRe.MatchString(bookID) {
		return extractor.BookSourceWork{}, extractor.ErrInvalidURL
	}
	pageURL := e.baseOrigin + "/onebook.php?novelid=" + bookID
	rawHTML, contentType, finalURL, err := e.get(ctx, pageURL, "", "text/html,application/xhtml+xml,*/*;q=0.8", maxPageBytes)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	if finalURL != nil {
		if t, perr := ParseURL(finalURL.String()); perr != nil || t.BookID != bookID {
			return extractor.BookSourceWork{}, fmt.Errorf("%w：作品页重定向到了非目标页面", extractor.ErrResourceExpired)
		}
	}
	doc, decoded, err := decodeAndParseHTML(rawHTML, contentType)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	return parseBookDocument(doc, decoded, bookID)
}

// Body 读取单个已确认可访问的晋江公开章节正文；VIP、锁章、未知状态章节直接拒绝而不发请求。
func (e *Extractor) Body(ctx context.Context, chapter extractor.BookSourceChapter, _ map[string]bool) (*html.Node, error) {
	if chapter.URL != "" {
		if target, err := ParseURL(chapter.URL); err == nil && target.BookID != "" {
			return e.BodyForBook(ctx, target.BookID, chapter)
		}
	}
	return nil, extractor.ErrInvalidURL
}

// BodyForBook 读取指定作品下单个公开免费章节的正文，并在发请求前拒绝 VIP/锁章/未知状态章节。
func (e *Extractor) BodyForBook(ctx context.Context, expectedBookID string, chapter extractor.BookSourceChapter) (*html.Node, error) {
	if !numericIDRe.MatchString(expectedBookID) || chapter.Locked || !numericIDRe.MatchString(chapter.ID) {
		return nil, fmt.Errorf("%w：该章节为 VIP、已锁定或不可访问", extractor.ErrAPIDenied)
	}
	if chapter.AccessStatus != "" &&
		chapter.AccessStatus != extractor.ChapterAccessAvailable &&
		chapter.AccessStatus != extractor.ChapterAccessAuthorized {
		return nil, fmt.Errorf("%w：章节访问状态不可归档（%s）", extractor.ErrAPIDenied, chapter.AccessStatus)
	}
	chapterURL := e.baseOrigin + "/onebook.php?novelid=" + expectedBookID + "&chapterid=" + chapter.ID
	referer := e.baseOrigin + "/onebook.php?novelid=" + expectedBookID
	rawHTML, contentType, finalURL, err := e.get(ctx, chapterURL, referer, "text/html,application/xhtml+xml,*/*;q=0.8", maxPageBytes)
	if err != nil {
		return nil, err
	}
	if finalURL != nil {
		t, perr := ParseURL(finalURL.String())
		if perr != nil || t.BookID != expectedBookID || t.ChapterID != chapter.ID {
			return nil, fmt.Errorf("%w：章节页面跳转到受限或非目标页面", extractor.ErrAPIDenied)
		}
	}
	doc, decoded, err := decodeAndParseHTML(rawHTML, contentType)
	if err != nil {
		return nil, err
	}
	return parseChapterBodyDocument(doc, decoded, chapter.Title)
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

// Cover 读取晋江官方静态域封面并依据实际图像格式验证与转换（兼容服务端 Content-Type 与实际格式不一致情况）。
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
	req.Header.Set("Referer", "https://www.jjwxc.net/")
	req.Header.Set("Accept", "image/jpeg,image/png,image/webp,*/*")
	resp, err := downloader.Do(e.coverClient, req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("晋江封面请求失败（HTTP %d）", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxCoverBytes {
		return nil, "", errors.New("晋江封面响应无效或过大")
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !ebook.ValidImageConfig(cfg) || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, "", errors.New("晋江封面图片格式或尺寸不受支持")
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

func (e *Extractor) get(ctx context.Context, rawURL, referer, accept string, limit int64) ([]byte, string, *url.URL, error) {
	select {
	case e.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, "", nil, ctx.Err()
	}
	defer func() { <-e.gate }()

	e.mu.Lock()
	delay := time.Until(e.next)
	e.mu.Unlock()
	if delay > 0 {
		if delay > e.maxCooldownWait() {
			return nil, "", nil, &extractor.RateLimitError{
				StatusCode: http.StatusTooManyRequests,
				RetryAfter: delay,
				Message:    fmt.Sprintf("晋江文学城限频冷却中（需等待约 %d 秒）", int(delay.Seconds())+1),
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, "", nil, ctx.Err()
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
		return nil, "", nil, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Accept-Encoding", "gzip")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := downloader.Do(e.client, req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", nil, ctx.Err()
		}
		if errors.Is(err, errRedirectToRestricted) {
			return nil, "", nil, fmt.Errorf("%w：该页面需要登录或 VIP 订阅权限", extractor.ErrAPIDenied)
		}
		return nil, "", nil, fmt.Errorf("%w: 请求晋江文学城失败（%v）", extractor.ErrNetworkFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		retryAfter := extractor.ParseRetryAfter(resp.Header.Get("Retry-After"), defaultRetryAfter)
		e.mu.Lock()
		if until := time.Now().Add(retryAfter); until.After(e.next) {
			e.next = until
		}
		e.mu.Unlock()
		return nil, "", nil, &extractor.RateLimitError{
			StatusCode: resp.StatusCode,
			RetryAfter: retryAfter,
			Message:    fmt.Sprintf("晋江文学城暂缓响应（HTTP %d）", resp.StatusCode),
		}
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, "", nil, fmt.Errorf("%w：晋江作品或章节不存在（HTTP %d）", extractor.ErrResourceExpired, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, "", nil, fmt.Errorf("%w：晋江拒绝匿名访问（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}
	if resp.StatusCode >= 500 {
		return nil, "", nil, fmt.Errorf("%w：晋江服务端异常（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", nil, fmt.Errorf("%w：晋江返回异常状态（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}

	wire, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", nil, ctx.Err()
		}
		return nil, "", nil, fmt.Errorf("%w：读取晋江页面响应失败（%v）", extractor.ErrNetworkFailed, err)
	}
	if int64(len(wire)) > limit {
		return nil, "", nil, errors.New("晋江页面响应超过大小上限")
	}

	// 晋江桌面端部分节点即使未声明或按默认压缩也会下发 gzip 内容，统一执行有界解压。
	isGzip := strings.Contains(strings.ToLower(resp.Header.Get("Content-Encoding")), "gzip") ||
		(len(wire) >= 2 && wire[0] == 0x1f && wire[1] == 0x8b)
	if isGzip {
		gr, gerr := gzip.NewReader(bytes.NewReader(wire))
		if gerr != nil {
			return nil, "", nil, fmt.Errorf("%w：解压晋江 gzip 响应失败（%v）", extractor.ErrNetworkFailed, gerr)
		}
		defer gr.Close()
		decoded, derr := io.ReadAll(io.LimitReader(gr, limit+1))
		if derr != nil {
			return nil, "", nil, fmt.Errorf("%w：读取晋江 gzip 正文失败（%v）", extractor.ErrNetworkFailed, derr)
		}
		if int64(len(decoded)) > limit {
			return nil, "", nil, errors.New("晋江解压后页面超过大小上限")
		}
		wire = decoded
	}

	return wire, resp.Header.Get("Content-Type"), resp.Request.URL, nil
}

// decodeAndParseHTML 按声明编码（优先 GB18030 / UTF-8）安全解码并执行有界 HTML 解析。
func decodeAndParseHTML(raw []byte, contentType string) (*html.Node, string, error) {
	if len(raw) == 0 {
		return nil, "", errors.New("晋江返回空页面")
	}
	var decoded []byte
	enc, name, certain := charset.DetermineEncoding(raw, contentType)
	switch {
	case certain:
		r := enc.NewDecoder().Reader(bytes.NewReader(raw))
		b, err := io.ReadAll(io.LimitReader(r, maxPageBytes+1))
		if err != nil || len(b) > maxPageBytes {
			return nil, "", errors.New("晋江页面编码转换失败")
		}
		decoded = b
	case utf8.Valid(raw):
		decoded = raw
	default:
		// 晋江桌面页大量使用 GB18030 且 HTTP 头常省略 charset，无法确定且非合法 UTF-8 时优先用 GB18030 解码。
		_ = name
		r := simplifiedchinese.GB18030.NewDecoder().Reader(bytes.NewReader(raw))
		b, err := io.ReadAll(io.LimitReader(r, maxPageBytes+1))
		if err != nil || len(b) > maxPageBytes {
			return nil, "", errors.New("晋江 GB18030 编码解析失败")
		}
		decoded = b
	}

	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return nil, "", err
	}
	nodes := 0
	for range doc.Descendants() {
		nodes++
		if nodes > maxHTMLNodes {
			return nil, "", errors.New("晋江页面节点数超过上限")
		}
	}
	return doc, string(decoded), nil
}

// parseBookDocument 从晋江桌面作品页 DOM 提取书目元数据、分卷与真实章节状态。
func parseBookDocument(doc *html.Node, rawText, bookID string) (extractor.BookSourceWork, error) {
	if strings.Contains(rawText, "该文不存在或者已经删除") || strings.Contains(rawText, "文章不存在") {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：该晋江作品不存在或已删除", extractor.ErrResourceExpired)
	}
	if strings.Contains(rawText, "该文已被锁定") || strings.Contains(rawText, "文章已被锁") {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：该晋江作品已被锁定，无法访问", extractor.ErrAPIDenied)
	}

	var (
		title      string
		author     string
		status     string
		cover      string
		introNode  *html.Node
		tableNode  *html.Node
		singleNode *html.Node
	)

	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch {
		case tableNode == nil && n.Data == "table" && domAttr(n, "id") == "oneboolt":
			tableNode = n
		case singleNode == nil && n.Data == "div" && domAttr(n, "id") == "oneboolt":
			singleNode = n
		case introNode == nil && n.Data == "div" && domAttr(n, "id") == "novelintro":
			introNode = n
		case title == "" && n.Data == "span" && strings.EqualFold(domAttr(n, "itemprop"), "articleSection"):
			title = cleanTitle(domText(n))
		case author == "" && n.Data == "span" && strings.EqualFold(domAttr(n, "itemprop"), "author"):
			author = strings.TrimSpace(domText(n))
		case status == "" && n.Data == "span" && strings.EqualFold(domAttr(n, "itemprop"), "updataStatus"):
			status = strings.TrimSpace(domText(n))
		case cover == "" && n.Data == "img" && domHasClass(n, "noveldefaultimage"):
			if c := NormalizeCover(domAttr(n, "src")); c != "" {
				cover = c
			}
		}
	}
	if title == "" {
		for n := range doc.Descendants() {
			if n.Type == html.ElementNode && n.Data == "h1" && strings.EqualFold(domAttr(n, "itemprop"), "name") {
				title = cleanTitle(domText(n))
				if title != "" {
					break
				}
			}
		}
	}
	if title == "" {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：未能从晋江页面解析出作品标题", extractor.ErrResourceExpired)
	}

	desc := ""
	if introNode != nil {
		desc = strings.Join(domLines(introNode, false), "\n")
	}

	var chapters []extractor.BookSourceChapter
	if tableNode != nil {
		chapters = parseTableChapters(tableNode, bookID)
	} else if singleNode != nil {
		// 兼容无目录表的单章短篇作品页。
		chTitle := title
		for n := range singleNode.Descendants() {
			if n.Type == html.ElementNode && n.Data == "h2" {
				if t := strings.TrimSpace(domText(n)); t != "" {
					chTitle = t
					break
				}
			}
		}
		chapters = append(chapters, extractor.BookSourceChapter{
			ID:           "1",
			Title:        chTitle,
			Order:        1,
			URL:          "https://www.jjwxc.net/onebook.php?novelid=" + bookID + "&chapterid=1",
			AccessStatus: extractor.ChapterAccessAvailable,
		})
	}

	if len(chapters) == 0 {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：未在晋江作品页解析到有效章节目录", extractor.ErrResourceExpired)
	}

	canonical := "https://www.jjwxc.net/onebook.php?novelid=" + bookID
	sum := sha256.Sum256([]byte("jjwxc-native-v1"))
	return extractor.BookSourceWork{
		ID:               bookID,
		Title:            title,
		Author:           author,
		Description:      desc,
		Cover:            cover,
		Language:         "zh-CN",
		Status:           status,
		ChapterCount:     len(chapters),
		SourceID:         SiteID,
		SourceName:       SourceName,
		SourceURL:        canonical,
		Revision:         hex.EncodeToString(sum[:]),
		ActiveSourceKind: "original",
		Origin: &extractor.BookWorkOrigin{
			SiteID:       SiteID,
			WorkID:       bookID,
			Title:        title,
			Author:       author,
			SourceURL:    canonical,
			SourceName:   SourceName,
			ChapterCount: len(chapters),
		},
		Chapters: chapters,
	}, nil
}

func parseTableChapters(table *html.Node, bookID string) []extractor.BookSourceChapter {
	var chapters []extractor.BookSourceChapter
	currentVolume := ""
	seenIDs := map[string]bool{}

	for tr := range table.Descendants() {
		if tr.Type != html.ElementNode || tr.Data != "tr" {
			continue
		}
		// 分卷行：包含 <b class="volumnfont">
		if vol := findVolumeTitle(tr); vol != "" {
			currentVolume = vol
			continue
		}
		if !strings.EqualFold(domAttr(tr, "itemprop"), "chapter") {
			continue
		}
		tds := directChildrenByTag(tr, "td")
		if len(tds) < 2 {
			continue
		}
		numText := strings.TrimSpace(domText(tds[0]))
		titleCell := tds[1]
		cellText := strings.TrimSpace(domText(titleCell))
		if cellText == "" {
			continue
		}

		order := len(chapters) + 1
		var firstLink *html.Node
		for c := range titleCell.Descendants() {
			if c.Type == html.ElementNode && c.Data == "a" {
				firstLink = c
				break
			}
		}

		// 按页面真实状态严格分类：锁章 > VIP 付费章 > 公开免费章 > 状态未知。
		if isLockedCell(cellText, firstLink) {
			chTitle := cellText
			if chTitle == "" {
				chTitle = "[锁]"
			}
			chapters = append(chapters, extractor.BookSourceChapter{
				ID:           uniqueRestrictedID(seenIDs, "locked", numText, order),
				Title:        chTitle,
				Volume:       currentVolume,
				Order:        order,
				Locked:       true,
				AccessStatus: extractor.ChapterAccessLocked,
			})
			continue
		}

		if isVIPChapterRow(tr, titleCell, firstLink, cellText) {
			chTitle := cleanChapterTitle(firstLink, cellText)
			cid := extractChapterIDFromLink(firstLink, bookID)
			id := uniqueRestrictedID(seenIDs, "vip", cid, order)
			if cid == "" && numText != "" {
				id = uniqueRestrictedID(seenIDs, "vip", numText, order)
			}
			chapters = append(chapters, extractor.BookSourceChapter{
				ID:           id,
				Title:        chTitle,
				Volume:       currentVolume,
				Order:        order,
				Locked:       true,
				AccessStatus: extractor.ChapterAccessLocked,
			})
			continue
		}

		if firstLink != nil {
			if cid := extractFreeChapterID(domAttr(firstLink, "href"), bookID); cid != "" && !seenIDs[cid] {
				seenIDs[cid] = true
				chTitle := cleanChapterTitle(firstLink, cellText)
				chapters = append(chapters, extractor.BookSourceChapter{
					ID:           cid,
					Title:        chTitle,
					Volume:       currentVolume,
					Order:        order,
					URL:          "https://www.jjwxc.net/onebook.php?novelid=" + bookID + "&chapterid=" + cid,
					Locked:       false,
					AccessStatus: extractor.ChapterAccessAvailable,
				})
				continue
			}
		}

		// 既非明确免费公开链接、又非明确锁章/VIP，保守标记为状态未知并禁止归档。
		chapters = append(chapters, extractor.BookSourceChapter{
			ID:           uniqueRestrictedID(seenIDs, "unknown", numText, order),
			Title:        cleanChapterTitle(firstLink, cellText),
			Volume:       currentVolume,
			Order:        order,
			Locked:       true,
			AccessStatus: extractor.ChapterAccessUnknown,
		})
	}
	return chapters
}

func findVolumeTitle(tr *html.Node) string {
	for n := range tr.Descendants() {
		if n.Type == html.ElementNode && domHasClass(n, "volumnfont") {
			return strings.TrimSpace(domText(n))
		}
	}
	return ""
}

func isLockedCell(cellText string, link *html.Node) bool {
	if strings.Contains(cellText, "[锁]") || strings.Contains(cellText, "章节已被锁") || strings.Contains(cellText, "已锁定") {
		return true
	}
	if link == nil && (strings.Contains(cellText, "锁") || strings.Contains(cellText, "审核")) {
		return true
	}
	return false
}

func isVIPChapterRow(tr, cell, link *html.Node, cellText string) bool {
	if strings.Contains(cellText, "[VIP]") {
		return true
	}
	if strings.Contains(strings.ToLower(domAttr(tr, "itemprop")), "vip") {
		return true
	}
	for n := range cell.Descendants() {
		if n.Type == html.ElementNode && n.Data == "font" && strings.Contains(strings.ToUpper(domText(n)), "VIP") {
			return true
		}
	}
	if link == nil {
		return false
	}
	href := strings.ToLower(domAttr(link, "href"))
	rel := strings.ToLower(domAttr(link, "rel"))
	onclick := strings.ToLower(domAttr(link, "onclick"))
	return strings.Contains(href, "onebook_vip.php") ||
		strings.Contains(rel, "onebook_vip.php") ||
		strings.Contains(href, "my.jjwxc.net") ||
		strings.Contains(rel, "my.jjwxc.net") ||
		strings.Contains(onclick, "vip") ||
		(rel != "" && onclick != "")
}

func extractFreeChapterID(rawHref, expectedBookID string) string {
	rawHref = strings.TrimSpace(rawHref)
	if rawHref == "" {
		return ""
	}
	if strings.HasPrefix(rawHref, "//") {
		rawHref = "https:" + rawHref
	} else if strings.HasPrefix(rawHref, "/") {
		rawHref = "https://www.jjwxc.net" + rawHref
	}
	t, err := ParseURL(rawHref)
	if err != nil || t.BookID != expectedBookID || t.ChapterID == "" {
		return ""
	}
	return t.ChapterID
}

func extractChapterIDFromLink(link *html.Node, expectedBookID string) string {
	if link == nil {
		return ""
	}
	for _, raw := range []string{domAttr(link, "rel"), domAttr(link, "href")} {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "//") {
			raw = "https:" + raw
		}
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		q := u.Query()
		nid := strings.TrimSpace(q.Get("novelid"))
		cid := strings.TrimSpace(q.Get("chapterid"))
		if (nid == "" || nid == expectedBookID) && numericIDRe.MatchString(cid) {
			return cid
		}
	}
	return ""
}

func uniqueRestrictedID(seen map[string]bool, prefix, hint string, order int) string {
	base := prefix + "-" + strconv.Itoa(order)
	if numericIDRe.MatchString(hint) {
		base = prefix + "-" + hint
	}
	id := base
	for n := 2; seen[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	seen[id] = true
	return id
}

func cleanTitle(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "《》")
	return strings.TrimSpace(s)
}

func cleanChapterTitle(link *html.Node, fallback string) string {
	s := fallback
	if link != nil {
		if t := strings.TrimSpace(domText(link)); t != "" {
			s = t
		}
	}
	s = strings.TrimSpace(strings.ReplaceAll(s, "[VIP]", ""))
	if s == "" {
		return strings.TrimSpace(fallback)
	}
	return s
}

// parseChapterBodyDocument 提取公开免费章节的正文段落与可选“作者有话说”，并拦截锁章/登录/VIP 异常页。
func parseChapterBodyDocument(doc *html.Node, rawText, chapterTitle string) (*html.Node, error) {
	if strings.Contains(rawText, "而被作者或网站管理员锁定或删除") ||
		strings.Contains(rawText, "被锁章节") ||
		strings.Contains(rawText, "该章节已被锁定") {
		return nil, fmt.Errorf("%w：该章节已被锁定或删除", extractor.ErrAPIDenied)
	}
	if strings.Contains(rawText, "该文不存在或者已经删除") {
		return nil, fmt.Errorf("%w：章节所属作品不存在或已删除", extractor.ErrResourceExpired)
	}
	if strings.Contains(rawText, `id="contentvars"`) || strings.Contains(rawText, `id="contentlets"`) {
		return nil, fmt.Errorf("%w：该章节为受保护 VIP 内容，匿名模式无法访问", extractor.ErrAPIDenied)
	}

	var novelTextNode *html.Node
	var pccNode *html.Node
	var noteScriptNode *html.Node
	var readSmallNode *html.Node

	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch {
		case novelTextNode == nil && n.Data == "div" && domHasClass(n, "noveltext"):
			novelTextNode = n
		case pccNode == nil && n.Data == "div" && domAttr(n, "id") == "paragraph_comment_content":
			pccNode = n
		case noteScriptNode == nil && n.Data == "script" && domAttr(n, "id") == "note_str":
			noteScriptNode = n
		case readSmallNode == nil && n.Data == "div" && domHasClass(n, "readsmall"):
			readSmallNode = n
		}
	}

	if novelTextNode == nil && pccNode == nil {
		if strings.Contains(rawText, "购买VIP") || strings.Contains(rawText, "请先登录") {
			return nil, fmt.Errorf("%w：该章节需要登录或 VIP 订阅", extractor.ErrAPIDenied)
		}
		return nil, errors.New("未在晋江章节页找到正文容器")
	}

	var rawLines []string
	if pccNode != nil {
		rawLines = domLines(pccNode, false)
	} else {
		// 旧版页面正文直接位于 div.noveltext 下，需跳过内嵌的功能 div/导航/隐藏提示。
		rawLines = domLines(novelTextNode, true)
	}

	paragraphs := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		cleaned := cleanBodyLine(line, chapterTitle)
		if cleaned != "" {
			paragraphs = append(paragraphs, cleaned)
		}
	}
	if len(paragraphs) == 0 {
		return nil, errors.New("晋江章节页未提取到有效正文内容")
	}

	authorSay := extractAuthorSay(noteScriptNode, readSmallNode)

	root := &html.Node{Type: html.DocumentNode}
	for _, para := range paragraphs {
		p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
		p.AppendChild(&html.Node{Type: html.TextNode, Data: para})
		root.AppendChild(p)
	}
	if len(authorSay) > 0 {
		root.AppendChild(&html.Node{Type: html.ElementNode, Data: "hr", DataAtom: atom.Hr})
		label := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
		strong := &html.Node{Type: html.ElementNode, Data: "strong", DataAtom: atom.Strong}
		strong.AppendChild(&html.Node{Type: html.TextNode, Data: "作者有话说"})
		label.AppendChild(strong)
		root.AppendChild(label)

		quote := &html.Node{Type: html.ElementNode, Data: "blockquote", DataAtom: atom.Blockquote}
		for _, line := range authorSay {
			p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
			p.AppendChild(&html.Node{Type: html.TextNode, Data: line})
			quote.AppendChild(p)
		}
		root.AppendChild(quote)
	}
	return root, nil
}

func extractAuthorSay(noteScript, readSmall *html.Node) []string {
	var rawHTML string
	if noteScript != nil && noteScript.FirstChild != nil {
		var sb strings.Builder
		for c := noteScript.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode {
				sb.WriteString(c.Data)
			}
		}
		rawHTML = strings.TrimSpace(sb.String())
	}
	var lines []string
	if rawHTML != "" {
		nodes, err := html.ParseFragment(strings.NewReader(rawHTML), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
		if err == nil {
			wrap := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
			for _, n := range nodes {
				wrap.AppendChild(n)
			}
			lines = domLines(wrap, false)
		}
	} else if readSmall != nil {
		lines = domLines(readSmall, false)
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		s := strings.TrimSpace(line)
		s = strings.TrimPrefix(s, "作者有话要说：")
		s = strings.TrimPrefix(s, "作者有话说：")
		s = strings.TrimSpace(s)
		if s == "" || s == "作者有话说" || s == "作者有话要说" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func cleanBodyLine(line, chapterTitle string) string {
	s := strings.TrimSpace(strings.Trim(line, "\u3000\u00a0 \t\r\n"))
	s = strings.ReplaceAll(s, "@无限好文，尽在晋江文学城", "")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	switch s {
	case "请稍候", "请稍后", "插入书签", "[添加书签]", "[投诉]", "推荐给朋友", "[推荐给朋友]":
		return ""
	}
	if chapterTitle != "" && whitespaceRe.ReplaceAllString(s, "") == whitespaceRe.ReplaceAllString(chapterTitle, "") {
		return ""
	}
	return s
}

func domAttr(n *html.Node, key string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func domHasClass(n *html.Node, cls string) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	for _, part := range strings.Fields(domAttr(n, "class")) {
		if part == cls {
			return true
		}
	}
	return false
}

func directChildrenByTag(parent *html.Node, tag string) []*html.Node {
	var out []*html.Node
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == tag {
			out = append(out, c)
		}
	}
	return out
}

func domText(n *html.Node) string {
	if n == nil {
		return ""
	}
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.ElementNode && (cur.Data == "script" || cur.Data == "style" || cur.Data == "noscript") {
			return
		}
		if cur.Type == html.TextNode {
			sb.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.TrimSpace(whitespaceRe.ReplaceAllString(sb.String(), " "))
}

// domLines 将节点按块级标签与 <br> 拆分为净化的文本行；skipChildDivs 用于兼容旧版 noveltext 容器跳过内部工具栏 div。
func domLines(root *html.Node, skipChildDivs bool) []string {
	if root == nil {
		return nil
	}
	var sb strings.Builder
	var walk func(*html.Node, bool)
	walk = func(cur *html.Node, isRoot bool) {
		if cur.Type == html.ElementNode {
			switch cur.Data {
			case "script", "style", "noscript", "iframe", "form", "nav", "header", "footer":
				return
			case "div":
				if !isRoot && skipChildDivs {
					return
				}
				sb.WriteByte('\n')
			case "span":
				if domAttr(cur, "id") == "message" || domHasClass(cur, "favorite_novel") {
					return
				}
			case "br":
				sb.WriteByte('\n')
				return
			case "p", "li", "h1", "h2", "h3", "h4", "tr":
				sb.WriteByte('\n')
			}
		} else if cur.Type == html.TextNode {
			sb.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c, false)
		}
		if cur.Type == html.ElementNode {
			switch cur.Data {
			case "p", "div", "li", "h1", "h2", "h3", "h4", "tr":
				sb.WriteByte('\n')
			}
		}
	}
	walk(root, true)
	rawLines := strings.Split(strings.ReplaceAll(sb.String(), "\r\n", "\n"), "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		cleaned := strings.TrimSpace(strings.Trim(line, "\u3000\u00a0 \t"))
		if cleaned != "" {
			out = append(out, cleaned)
		}
	}
	return out
}

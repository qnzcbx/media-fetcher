// Package qqreader 实现 QQ 阅读官方公开网页接口的原生解析与公开免费章节归档。
package qqreader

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
	SiteID     = "qqreader"
	SourceName = "QQ 阅读"

	maxAPIBytes         = 8 << 20
	maxCoverBytes       = 2 << 20
	minRequestGap       = 250 * time.Millisecond
	defaultRetryAfter   = 3 * time.Second
	defaultMaxWaitDelay = 15 * time.Second
	browserUA           = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	numericIDRe   = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	bookPathRe    = regexp.MustCompile(`^/book-(?:detail|chapter)/([1-9][0-9]{0,18})/?$`)
	chapterPathRe = regexp.MustCompile(`^/book-read/([1-9][0-9]{0,18})/([1-9][0-9]{0,18})/?$`)
	htmlTagRe     = regexp.MustCompile(`<(?:p|br|div|h[1-6])\b`)
	brTagRe       = regexp.MustCompile(`(?i)<br\s*/?>`)
)

// Target 描述解析后的 QQ 阅读作品或章节链接目标。
type Target struct {
	BookID    string
	ChapterID string
	Canonical string
}

// ParseURL 识别 QQ 阅读公开桌面与移动作品页、目录页及章节页链接。
func ParseURL(raw string) (Target, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Opaque != "" || u.Host != u.Hostname() {
		return Target{}, extractor.ErrInvalidURL
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "book.qq.com", "www.book.qq.com", "ubook.reader.qq.com":
		if m := chapterPathRe.FindStringSubmatch(u.Path); len(m) == 3 {
			return Target{
				BookID:    m[1],
				ChapterID: m[2],
				Canonical: "https://book.qq.com/book-read/" + m[1] + "/" + m[2],
			}, nil
		}
		if m := bookPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return Target{
				BookID:    m[1],
				Canonical: "https://book.qq.com/book-detail/" + m[1],
			}, nil
		}
	case "ubook.qq.com":
		if strings.EqualFold(strings.TrimRight(u.Path, "/"), "/5/intro.html") {
			bid := strings.TrimSpace(u.Query().Get("bid"))
			if numericIDRe.MatchString(bid) {
				return Target{
					BookID:    bid,
					Canonical: "https://book.qq.com/book-detail/" + bid,
				}, nil
			}
		}
	}
	return Target{}, extractor.ErrInvalidURL
}

// CleanSource 将 QQ 阅读作品或章节链接规整为干净的规范链接。
func CleanSource(raw string) string {
	target, err := ParseURL(raw)
	if err != nil {
		return ""
	}
	return target.Canonical
}

func officialAPIHost(host string) bool {
	return strings.ToLower(host) == "book.qq.com"
}

// CoverHost 限定 QQ 阅读官方封面域名白名单。
func CoverHost(host string) bool {
	return strings.ToLower(host) == "wfqqreader-1252317822.image.myqcloud.com"
}

// NormalizeCover 规整 QQ 阅读官方封面地址。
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

// defaultCoverURL 根据作品 ID 拼接 QQ 阅读官方封面 CDN 规则路径。
func defaultCoverURL(bookID string) string {
	if !numericIDRe.MatchString(bookID) {
		return ""
	}
	prefix := bookID
	if len(prefix) > 3 {
		prefix = prefix[len(prefix)-3:]
	} else {
		prefix = strings.Repeat("0", 3-len(prefix)) + prefix
	}
	return fmt.Sprintf("https://wfqqreader-1252317822.image.myqcloud.com/cover/%s/%s/t5_%s.jpg", prefix, bookID, bookID)
}

func trustedHost(host string) bool {
	return officialAPIHost(host) || CoverHost(host)
}

var errRedirectToRestricted = errors.New("QQ 阅读接口重定向到受限或非目标区域")

// Extractor 实现 QQ 阅读官方公开作品详情、目录与免费章节正文读取。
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

// New 创建 QQ 阅读原生解析器。
func New() *Extractor {
	direct := httpguard.NewTransport(trustedHost)
	proxyBase := httpguard.NewProxyBaseTransport()
	transport := httpguard.WithProxy(direct, proxyBase)
	apiClient := &http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return extractor.ErrAPIDenied
			}
			host := strings.ToLower(req.URL.Hostname())
			path := strings.ToLower(req.URL.Path)
			if !officialAPIHost(host) || strings.Contains(path, "login") || strings.Contains(path, "captcha") {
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
	sum := sha256.Sum256([]byte("qqreader-native-v1"))
	return &Extractor{
		client:      apiClient,
		coverClient: coverClient,
		baseOrigin:  "https://book.qq.com",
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

// Extract 解析 QQ 阅读作品页、目录页或章节页链接，返回作品元数据、完整有序目录与章节访问状态。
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

// InspectBook 获取指定 QQ 阅读作品 ID 的公开元数据及完整章节访问状态列表。
func (e *Extractor) InspectBook(ctx context.Context, bookID string) (extractor.BookSourceWork, error) {
	if !numericIDRe.MatchString(bookID) {
		return extractor.BookSourceWork{}, extractor.ErrInvalidURL
	}
	referer := e.baseOrigin + "/book-detail/" + bookID
	detailRaw, err := e.get(ctx, e.baseOrigin+"/api/book/detail?bid="+bookID, referer)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	meta, err := parseDetailResponse(detailRaw, bookID)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}

	catRaw, err := e.get(ctx, e.baseOrigin+"/api/book/detail/chapters?bid="+bookID, referer)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	chapters, err := parseCatalogResponse(catRaw, bookID)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	if len(chapters) == 0 {
		return extractor.BookSourceWork{}, errors.New("QQ 阅读目录接口未返回任何章节")
	}

	canonical := "https://book.qq.com/book-detail/" + bookID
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

// Body 读取单个已确认可访问的 QQ 阅读公开免费章节正文。
func (e *Extractor) Body(ctx context.Context, chapter extractor.BookSourceChapter, _ map[string]bool) (*html.Node, error) {
	if chapter.URL != "" {
		if target, err := ParseURL(chapter.URL); err == nil && target.BookID != "" {
			return e.BodyForBook(ctx, target.BookID, chapter)
		}
	}
	return nil, extractor.ErrInvalidURL
}

// BodyForBook 读取指定作品下单个公开免费章节的完整正文，严格拒绝付费、会员、加密与截断试读内容。
func (e *Extractor) BodyForBook(ctx context.Context, expectedBookID string, chapter extractor.BookSourceChapter) (*html.Node, error) {
	if !numericIDRe.MatchString(expectedBookID) || chapter.Locked || !numericIDRe.MatchString(chapter.ID) {
		return nil, fmt.Errorf("%w：该章节为会员/付费章节或不可访问", extractor.ErrAPIDenied)
	}
	if chapter.AccessStatus != "" &&
		chapter.AccessStatus != extractor.ChapterAccessAvailable &&
		chapter.AccessStatus != extractor.ChapterAccessAuthorized {
		return nil, fmt.Errorf("%w：章节访问状态不可归档（%s）", extractor.ErrAPIDenied, chapter.AccessStatus)
	}
	readURL := e.baseOrigin + "/api/book/read?bid=" + expectedBookID + "&cid=" + chapter.ID
	referer := e.baseOrigin + "/book-read/" + expectedBookID + "/" + chapter.ID
	raw, err := e.get(ctx, readURL, referer)
	if err != nil {
		return nil, err
	}
	return parseChapterResponse(raw, chapter.Title)
}

// BookChapterAdapter 为特定作品固定 expectedBookID，满足 extractor.BookChapterSource 接口。
func (e *Extractor) BookChapterAdapter(bookID string) extractor.BookChapterSource {
	return &BookAdapter{ext: e, bookID: bookID}
}

type BookAdapter struct {
	ext    *Extractor
	bookID string
}

func (a *BookAdapter) Revision() string      { return a.ext.Revision() }
func (*BookAdapter) ArchiveConcurrency() int { return 1 }

func (a *BookAdapter) Body(ctx context.Context, chapter extractor.BookSourceChapter, _ map[string]bool) (*html.Node, error) {
	return a.ext.BodyForBook(ctx, a.bookID, chapter)
}

func (a *BookAdapter) Cover(ctx context.Context, raw string) ([]byte, string, error) {
	return a.ext.Cover(ctx, raw)
}

// Cover 读取 QQ 阅读官方 CDN 封面并依据真实图片格式校验与转换。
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
	req.Header.Set("Referer", "https://book.qq.com/")
	req.Header.Set("Accept", "image/jpeg,image/png,image/webp,*/*")
	resp, err := downloader.Do(e.coverClient, req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("QQ 阅读封面请求失败（HTTP %d）", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxCoverBytes {
		return nil, "", errors.New("QQ 阅读封面响应无效或过大")
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !ebook.ValidImageConfig(cfg) || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, "", errors.New("QQ 阅读封面图片格式或尺寸不受支持")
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

func (e *Extractor) get(ctx context.Context, rawURL, referer string) ([]byte, error) {
	select {
	case e.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-e.gate }()

	e.mu.Lock()
	delay := time.Until(e.next)
	e.mu.Unlock()
	if delay > 0 {
		if delay > e.maxCooldownWait() {
			return nil, &extractor.RateLimitError{
				StatusCode: http.StatusTooManyRequests,
				RetryAfter: delay,
				Message:    fmt.Sprintf("QQ 阅读限频冷却中（需等待约 %d 秒）", int(delay.Seconds())+1),
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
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
		return nil, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Accept-Encoding", "gzip")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := downloader.Do(e.client, req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errRedirectToRestricted) {
			return nil, fmt.Errorf("%w：QQ 阅读跳转到登录或验证页面", extractor.ErrAPIDenied)
		}
		return nil, fmt.Errorf("%w：请求 QQ 阅读失败（%v）", extractor.ErrNetworkFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		retryAfter := extractor.ParseRetryAfter(resp.Header.Get("Retry-After"), defaultRetryAfter)
		e.mu.Lock()
		if until := time.Now().Add(retryAfter); until.After(e.next) {
			e.next = until
		}
		e.mu.Unlock()
		return nil, &extractor.RateLimitError{
			StatusCode: resp.StatusCode,
			RetryAfter: retryAfter,
			Message:    fmt.Sprintf("QQ 阅读暂缓响应（HTTP %d）", resp.StatusCode),
		}
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, fmt.Errorf("%w：QQ 阅读作品或章节不存在（HTTP %d）", extractor.ErrResourceExpired, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w：QQ 阅读拒绝匿名访问（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}
	if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("%w：QQ 阅读服务端异常（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w：QQ 阅读返回异常状态（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}

	wire, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w：读取 QQ 阅读接口响应失败（%v）", extractor.ErrNetworkFailed, err)
	}
	if int64(len(wire)) > maxAPIBytes {
		return nil, errors.New("QQ 阅读接口响应超过大小上限")
	}

	isGzip := strings.Contains(strings.ToLower(resp.Header.Get("Content-Encoding")), "gzip") ||
		(len(wire) >= 2 && wire[0] == 0x1f && wire[1] == 0x8b)
	if isGzip {
		gr, gerr := gzip.NewReader(bytes.NewReader(wire))
		if gerr != nil {
			return nil, fmt.Errorf("%w：解压 QQ 阅读响应失败（%v）", extractor.ErrNetworkFailed, gerr)
		}
		defer gr.Close()
		body, rerr := io.ReadAll(io.LimitReader(gr, maxAPIBytes+1))
		if rerr != nil {
			return nil, fmt.Errorf("%w：读取解压后的 QQ 阅读响应失败（%v）", extractor.ErrNetworkFailed, rerr)
		}
		if int64(len(body)) > maxAPIBytes {
			return nil, errors.New("QQ 阅读解压后响应超过大小上限")
		}
		return body, nil
	}
	return wire, nil
}

// ---------- QQ 阅读 JSON 响应结构 ----------

type detailEnvelope struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data *struct {
		BookID        json.Number `json:"bid"`
		Title         string      `json:"title"`
		Author        string      `json:"author"`
		Intro         string      `json:"intro"`
		Finished      int         `json:"finished"`
		TotalChapters int         `json:"totalChapters"`
		Cover         string      `json:"cover"`
	} `json:"data"`
}

type catalogEnvelope struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data []struct {
		ChapterID   json.Number `json:"cid"`
		ChapterName string      `json:"chapterName"`
		Free        int         `json:"free"`
		Purchased   int         `json:"purchased"`
		VolumeName  string      `json:"volumeName"`
	} `json:"data"`
}

type readEnvelope struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data *struct {
		LoginStatus   int    `json:"loginStatus"`
		ChapterTitle  string `json:"chapterTitle"`
		TotalWords    int    `json:"totalWords"`
		AuthStatus    int    `json:"authStatus"`
		Content       string `json:"content"`
		ChapterVIP    int    `json:"chapterVipFlag"`
		ChapterPrice  int    `json:"chapterPrice"`
		ShowGotoApp   int    `json:"showGotoApp"`
		OnlyMonthRead bool   `json:"onlyMonthRead"`
		Encrypt       bool   `json:"encrypt"`
		FontEncrypt   bool   `json:"fontEncrypt"`
		FontResponse  any    `json:"fontResponse"`
		CheckRisk     any    `json:"checkRisk"`
		UserCheckRisk any    `json:"userCheckRisk"`
	} `json:"data"`
}

func parseDetailResponse(raw []byte, bookID string) (extractor.BookSourceWork, error) {
	var env detailEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil {
		return extractor.BookSourceWork{}, fmt.Errorf("解析 QQ 阅读作品响应失败: %w", err)
	}
	if env.Code != 0 {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：QQ 阅读作品接口返回异常（code=%d %s）", extractor.ErrAPIDenied, env.Code, strings.TrimSpace(env.Msg))
	}
	if env.Data == nil || strings.TrimSpace(env.Data.Title) == "" {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：QQ 阅读作品不存在或已下架", extractor.ErrResourceExpired)
	}
	gotID := strings.TrimSpace(env.Data.BookID.String())
	if gotID != "" && gotID != "0" && gotID != bookID {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：返回作品 ID 与目标不一致", extractor.ErrResourceExpired)
	}

	status := "连载中"
	if env.Data.Finished == 1 {
		status = "已完结"
	}
	cover := NormalizeCover(env.Data.Cover)
	if cover == "" {
		cover = defaultCoverURL(bookID)
	}

	return extractor.BookSourceWork{
		ID:          bookID,
		Title:       strings.TrimSpace(env.Data.Title),
		Author:      strings.TrimSpace(env.Data.Author),
		Description: cleanMultilineText(env.Data.Intro),
		Status:      status,
		Cover:       cover,
	}, nil
}

func parseCatalogResponse(raw []byte, bookID string) ([]extractor.BookSourceChapter, error) {
	var env catalogEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil {
		return nil, fmt.Errorf("解析 QQ 阅读目录响应失败: %w", err)
	}
	if env.Code != 0 {
		return nil, fmt.Errorf("%w：QQ 阅读目录接口返回异常（code=%d %s）", extractor.ErrAPIDenied, env.Code, strings.TrimSpace(env.Msg))
	}
	var chapters []extractor.BookSourceChapter
	seen := make(map[string]bool)
	order := 0
	for _, item := range env.Data {
		title := strings.TrimSpace(item.ChapterName)
		if title == "" || isCoverPlaceholderTitle(title) {
			continue
		}
		order++
		cid := strings.TrimSpace(item.ChapterID.String())
		access := extractor.ChapterAccessLocked
		locked := true
		if !numericIDRe.MatchString(cid) {
			cid = fmt.Sprintf("locked-%d", order)
		} else if item.Free == 1 || item.Purchased == 1 {
			access = extractor.ChapterAccessAvailable
			locked = false
		}
		if seen[cid] {
			continue
		}
		seen[cid] = true
		chURL := ""
		if !locked {
			chURL = "https://book.qq.com/book-read/" + bookID + "/" + cid
		}
		chapters = append(chapters, extractor.BookSourceChapter{
			ID:           cid,
			Title:        title,
			Volume:       strings.TrimSpace(item.VolumeName),
			Order:        order,
			URL:          chURL,
			Locked:       locked,
			AccessStatus: access,
		})
	}
	return chapters, nil
}

func parseChapterResponse(raw []byte, fallbackTitle string) (*html.Node, error) {
	var env readEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil {
		return nil, fmt.Errorf("解析 QQ 阅读章节响应失败: %w", err)
	}
	if env.Code != 0 {
		return nil, fmt.Errorf("%w：QQ 阅读章节接口返回异常（code=%d %s）", extractor.ErrAPIDenied, env.Code, strings.TrimSpace(env.Msg))
	}
	d := env.Data
	if d == nil {
		return nil, fmt.Errorf("%w：QQ 阅读未返回章节数据", extractor.ErrAPIDenied)
	}
	if hasMeaningfulValue(d.CheckRisk) || hasMeaningfulValue(d.UserCheckRisk) {
		return nil, fmt.Errorf("%w：QQ 阅读触发访问风控校验", extractor.ErrAPIDenied)
	}
	if d.Encrypt || d.FontEncrypt || hasMeaningfulValue(d.FontResponse) {
		return nil, fmt.Errorf("%w：该章节受内容或字体加密保护，不支持匿名归档", extractor.ErrContentProtected)
	}
	if d.AuthStatus != 1 || d.ChapterVIP != 0 || d.OnlyMonthRead || d.ShowGotoApp != 0 {
		return nil, fmt.Errorf("%w：该章节需要会员、购买或前往客户端阅读，匿名模式下不可归档", extractor.ErrAPIDenied)
	}

	title := strings.TrimSpace(d.ChapterTitle)
	if title == "" {
		title = strings.TrimSpace(fallbackTitle)
	}
	paragraphs := extractParagraphs(d.Content, title)
	if len(paragraphs) == 0 {
		return nil, fmt.Errorf("%w：QQ 阅读章节正文为空或需要订阅", extractor.ErrAPIDenied)
	}

	totalRunes := 0
	for _, p := range paragraphs {
		totalRunes += utf8.RuneCountInString(p)
	}
	// 结合声明字数校验正文完整性，防止试读截断片段被保存为完整章节。
	if d.TotalWords >= 400 && totalRunes*3 < d.TotalWords {
		return nil, fmt.Errorf("%w：返回的正文过短（%d / 声明 %d 字），疑似试读片段而非完整正文", extractor.ErrAPIDenied, totalRunes, d.TotalWords)
	}

	root := &html.Node{Type: html.DocumentNode}
	for _, para := range paragraphs {
		p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
		p.AppendChild(&html.Node{Type: html.TextNode, Data: para})
		root.AppendChild(p)
	}
	return root, nil
}

// hasMeaningfulValue 区分真实风控/字体加密载荷与空对象、false、0、空字符串等无害默认值。
func hasMeaningfulValue(v any) bool {
	switch val := v.(type) {
	case nil:
		return false
	case bool:
		return val
	case string:
		return strings.TrimSpace(val) != ""
	case json.Number:
		s := strings.TrimSpace(val.String())
		return s != "" && s != "0" && s != "0.0"
	case float64:
		return val != 0
	case map[string]any:
		return len(val) > 0
	case []any:
		return len(val) > 0
	default:
		return true
	}
}

func extractParagraphs(rawContent, chapterTitle string) []string {
	rawContent = strings.TrimSpace(rawContent)
	if rawContent == "" {
		return nil
	}
	var rawLines []string
	if htmlTagRe.MatchString(rawContent) {
		rawLines = extractHTMLParagraphs(rawContent)
	} else {
		normalized := strings.ReplaceAll(rawContent, "\r\n", "\n")
		normalized = strings.ReplaceAll(normalized, "\r", "\n")
		for _, line := range strings.Split(normalized, "\n") {
			if s := trimSpaces(line); s != "" {
				rawLines = append(rawLines, s)
			}
		}
	}
	normTitle := collapseWhitespace(chapterTitle)
	out := make([]string, 0, len(rawLines))
	for i, line := range rawLines {
		if i == 0 && normTitle != "" && collapseWhitespace(line) == normTitle {
			continue
		}
		out = append(out, line)
	}
	return out
}

func extractHTMLParagraphs(markup string) []string {
	replaced := brTagRe.ReplaceAllString(markup, "\n")
	doc, err := html.Parse(strings.NewReader("<html><body>" + replaced + "</body></html>"))
	if err != nil {
		return splitNonEmptyLines(html.UnescapeString(replaced))
	}
	var out []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n == nil {
			return
		}
		if n.Type == html.ElementNode && (n.DataAtom == atom.P || n.DataAtom == atom.Div || n.DataAtom == atom.H2 || n.DataAtom == atom.H3) {
			hasBlockChild := false
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && (c.DataAtom == atom.P || c.DataAtom == atom.Div) {
					hasBlockChild = true
					break
				}
			}
			if !hasBlockChild {
				out = append(out, splitNonEmptyLines(extractNodeText(n))...)
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if len(out) == 0 {
		return splitNonEmptyLines(extractNodeText(doc))
	}
	return out
}

func extractNodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node == nil {
			return
		}
		if node.Type == html.ElementNode && (node.DataAtom == atom.Script || node.DataAtom == atom.Style) {
			return
		}
		if node.Type == html.ElementNode && node.DataAtom == atom.Br {
			b.WriteByte('\n')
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

func cleanMultilineText(raw string) string {
	return strings.Join(splitNonEmptyLines(raw), "\n")
}

func splitNonEmptyLines(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if s := trimSpaces(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func trimSpaces(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\u3000' || r == '\u00a0'
	})
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\u3000", " ")), "")
}

func isCoverPlaceholderTitle(title string) bool {
	switch strings.ToLower(collapseWhitespace(title)) {
	case "封面", "封面页", "cover", "frontcover", "coverpage":
		return true
	default:
		return false
	}
}

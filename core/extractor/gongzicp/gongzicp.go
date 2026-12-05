// Package gongzicp 实现长佩文学公开作品链接识别、元数据与分卷目录解析（部分支持）。
// 长佩文学原站正文采用客户端内容保护及反机器人滑块校验，本适配器不破解密钥、不绕过验证，
// 仅提供公开书目、官方封面、有序目录及备选来源发现入口，并明确提示原站正文暂不可直接归档。
package gongzicp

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

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const (
	SiteID     = "gongzicp"
	SourceName = "长佩文学"

	maxAPIBytes         = 6 << 20
	maxCoverBytes       = 2 << 20
	minRequestGap       = 500 * time.Millisecond
	defaultRetryAfter   = 5 * time.Second
	defaultMaxWaitDelay = 15 * time.Second
	browserUA           = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	partialEditionNote = "仅书目与目录（原站正文受保护）"
	partialNoticeText  = "长佩文学原站正文受内容保护与访问校验限制，暂不支持直接归档；可点击「查找备选来源」查看其他可用来源。"
)

var (
	numericIDRe   = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	novelPathRe   = regexp.MustCompile(`^/novel-([1-9][0-9]{0,18})\.html/?$`)
	legacyNovelRe = regexp.MustCompile(`^/novel/index/id/([1-9][0-9]{0,18})/?$`)
	readPathRe    = regexp.MustCompile(`^/read-([1-9][0-9]{0,18})\.html/?$`)
	brTagRe       = regexp.MustCompile(`(?i)<br\s*/?>`)
)

// Target 描述解析后的长佩文学作品页或章节页目标。
type Target struct {
	BookID    string
	ChapterID string
	Canonical string
}

// ParseURL 识别长佩文学公开桌面与移动作品页及章节页链接。
func ParseURL(raw string) (Target, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Opaque != "" || u.Host != u.Hostname() {
		return Target{}, extractor.ErrInvalidURL
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "www.gongzicp.com", "gongzicp.com", "m.gongzicp.com":
		if m := novelPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return Target{
				BookID:    m[1],
				Canonical: "https://www.gongzicp.com/novel-" + m[1] + ".html",
			}, nil
		}
		if m := legacyNovelRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return Target{
				BookID:    m[1],
				Canonical: "https://www.gongzicp.com/novel-" + m[1] + ".html",
			}, nil
		}
		if m := readPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return Target{
				ChapterID: m[1],
				Canonical: "https://www.gongzicp.com/read-" + m[1] + ".html",
			}, nil
		}
	}
	return Target{}, extractor.ErrInvalidURL
}

// CleanSource 将长佩文学作品或章节链接规整为干净的规范链接。
func CleanSource(raw string) string {
	target, err := ParseURL(raw)
	if err != nil {
		return ""
	}
	return target.Canonical
}

func officialAPIHost(host string) bool {
	return strings.ToLower(host) == "www.gongzicp.com"
}

// CoverHost 限定长佩官方静态封面域名白名单。
func CoverHost(host string) bool {
	h := strings.ToLower(host)
	return h == "resourcecp-cdn.gongzicp.com" || h == "resourcecp.oss-cn-beijing.aliyuncs.com"
}

// NormalizeCover 规整长佩官方封面地址。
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
	return officialAPIHost(host) || CoverHost(host)
}

var errRedirectToRestricted = errors.New("长佩页面重定向到受限或非目标区域")

// Extractor 实现长佩文学公开作品元数据与分卷目录的部分能力解析。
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

// New 创建长佩文学部分能力解析器。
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
	sum := sha256.Sum256([]byte("gongzicp-partial-v1"))
	return &Extractor{
		client:      apiClient,
		coverClient: coverClient,
		baseOrigin:  "https://www.gongzicp.com",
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

// Extract 解析长佩作品链接或章节链接，返回作品元数据、完整有序目录及原站暂不可归档提示。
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

func (e *Extractor) resolveBookIDFromChapter(ctx context.Context, chapterID string) (string, error) {
	if !numericIDRe.MatchString(chapterID) {
		return "", extractor.ErrInvalidURL
	}
	raw, err := e.get(ctx, e.baseOrigin+"/webapi/novel/chapterGetInfo?cid="+chapterID, e.baseOrigin+"/read-"+chapterID+".html")
	if err != nil {
		return "", err
	}
	var resp chapterLookupResponse
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&resp); err != nil {
		return "", fmt.Errorf("解析长佩章节反查结果失败: %w", err)
	}
	if resp.Code == 4204 {
		return "", fmt.Errorf("%w：长佩章节不存在或已下架", extractor.ErrResourceExpired)
	}
	if resp.Code != 200 || resp.Data == nil || resp.Data.NovelInfo == nil {
		return "", fmt.Errorf("%w：长佩接口拒绝访问（code=%d）", extractor.ErrAPIDenied, resp.Code)
	}
	bookID := strings.TrimSpace(resp.Data.NovelInfo.ID.String())
	if !numericIDRe.MatchString(bookID) {
		return "", fmt.Errorf("%w：未在长佩章节响应中找到有效作品 ID", extractor.ErrResourceExpired)
	}
	return bookID, nil
}

// InspectBook 获取指定长佩作品 ID 的公开元数据与分卷目录；所有原站章节均如实标记为不可直接归档。
func (e *Extractor) InspectBook(ctx context.Context, bookID string) (extractor.BookSourceWork, error) {
	if !numericIDRe.MatchString(bookID) {
		return extractor.BookSourceWork{}, extractor.ErrInvalidURL
	}
	referer := e.baseOrigin + "/novel-" + bookID + ".html"
	infoRaw, err := e.get(ctx, e.baseOrigin+"/webapi/novel/novelInfo?id="+bookID, referer)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	meta, err := parseNovelInfo(infoRaw, bookID)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}

	listRaw, err := e.get(ctx, e.baseOrigin+"/webapi/novel/chapterGetList?nid="+bookID, referer)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	chapters, err := parseChapterList(listRaw)
	if err != nil {
		return extractor.BookSourceWork{}, err
	}
	if len(chapters) == 0 {
		return extractor.BookSourceWork{}, errors.New("长佩目录接口未返回任何章节")
	}

	canonical := "https://www.gongzicp.com/novel-" + bookID + ".html"
	meta.SourceID = SiteID
	meta.SourceName = SourceName
	meta.SourceURL = canonical
	meta.Revision = e.revision
	meta.Language = "zh-CN"
	meta.Edition = partialEditionNote
	meta.ActiveSourceKind = "original"
	meta.MatchWarning = partialNoticeText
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
		Edition:      partialEditionNote,
		Revision:     e.revision,
		Active:       true,
	}}
	return meta, nil
}

// BodyForBook 明确拒绝原站正文归档（不破解客户端内容保护，也不伪装可下载）。
func (*Extractor) BodyForBook(_ context.Context, _ string, _ extractor.BookSourceChapter) (*html.Node, error) {
	return nil, fmt.Errorf("%w：长佩文学原站正文受内容保护，暂不支持直接归档", extractor.ErrAPIDenied)
}

// BookChapterAdapter 满足 extractor.NativeBookExtractor 契约，保留官方封面读取并在正文请求时明确拒绝。
func (e *Extractor) BookChapterAdapter(bookID string) extractor.BookChapterSource {
	return &BookAdapter{ext: e, bookID: bookID}
}

type BookAdapter struct {
	ext    *Extractor
	bookID string
}

func (a *BookAdapter) Revision() string      { return a.ext.Revision() }
func (*BookAdapter) ArchiveConcurrency() int { return 1 }
func (a *BookAdapter) Cover(ctx context.Context, raw string) ([]byte, string, error) {
	return a.ext.Cover(ctx, raw)
}
func (a *BookAdapter) Body(ctx context.Context, ch extractor.BookSourceChapter, _ map[string]bool) (*html.Node, error) {
	return a.ext.BodyForBook(ctx, a.bookID, ch)
}

// Cover 读取长佩官方 CDN 封面并按实际图片格式校验转换。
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
	req.Header.Set("Referer", "https://www.gongzicp.com/")
	req.Header.Set("Accept", "image/jpeg,image/png,image/webp,*/*")
	resp, err := downloader.Do(e.coverClient, req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("长佩封面请求失败（HTTP %d）", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxCoverBytes {
		return nil, "", errors.New("长佩封面响应无效或过大")
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !ebook.ValidImageConfig(cfg) || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, "", errors.New("长佩封面图片格式或尺寸不受支持")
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
				Message:    fmt.Sprintf("长佩文学限频冷却中（需等待约 %d 秒）", int(delay.Seconds())+1),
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
	req.Header.Set("Accept", "application/json,text/plain,*/*")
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
			return nil, fmt.Errorf("%w：长佩页面跳转到验证或受限区域", extractor.ErrAPIDenied)
		}
		return nil, fmt.Errorf("%w：请求长佩文学失败（%v）", extractor.ErrNetworkFailed, err)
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
			Message:    fmt.Sprintf("长佩文学暂缓响应（HTTP %d）", resp.StatusCode),
		}
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, fmt.Errorf("%w：长佩作品或章节不存在（HTTP %d）", extractor.ErrResourceExpired, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w：长佩拒绝匿名访问（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}
	if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("%w：长佩服务端异常（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w：长佩返回异常状态（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}

	wire, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w：读取长佩接口响应失败（%v）", extractor.ErrNetworkFailed, err)
	}
	if int64(len(wire)) > maxAPIBytes {
		return nil, errors.New("长佩接口响应超过大小上限")
	}

	isGzip := strings.Contains(strings.ToLower(resp.Header.Get("Content-Encoding")), "gzip") ||
		(len(wire) >= 2 && wire[0] == 0x1f && wire[1] == 0x8b)
	if isGzip {
		gr, gerr := gzip.NewReader(bytes.NewReader(wire))
		if gerr != nil {
			return nil, fmt.Errorf("%w：解压长佩响应失败（%v）", extractor.ErrNetworkFailed, gerr)
		}
		defer gr.Close()
		body, rerr := io.ReadAll(io.LimitReader(gr, maxAPIBytes+1))
		if rerr != nil {
			return nil, fmt.Errorf("%w：读取解压后的长佩响应失败（%v）", extractor.ErrNetworkFailed, rerr)
		}
		if int64(len(body)) > maxAPIBytes {
			return nil, errors.New("长佩解压后响应超过大小上限")
		}
		return body, nil
	}
	return wire, nil
}

// ---------- WebAPI JSON 结构 ----------

type novelInfoEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type novelInfoData struct {
	NovelID        json.Number `json:"novel_id"`
	NovelName      string      `json:"novel_name"`
	NovelProcess   string      `json:"novel_process"`
	NovelCover     string      `json:"novel_cover"`
	NovelInfo      string      `json:"novel_info"`
	AuthorNickname string      `json:"author_nickname"`
}

type chapterListEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type chapterListData struct {
	List []struct {
		Type          string      `json:"type"`
		ID            json.Number `json:"id"`
		Name          string      `json:"name"`
		Lock          bool        `json:"lock"`
		Pay           bool        `json:"pay"`
		Price         json.Number `json:"price"`
		ChapterStatus int         `json:"chapter_status"`
	} `json:"list"`
}

type chapterLookupResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data *struct {
		NovelInfo *struct {
			ID json.Number `json:"id"`
		} `json:"novelInfo"`
	} `json:"data"`
}

func parseNovelInfo(raw []byte, bookID string) (extractor.BookSourceWork, error) {
	var env novelInfoEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return extractor.BookSourceWork{}, fmt.Errorf("解析长佩作品响应失败: %w", err)
	}
	if env.Code == 4204 {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：长佩作品不存在或已下架", extractor.ErrResourceExpired)
	}
	if env.Code != 200 {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：长佩作品接口返回异常（code=%d）", extractor.ErrAPIDenied, env.Code)
	}
	trimmed := bytes.TrimSpace(env.Data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：长佩作品不存在或未公开", extractor.ErrResourceExpired)
	}
	var data novelInfoData
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return extractor.BookSourceWork{}, fmt.Errorf("解析长佩作品元数据失败: %w", err)
	}
	title := strings.TrimSpace(data.NovelName)
	if title == "" {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：长佩作品不存在或标题为空", extractor.ErrResourceExpired)
	}
	gotID := strings.TrimSpace(data.NovelID.String())
	if gotID != "" && gotID != "0" && gotID != bookID {
		return extractor.BookSourceWork{}, fmt.Errorf("%w：返回作品 ID 与目标不一致", extractor.ErrResourceExpired)
	}

	return extractor.BookSourceWork{
		ID:          bookID,
		Title:       title,
		Author:      strings.TrimSpace(data.AuthorNickname),
		Description: cleanHTMLDescription(data.NovelInfo),
		Status:      normalizeStatus(data.NovelProcess),
		Cover:       NormalizeCover(data.NovelCover),
	}, nil
}

func parseChapterList(raw []byte) ([]extractor.BookSourceChapter, error) {
	var env chapterListEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("解析长佩目录响应失败: %w", err)
	}
	if env.Code == 4204 {
		return nil, fmt.Errorf("%w：长佩作品目录不存在", extractor.ErrResourceExpired)
	}
	if env.Code != 200 {
		return nil, fmt.Errorf("%w：长佩目录接口返回异常（code=%d）", extractor.ErrAPIDenied, env.Code)
	}
	trimmed := bytes.TrimSpace(env.Data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%w：长佩目录数据为空", extractor.ErrResourceExpired)
	}
	var data chapterListData
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return nil, fmt.Errorf("解析长佩章节目录失败: %w", err)
	}

	var chapters []extractor.BookSourceChapter
	seen := make(map[string]bool)
	currentVolume := ""
	order := 0
	for _, item := range data.List {
		switch item.Type {
		case "volume":
			currentVolume = strings.TrimSpace(item.Name)
		case "item":
			title := strings.TrimSpace(item.Name)
			if title == "" {
				continue
			}
			order++
			cid := strings.TrimSpace(item.ID.String())
			if !numericIDRe.MatchString(cid) {
				cid = fmt.Sprintf("locked-%d", order)
			}
			if seen[cid] {
				continue
			}
			seen[cid] = true

			price, _ := item.Price.Int64()
			// 付费/锁定章节标为 locked；免费公开章节因原站正文受客户端内容保护，诚实标为 unavailable（暂不可归档）。
			access := extractor.ChapterAccessUnavailable
			if item.Pay || price > 0 || item.Lock || item.ChapterStatus != 1 || !numericIDRe.MatchString(cid) {
				access = extractor.ChapterAccessLocked
			}
			chapters = append(chapters, extractor.BookSourceChapter{
				ID:           cid,
				Title:        title,
				Volume:       currentVolume,
				Order:        order,
				Locked:       true,
				AccessStatus: access,
			})
		}
	}
	return chapters, nil
}

func cleanHTMLDescription(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	replaced := brTagRe.ReplaceAllString(raw, "\n")
	doc, err := html.Parse(strings.NewReader("<html><body>" + replaced + "</body></html>"))
	if err != nil {
		return strings.TrimSpace(html.UnescapeString(replaced))
	}
	var lines []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n == nil {
			return
		}
		if n.Type == html.ElementNode && (n.DataAtom == atom.P || n.DataAtom == atom.Div) {
			txt := extractNodeText(n)
			for _, part := range strings.Split(txt, "\n") {
				if s := trimSpaces(part); s != "" {
					lines = append(lines, s)
				}
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if len(lines) == 0 {
		for _, part := range strings.Split(extractNodeText(doc), "\n") {
			if s := trimSpaces(part); s != "" {
				lines = append(lines, s)
			}
		}
	}
	return strings.Join(lines, "\n")
}

func extractNodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node == nil {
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

func trimSpaces(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\u3000' || r == '\u00a0'
	})
}

func normalizeStatus(raw string) string {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.Contains(raw, "完结") || strings.Contains(raw, "完本"):
		return "已完结"
	case strings.Contains(raw, "连载"):
		return "连载中"
	default:
		return raw
	}
}

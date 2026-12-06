package threads

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const (
	SiteID        = "threads"
	maxPageBytes  = 8 << 20
	maxMediaItems = 32
)

var (
	linkPattern  = regexp.MustCompile(`https?://[^\s<>"'，。！？；【】（）]+`)
	postPathRe   = regexp.MustCompile(`^/@([A-Za-z0-9._]{1,64})/post/([A-Za-z0-9_-]{4,32})/?$`)
	shortPostRe  = regexp.MustCompile(`^/t/([A-Za-z0-9_-]{4,32})/?$`)
	sharePostRe  = regexp.MustCompile(`^/share/([A-Za-z0-9_-]{4,32})/?$`)
	shortcodeRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{4,32}$`)
	mediaPKRe    = regexp.MustCompile(`^[1-9][0-9]{0,23}$`)
	selectionKey = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,200}$`)

	errLogin = fmt.Errorf("%w：Threads 要求登录或此内容受隐私限制", extractor.ErrAPIDenied)
	errRate  = fmt.Errorf("%w：Threads 请求过于频繁，请稍后再试", extractor.ErrAPIDenied)
)

type target struct {
	user      string
	code      string
	shareCode string
	source    string
}

func isThreadsHost(host string) bool {
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), ".")) {
	case "threads.com", "www.threads.com", "threads.net", "www.threads.net":
		return true
	default:
		return false
	}
}

func httpsHost(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && u.User == nil && u.Opaque == "" &&
		u.Hostname() != "" && strings.EqualFold(u.Host, u.Hostname())
}

func parseURL(raw string) (target, error) {
	if link := linkPattern.FindString(raw); link != "" {
		raw = strings.TrimRight(link, `,.)]）》】`)
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Opaque != "" || u.Port() != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return target{}, extractor.ErrInvalidURL
	}
	if !isThreadsHost(u.Hostname()) {
		return target{}, extractor.ErrInvalidURL
	}
	p := u.EscapedPath()
	if m := postPathRe.FindStringSubmatch(p); m != nil {
		return target{
			user:   m[1],
			code:   m[2],
			source: "https://www.threads.com/@" + m[1] + "/post/" + m[2],
		}, nil
	}
	if m := shortPostRe.FindStringSubmatch(p); m != nil {
		return target{
			code:   m[1],
			source: "https://www.threads.com/t/" + m[1],
		}, nil
	}
	if m := sharePostRe.FindStringSubmatch(p); m != nil {
		return target{
			shareCode: m[1],
			source:    "https://www.threads.com/share/" + m[1],
		}, nil
	}
	return target{}, extractor.ErrInvalidURL
}

// CleanSource 清理 Threads 分享追踪参数并统一至 threads.com 规范入口。
func CleanSource(raw string) string {
	t, err := parseURL(raw)
	if err != nil {
		return ""
	}
	return t.source
}

// ValidSelection 校验 Threads 媒体选择的帖子身份、资源身份与规格键。
func ValidSelection(postID, mediaID, streamKey string) bool {
	if !shortcodeRe.MatchString(postID) || !selectionKey.MatchString(streamKey) {
		return false
	}
	if fullPK, ok := strings.CutPrefix(mediaID, "pk:"); ok {
		return mediaPKRe.MatchString(fullPK)
	}
	if gifID, ok := strings.CutPrefix(mediaID, "gif:"); ok {
		return shortcodeRe.MatchString(gifID)
	}
	return shortcodeRe.MatchString(mediaID)
}

func cdnHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return strings.HasSuffix(h, ".cdninstagram.com") || strings.HasSuffix(h, ".fbcdn.net")
}

// IsMediaURL 校验 Threads 允许的受信任 HTTPS 媒体 CDN 地址。
func IsMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && httpsHost(u) && cdnHost(u.Hostname()) && u.Path != "" && u.Fragment == ""
}

// IsCoverURL 限制 Threads 封面与图片预览来源。
func IsCoverURL(raw string) bool { return IsMediaURL(raw) }

func defaultBaseTransport(base *http.Client) *http.Transport {
	if base != nil {
		if t, ok := base.Transport.(*http.Transport); ok && t != nil {
			return t
		}
	}
	if t, ok := http.DefaultTransport.(*http.Transport); ok && t != nil {
		return t
	}
	return &http.Transport{}
}

func newMediaTransport(base *http.Client) http.RoundTripper {
	direct := httpguard.NewTransport(func(host string) bool { return cdnHost(host) })
	return httpguard.WithProxy(direct, defaultBaseTransport(base))
}

func newPageTransport(base *http.Client) http.RoundTripper {
	direct := httpguard.NewTransport(isThreadsHost)
	direct.DisableCompression = false
	return httpguard.WithProxy(direct, defaultBaseTransport(base))
}

// MediaClient 返回严格限定在 Threads 媒体 CDN 的匿名客户端（支持系统代理、无 CookieJar）。
func MediaClient(timeout time.Duration) *http.Client {
	return mediaClientWithBase(nil, timeout)
}

func mediaClientWithBase(base *http.Client, timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: newMediaTransport(base),
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 || !IsMediaURL(req.URL.String()) {
				return fmt.Errorf("%w：Threads 媒体跳转超出 CDN 边界", extractor.ErrAPIDenied)
			}
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
			return nil
		},
	}
}

// PreviewClient 返回用于前端预览缩略图的匿名 Threads CDN 客户端。
func PreviewClient() *http.Client { return MediaClient(10 * time.Second) }

// ImageClient 返回用于文章插图归档的无超时匿名 Threads CDN 客户端。
func ImageClient(base *http.Client) *http.Client { return mediaClientWithBase(base, 0) }

type pageResponse struct {
	body     []byte
	finalURL string
}

func fetchPage(ctx context.Context, client *http.Client, t target) (pageResponse, error) {
	res, err := readPage(ctx, client, t)
	if errors.Is(err, extractor.ErrNetworkFailed) && ctx.Err() == nil {
		return readPage(ctx, client, t)
	}
	return res, err
}

func readPage(ctx context.Context, baseClient *http.Client, t target) (pageResponse, error) {
	c := baseClient
	if c == nil {
		c = &http.Client{
			Transport: newPageTransport(nil),
			Timeout:   18 * time.Second,
		}
	}
	// 拷贝客户端以确保逐次请求具备有界且同域的重定向校验。
	client := *c
	client.Jar = nil
	if client.Timeout == 0 {
		client.Timeout = 18 * time.Second
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !httpsHost(req.URL) || !isThreadsHost(req.URL.Hostname()) {
			return http.ErrUseLastResponse
		}
		if strings.HasPrefix(req.URL.Path, "/login") || strings.HasPrefix(req.URL.Path, "/accounts/login") {
			return http.ErrUseLastResponse
		}
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.source, nil)
	if err != nil {
		return pageResponse{}, extractor.ErrInvalidURL
	}
	req.Header.Set("Accept", "text/html")

	resp, err := client.Do(req)
	if err != nil {
		return pageResponse{}, networkError(ctx, err, "读取 Threads 帖子页面")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if loc := resp.Header.Get("Location"); loc != "" {
			if next, parseErr := url.Parse(loc); parseErr == nil {
				if strings.HasPrefix(next.Path, "/login") || strings.HasPrefix(next.Path, "/accounts/login") {
					return pageResponse{}, errLogin
				}
			}
		}
		return pageResponse{}, statusError(resp.StatusCode)
	}
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if typ != "text/html" {
		return pageResponse{}, fmt.Errorf("%w：Threads 帖子响应不是 HTML 页面", extractor.ErrAPIDenied)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil {
		return pageResponse{}, networkError(ctx, err, "读取 Threads 页面内容")
	}
	if len(data) > maxPageBytes {
		return pageResponse{}, fmt.Errorf("%w：Threads 页面超出大小限制", extractor.ErrAPIDenied)
	}
	finalURL := t.source
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return pageResponse{body: data, finalURL: finalURL}, nil
}

func statusError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return errLogin
	case http.StatusTooManyRequests:
		return errRate
	case http.StatusNotFound, http.StatusGone:
		return fmt.Errorf("%w：Threads 帖子不存在或已删除（HTTP %d）", extractor.ErrResourceExpired, status)
	}
	if status >= 500 {
		return fmt.Errorf("%w：Threads 服务暂不可用（HTTP %d）", extractor.ErrNetworkFailed, status)
	}
	return fmt.Errorf("%w：Threads 限制访问或拒绝请求（HTTP %d）", extractor.ErrAPIDenied, status)
}

func networkError(ctx context.Context, err error, action string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, extractor.ErrAPIDenied) || errors.Is(err, httpguard.ErrNonPublicHost) {
		return fmt.Errorf("%w：Threads 媒体地址不受信任", extractor.ErrAPIDenied)
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return fmt.Errorf("%w：%s超时", extractor.ErrNetworkFailed, action)
	}
	return fmt.Errorf("%w：%s失败", extractor.ErrNetworkFailed, action)
}

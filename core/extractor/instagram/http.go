package instagram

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

const SiteID = "instagram"
const maxPage = 8 << 20

var postPath = regexp.MustCompile(`^/(p|reel|tv)/([A-Za-z0-9_-]{1,32})/?$`)
var sharePath = regexp.MustCompile(`^/share/(?:p/|reel/)?[A-Za-z0-9_-]{1,32}/?$`)
var shortcode = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
var mediaPK = regexp.MustCompile(`^[1-9][0-9]{0,23}$`)
var selectionKey = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,200}$`)
var errLogin = fmt.Errorf("%w：Instagram 要求登录", extractor.ErrAPIDenied)
var errRate = fmt.Errorf("%w：Instagram 请求过于频繁", extractor.ErrAPIDenied)

type target struct {
	code, source string
	short        bool
}

func parseURL(raw string) (target, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !httpsHost(u) || !postHost(strings.ToLower(u.Hostname())) {
		return target{}, extractor.ErrInvalidURL
	}
	if sharePath.MatchString(u.EscapedPath()) {
		return target{source: "https://www.instagram.com" + strings.TrimSuffix(u.EscapedPath(), "/"), short: true}, nil
	}
	m := postPath.FindStringSubmatch(u.EscapedPath())
	if m == nil {
		return target{}, extractor.ErrInvalidURL
	}
	return target{code: m[2], source: "https://www.instagram.com/" + m[1] + "/" + m[2] + "/"}, nil
}

func CleanSource(raw string) string {
	t, _ := parseURL(raw)
	return t.source
}

func ValidSelection(postID, mediaID, streamKey string) bool {
	fullPK, pk := strings.CutPrefix(mediaID, "pk:")
	return shortcode.MatchString(postID) && (shortcode.MatchString(mediaID) || pk && mediaPK.MatchString(fullPK)) &&
		selectionKey.MatchString(streamKey)
}

func httpsHost(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && u.User == nil && u.Opaque == "" &&
		u.Hostname() != "" && strings.EqualFold(u.Host, u.Hostname())
}

func postHost(host string) bool { return host == "instagram.com" || host == "www.instagram.com" }

func cdnHost(host string) bool {
	return strings.HasSuffix(host, ".cdninstagram.com") || strings.HasSuffix(host, ".fbcdn.net")
}

func IsMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && httpsHost(u) && cdnHost(strings.ToLower(u.Hostname())) && u.Path != "" && u.Fragment == ""
}

var transport = httpguard.NewTransport(func(host string) bool { return postHost(host) || cdnHost(host) })
var pageTransport = func() *http.Transport {
	t := httpguard.NewTransport(postHost)
	t.DisableCompression = false
	return t
}()

// resolveSharedPost 仅跟随官方分享跳转，得到帖子路径后由正常的匿名访问流程处理。
func resolveSharedPost(ctx context.Context, base *http.Client, t target) (target, error) {
	client := *base
	client.Jar = nil
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		next, err := parseURL(req.URL.String())
		if err != nil || !next.short || len(via) >= 4 {
			return http.ErrUseLastResponse
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.source, nil)
	if err != nil {
		return target{}, extractor.ErrInvalidURL
	}
	resp, err := client.Do(req)
	if err != nil {
		return target{}, networkError(ctx, err, "打开 Instagram 分享链接")
	}
	resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return target{}, statusError(resp.StatusCode)
	}
	next, err := resp.Location()
	if err == nil && httpsHost(next) && postHost(strings.ToLower(next.Hostname())) {
		if strings.HasPrefix(next.Path, "/accounts/login") {
			return target{}, errLogin
		}
		if post, err := parseURL(next.String()); err == nil && !post.short {
			return post, nil
		}
	}
	return target{}, fmt.Errorf("%w：Instagram 分享链接未跳转至受支持的公开帖子", extractor.ErrAPIDenied)
}

func MediaClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 4 || !IsMediaURL(req.URL.String()) {
			return fmt.Errorf("%w：Instagram 媒体跳转超出 CDN 边界", extractor.ErrAPIDenied)
		}
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		return nil
	}}
}

func fetchPage(ctx context.Context, t target) ([]byte, error) {
	data, err := readPage(ctx, t)
	if errors.Is(err, extractor.ErrNetworkFailed) && ctx.Err() == nil {
		return readPage(ctx, t)
	}
	return data, err
}

func readPage(ctx context.Context, t target) ([]byte, error) {
	client := &http.Client{Transport: pageTransport, Timeout: 14 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		next, err := parseURL(req.URL.String())
		if err != nil || next.code != t.code || len(via) >= 4 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.source, nil)
	if err != nil {
		return nil, extractor.ErrInvalidURL
	}
	req.Header.Set("Accept", "text/html")
	body, err := client.Do(req)
	if err != nil {
		return nil, networkError(ctx, err, "读取 Instagram 帖子")
	}
	defer body.Body.Close()
	if body.StatusCode != http.StatusOK {
		next, _ := url.Parse(body.Header.Get("Location"))
		if next != nil && strings.HasPrefix(next.Path, "/accounts/login") {
			return nil, errLogin
		}
		return nil, statusError(body.StatusCode)
	}
	typ, _, _ := mime.ParseMediaType(body.Header.Get("Content-Type"))
	if typ != "text/html" {
		return nil, fmt.Errorf("%w：Instagram 帖子响应不是 HTML", extractor.ErrAPIDenied)
	}
	data, err := io.ReadAll(io.LimitReader(body.Body, maxPage+1))
	if err != nil {
		return nil, networkError(ctx, err, "读取 Instagram 页面")
	}
	if len(data) > maxPage {
		return nil, fmt.Errorf("%w：Instagram 页面超过大小限制", extractor.ErrAPIDenied)
	}
	return data, nil
}

func statusError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return errLogin
	case http.StatusTooManyRequests:
		return errRate
	case http.StatusNotFound, http.StatusGone:
		return fmt.Errorf("%w：Instagram 资源不存在或已过期（HTTP %d）", extractor.ErrResourceExpired, status)
	}
	if status >= 500 {
		return fmt.Errorf("%w：Instagram 服务暂不可用（HTTP %d）", extractor.ErrNetworkFailed, status)
	}
	return fmt.Errorf("%w：Instagram 限制访问或拒绝请求（HTTP %d）", extractor.ErrAPIDenied, status)
}

func networkError(ctx context.Context, err error, action string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, extractor.ErrAPIDenied) || errors.Is(err, httpguard.ErrNonPublicHost) {
		return fmt.Errorf("%w：Instagram 媒体地址不受信任", extractor.ErrAPIDenied)
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return fmt.Errorf("%w：%s超时", extractor.ErrNetworkFailed, action)
	}
	return fmt.Errorf("%w：%s失败", extractor.ErrNetworkFailed, action)
}

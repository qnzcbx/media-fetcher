package bilibili

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

var shortPathRE = regexp.MustCompile(`^/[A-Za-z0-9]{1,32}/?$`)

func parseShareURL(raw string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Opaque != "" || !strings.EqualFold(u.Host, u.Hostname()) ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return nil
	}
	return u
}

func isBilibiliPage(u *url.URL) bool {
	if u == nil {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "bilibili.com", "www.bilibili.com", "m.bilibili.com":
		return true
	default:
		return false
	}
}

func isBilibiliShort(u *url.URL) bool {
	return u != nil && strings.EqualFold(u.Hostname(), "b23.tv") && shortPathRE.MatchString(u.EscapedPath())
}

func isBilibiliTarget(u *url.URL) bool {
	return isBilibiliShort(u) || isBilibiliPage(u) &&
		(videoPathRE.MatchString(u.EscapedPath()) || pgcRE.MatchString(u.EscapedPath()))
}

func (e *BilibiliExtractor) resolveShareURL(ctx context.Context, raw string) (*url.URL, error) {
	for _, candidate := range extractor.ShareURLs(raw) {
		u := parseShareURL(candidate)
		if !isBilibiliTarget(u) {
			continue
		}
		if isBilibiliShort(u) {
			return e.expandShortURL(ctx, u)
		}
		return u, nil
	}
	return nil, extractor.ErrInvalidURL
}

// expandShortURL 只向官方短链服务发匿名请求。取得站内视频或番剧地址后交回原有流程。
func (e *BilibiliExtractor) expandShortURL(ctx context.Context, u *url.URL) (*url.URL, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := e.shortClient
	if client == nil {
		client = &http.Client{Transport: httpguard.WithProxy(
			httpguard.NewTransport(func(host string) bool { return host == "b23.tv" }),
			httpguard.NewProxyBaseTransport(),
		)}
	}
	anonymous := *client
	anonymous.Jar = nil
	anonymous.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer anonymous.CloseIdleConnections()
	page, _ := strconv.Atoi(u.Query().Get("p"))
	u.Scheme, u.Host, u.RawQuery, u.Fragment = "https", "b23.tv", "", ""
	for range 5 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, extractor.ErrInvalidURL
		}
		resp, err := anonymous.Do(req)
		if err != nil {
			if ctx.Err() == context.Canceled {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("%w：无法连接哔哩哔哩短链服务", extractor.ErrNetworkFailed)
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			next, err := resp.Location()
			if err != nil {
				return nil, fmt.Errorf("%w：哔哩哔哩短链缺少有效跳转地址", extractor.ErrAPIDenied)
			}
			next = parseShareURL(next.String())
			if next == nil || next.Scheme != "https" || !isBilibiliTarget(next) {
				return nil, fmt.Errorf("%w：哔哩哔哩短链未跳转到受支持的视频或番剧", extractor.ErrAPIDenied)
			}
			next.Fragment = ""
			if isBilibiliShort(next) {
				u = next
				continue
			}
			if page > 0 && videoPathRE.MatchString(next.EscapedPath()) {
				query := next.Query()
				query.Set("p", strconv.Itoa(page))
				next.RawQuery = query.Encode()
			}
			return next, nil
		case http.StatusOK, http.StatusNotFound, http.StatusGone:
			return nil, fmt.Errorf("%w：请从哔哩哔哩重新复制分享链接", extractor.ErrResourceExpired)
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			return nil, &extractor.RateLimitError{StatusCode: resp.StatusCode, RetryAfter: extractor.ParseRetryAfter(resp.Header.Get("Retry-After"), 0)}
		default:
			if resp.StatusCode >= 500 {
				return nil, fmt.Errorf("%w：哔哩哔哩短链服务返回 HTTP %d", extractor.ErrNetworkFailed, resp.StatusCode)
			}
			return nil, fmt.Errorf("%w：哔哩哔哩短链服务返回 HTTP %d", extractor.ErrAPIDenied, resp.StatusCode)
		}
	}
	return nil, fmt.Errorf("%w：哔哩哔哩短链跳转次数过多", extractor.ErrAPIDenied)
}

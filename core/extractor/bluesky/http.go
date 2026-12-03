package bluesky

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"media-fetcher/pkg/httpguard"
)

// 仅对平台控制的域名兼容 TUN fake-IP。用户 DID/PDS 域名仍必须解析到公网。
func trustedPlatformRoute(host string) bool {
	switch host {
	case "public.api.bsky.app", "plc.directory", "cdn.bsky.app", "video.bsky.app", "video.cdn.bsky.app", "bsky.social", "media.tenor.com", "media.giphy.com":
		return true
	}
	prefix, ok := strings.CutSuffix(host, ".host.bsky.network")
	return ok && strings.Count(prefix, ".") == 1 && validDomain(prefix)
}

func publicHTTPS(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && u.User == nil && u.Opaque == "" && u.Port() == "" &&
		strings.EqualFold(u.Host, host) && validDomain(host) &&
		!strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".local") &&
		!strings.HasSuffix(host, ".internal")
}

func IsCoverURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || !publicHTTPS(u) {
		return false
	}
	if u.Host == "cdn.bsky.app" {
		return strings.HasPrefix(u.Path, "/img/")
	}
	parts := strings.Split(u.Path, "/")
	if len(parts) != 5 || parts[4] != "thumbnail.jpg" || !validDID(parts[2]) || !blobPattern.MatchString(parts[3]) {
		return false
	}
	return u.Host == "video.bsky.app" && parts[1] == "watch" ||
		u.Host == "video.cdn.bsky.app" && parts[1] == "hls"
}

var transport = httpguard.NewTransport(trustedPlatformRoute)
var errNonPublicHost = httpguard.ErrNonPublicHost

func clientFor(allowed func(*url.URL) bool, timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: transport, Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !publicHTTPS(req.URL) || !allowed(req.URL) {
				return errors.New("Bluesky 请求跳转超出允许范围")
			}
			req.Header.Del("Referer")
			return nil
		},
	}
}

// MediaClient 仅供从公开帖子解析出的资源使用。
func MediaClient() *http.Client {
	return clientFor(publicHTTPS, 20*time.Minute)
}

func PreviewClient() *http.Client {
	return clientFor(func(u *url.URL) bool { return IsCoverURL(u.String()) }, 10*time.Second)
}

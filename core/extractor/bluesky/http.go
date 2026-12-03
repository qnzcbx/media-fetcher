package bluesky

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var blockedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	fakeIPNetwork,
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

var fakeIPNetwork = netip.MustParsePrefix("198.18.0.0/15")
var globalIPv6 = netip.MustParsePrefix("2000::/3")

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !globalIPv6.Contains(ip) {
		return false
	}
	for _, prefix := range blockedNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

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

var transport = newTransport()
var errNonPublicHost = errors.New("Bluesky 主机未解析到允许的公网地址")

func newTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	// 不让代理代为解析用户控制的 PDS 主机。DNS 检查后直接连接同一个 IP，
	// TLS 仍然使用原始主机名校验证书。
	t.Proxy = nil
	t.DisableCompression = true
	t.ResponseHeaderTimeout = 15 * time.Second
	// Windows TUN 实测中 HTTP/2 请求会等待响应头超时，采用 HTTP/1.1。
	t.Protocols = new(http.Protocols)
	t.Protocols.SetHTTP1(true)
	t.ForceAttemptHTTP2 = false
	t.TLSNextProto = nil
	t.TLSClientConfig = &tls.Config{NextProtos: []string{"http/1.1"}}
	t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		host, port, err := net.SplitHostPort(address)
		if err != nil || strings.Contains(host, "%") {
			return nil, errors.New("Bluesky 媒体主机不受支持")
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		hasPublicAddress := false
		for _, ip := range addresses {
			if !publicIP(ip) && !(fakeIPNetwork.Contains(ip.Unmap()) && trustedPlatformRoute(host)) {
				continue
			}
			hasPublicAddress = true
			conn, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
		}
		if !hasPublicAddress {
			return nil, errNonPublicHost
		}
		return nil, errors.New("Bluesky 媒体主机不可访问或地址不受支持")
	}
	return t
}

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

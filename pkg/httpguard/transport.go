package httpguard

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

var ErrNonPublicHost = errors.New("主机未解析到允许的公网地址")
var ErrTunFakeIP = fmt.Errorf("%w（DNS 返回 TUN Fake IP）", ErrNonPublicHost)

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

func IsPublicIP(ip netip.Addr) bool {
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

// IsLocalHostname 判断主机名是否属于本地、内网专用后缀或 IP 字面量。
func IsLocalHostname(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	if h == "" || !strings.Contains(h, ".") || net.ParseIP(h) != nil {
		return true
	}
	if h == "localhost" {
		return true
	}
	for _, suffix := range []string{".localhost", ".local", ".internal", ".lan", ".home", ".arpa", ".localdomain"} {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	return false
}

func NewTransport(trustedFakeIPHost func(string) bool) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	// 不让代理代为解析目标主机。DNS 检查后直接连接同一个 IP，
	// TLS 仍然使用原始主机名校验证书。
	t.Proxy = nil
	t.DisableCompression = true
	t.MaxIdleConnsPerHost = 8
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
			return nil, errors.New("媒体主机不受支持")
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		hasPublicAddress := false
		hasFakeIP := false
		for _, ip := range addresses {
			unmapped := ip.Unmap()
			if !IsPublicIP(ip) {
				if fakeIPNetwork.Contains(unmapped) {
					hasFakeIP = true
					if trustedFakeIPHost != nil && trustedFakeIPHost(host) {
						hasPublicAddress = true
						conn, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(unmapped.String(), port))
						if err == nil {
							return conn, nil
						}
					}
				}
				continue
			}
			hasPublicAddress = true
			conn, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(unmapped.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		if !hasPublicAddress {
			if hasFakeIP {
				return nil, ErrTunFakeIP
			}
			return nil, ErrNonPublicHost
		}
		return nil, errors.New("媒体主机不可访问或地址不受支持")
	}
	return t
}

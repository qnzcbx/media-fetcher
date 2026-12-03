package httpguard

import (
	"context"
	"net/http"
	"net/url"
)

type proxyKey struct{}

type proxyTransport struct {
	direct, proxied *http.Transport
	proxy           func(*http.Request) (*url.URL, error)
}

// WithProxy 保持调用方现有代理选路。直连仍使用受控拨号，代理只应接收由调用方验证过的可信域名。
func WithProxy(direct, base *http.Transport) http.RoundTripper {
	if base.Proxy == nil {
		return direct
	}
	proxied := base.Clone()
	proxied.Proxy = func(req *http.Request) (*url.URL, error) {
		proxy, _ := req.Context().Value(proxyKey{}).(*url.URL)
		return proxy, nil
	}
	return &proxyTransport{direct: direct, proxied: proxied, proxy: base.Proxy}
}

func (t *proxyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, err := t.proxy(req)
	if err != nil {
		return nil, err
	}
	if proxy == nil {
		return t.direct.RoundTrip(req)
	}
	return t.proxied.RoundTrip(req.WithContext(context.WithValue(req.Context(), proxyKey{}, proxy)))
}

func (t *proxyTransport) CloseIdleConnections() {
	t.direct.CloseIdleConnections()
	t.proxied.CloseIdleConnections()
}

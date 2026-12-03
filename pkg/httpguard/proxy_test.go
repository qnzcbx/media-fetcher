package httpguard

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestWithProxyKeepsDirectAndProxyRoutesSeparate(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "cover.fixture.invalid" {
			t.Errorf("代理未收到原目标：%s", r.URL.Host)
		}
		_, _ = io.WriteString(w, "proxy fixture")
	}))
	defer upstream.Close()
	proxy, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	expectedDirect := errors.New("受控直连已选择")
	direct := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, expectedDirect
	}}
	base := &http.Transport{Proxy: func(req *http.Request) (*url.URL, error) {
		if req.URL.Path == "/proxy" {
			return proxy, nil
		}
		return nil, nil
	}}
	client := &http.Client{Transport: WithProxy(direct, base)}
	defer client.CloseIdleConnections()
	for _, path := range []string{"/proxy", "/direct"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://cover.fixture.invalid"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if path == "/direct" {
			if !errors.Is(err, expectedDirect) {
				t.Fatalf("直连错误 = %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		data, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil || string(data) != "proxy fixture" {
			t.Fatalf("代理结果 = %q, %v", data, readErr)
		}
	}
}

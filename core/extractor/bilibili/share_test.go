package bilibili

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"media-fetcher/core/extractor"
)

type shortTransport func(*http.Request) (*http.Response, error)

func (f shortTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestResolveOfficialShareURL(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		status   int
		location string
		want     string
		wantErr  error
	}{
		{"分P来自跳转", "https://b23.tv/1hlGyY3", 302, "https://www.bilibili.com/video/BV1HWCtzkEzD?p=4", "https://www.bilibili.com/video/BV1HWCtzkEzD?p=4", nil},
		{"显式分P覆盖默认页", "标题\nhttps://b23.tv/1hlGyY3?p=2、打开App", 302, "https://www.bilibili.com/video/BV1HWCtzkEzD?p=1", "https://www.bilibili.com/video/BV1HWCtzkEzD?p=2", nil},
		{"番剧", "https://b23.tv/Episode", 307, "https://m.bilibili.com/bangumi/play/ep123/", "https://m.bilibili.com/bangumi/play/ep123/", nil},
		{"外站", "https://b23.tv/Abc", 302, "https://www.bilibili.com.example/video/BV1HWCtzkEzD", "", extractor.ErrAPIDenied},
		{"私网", "https://b23.tv/Abc", 302, "https://127.0.0.1/video/BV1HWCtzkEzD", "", extractor.ErrAPIDenied},
		{"非视频", "https://b23.tv/Abc", 302, "https://www.bilibili.com/read/cv123", "", extractor.ErrAPIDenied},
		{"降级HTTP", "https://b23.tv/Abc", 302, "http://www.bilibili.com/video/BV1HWCtzkEzD", "", extractor.ErrAPIDenied},
		{"缺少地址", "https://b23.tv/Abc", 302, "", "", extractor.ErrAPIDenied},
		{"循环", "https://b23.tv/Abc", 302, "/Abc", "", extractor.ErrAPIDenied},
		{"失效", "https://b23.tv/Abc", 410, "", "", extractor.ErrResourceExpired},
		{"网络异常", "https://b23.tv/Abc", 0, "", "", extractor.ErrNetworkFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ext := New(nil)
			requests := 0
			ext.shortClient = &http.Client{Transport: shortTransport(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.URL.Scheme != "https" || req.URL.Host != "b23.tv" || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" {
					t.Fatalf("unexpected redirect request: %v", req.URL)
				}
				if tt.status == 0 {
					return nil, errors.New("offline")
				}
				return &http.Response{
					StatusCode: tt.status,
					Header:     http.Header{"Location": {tt.location}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			})}
			got, err := ext.resolveShareURL(context.Background(), tt.raw)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("resolve error = %v, want %v", err, tt.wantErr)
			}
			if err == nil && got.String() != tt.want {
				t.Fatalf("redirect URL = %s, want %s", got, tt.want)
			}
			if tt.name == "循环" && requests != 5 {
				t.Fatalf("loop should stop at 5 attempts, got %d", requests)
			}
		})
	}
}

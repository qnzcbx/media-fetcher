package instagram

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"media-fetcher/core/extractor"
)

type instagramShareTransport func(*http.Request) (*http.Response, error)

func (f instagramShareTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResolveInstagramShare(t *testing.T) {
	for _, path := range []string{"/share/Share123", "/share/p/Share123/", "/share/reel/Share123"} {
		raw := "https://instagram.com" + path + "?igsh=fixture"
		tgt, err := parseURL(raw)
		if err != nil || !tgt.short || tgt.source != "https://www.instagram.com"+strings.TrimSuffix(path, "/") {
			t.Fatalf("parse %q = %+v, %v", raw, tgt, err)
		}
	}
	share, err := parseURL("https://www.instagram.com/share/reel/Share123")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		location string
		code     string
		wantErr  error
	}{
		{"/reel/Chunk8-jurw/?igsh=fixture", "Chunk8-jurw", nil},
		{"/accounts/login/?next=/reel/Chunk8-jurw/", "", errLogin},
		{"https://www.instagram.com.example/reel/Chunk8-jurw/", "", extractor.ErrAPIDenied},
		{"http://www.instagram.com/reel/Chunk8-jurw/", "", extractor.ErrAPIDenied},
		{"/share/reel/Share123", "", extractor.ErrAPIDenied},
	}
	for _, tt := range tests {
		t.Run(tt.location, func(t *testing.T) {
			client := &http.Client{Transport: instagramShareTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != share.source || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" {
					t.Fatalf("unexpected Instagram share request: %s", req.URL)
				}
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": {tt.location}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			})}
			post, err := resolveSharedPost(context.Background(), client, share)
			if !errors.Is(err, tt.wantErr) || post.code != tt.code {
				t.Fatalf("resolve = %+v, %v; want shortcode %q, %v", post, err, tt.code, tt.wantErr)
			}
		})
	}
}

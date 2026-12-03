package lofter

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

func CDNHost(host string) bool {
	return strings.HasSuffix(host, ".lf127.net") ||
		strings.HasPrefix(host, "imglf") && (strings.HasSuffix(host, ".127.net") || strings.HasSuffix(host, ".126.net"))
}

func ImageURL(raw string) string {
	if cdn := httpguard.NormalizeCDN(raw, CDNHost); cdn != "" {
		return cdn
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() ||
		u.Fragment != "" || u.Path == "" || net.ParseIP(u.Host) != nil || !strings.Contains(u.Host, ".") {
		return ""
	}
	return u.String()
}

// ImageClient 平台 CDN 沿用现有代理，外站经公网受控直连。两条路径均不附带站点凭证。
func ImageClient(raw string, base *http.Client) *http.Client {
	direct := httpguard.NewTransport(CDNHost)
	client := &http.Client{Transport: direct, Timeout: 30 * time.Second}
	initial, err := url.Parse(raw)
	trusted := err == nil && CDNHost(strings.ToLower(initial.Hostname()))
	if transport, ok := base.Transport.(*http.Transport); ok && trusted {
		client.Transport = httpguard.WithProxy(direct, transport)
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || ImageURL(req.URL.String()) != req.URL.String() ||
			trusted && !CDNHost(strings.ToLower(req.URL.Hostname())) {
			return extractor.ErrAPIDenied
		}
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		req.Header.Del("Referer")
		return nil
	}
	return client
}

func imageItem(index int, raw string) extractor.ImageItem {
	res := extractor.ImageItem{Index: index}
	raw = ImageURL(raw)
	u, err := url.Parse(raw)
	ext := ".jpg"
	if err == nil && u.Host != "" {
		switch suffix := strings.ToLower(path.Ext(u.Path)); suffix {
		case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".bmp":
			ext = suffix
		}
		res.URL = raw
		if query := u.Query(); CDNHost(strings.ToLower(u.Hostname())) && query.Has("imageView") {
			for _, key := range []string{"imageView", "thumbnail", "quality", "stripmeta", "type"} {
				query.Del(key)
			}
			u.RawQuery = query.Encode()
			res.URL = u.String()
			res.BackupURLs = []string{raw}
		}
	}
	res.Filename = fmt.Sprintf("%03d%s", index, ext)
	return res
}

// ProbeImageSizes 只查询少量平台原图的 Content-Length，未知时保留空值。
func ProbeImageSizes(ctx context.Context, images []extractor.ImageItem, base *http.Client) {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	var workers sync.WaitGroup
	for index := range images[:min(len(images), 4)] {
		raw := images[index].URL
		u, err := url.Parse(raw)
		if err != nil || ImageURL(raw) != raw || !CDNHost(u.Hostname()) {
			continue
		}
		workers.Go(func() {
			req, err := http.NewRequestWithContext(ctx, http.MethodHead, raw, nil)
			if err != nil {
				return
			}
			req.Header.Set("User-Agent", "Mozilla/5.0")
			req.Header.Set("Referer", "https://www.lofter.com/")
			client := ImageClient(raw, base)
			defer client.CloseIdleConnections()
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") &&
				resp.ContentLength > 0 && resp.Header.Get("Content-Encoding") == "" && resp.Request != nil &&
				resp.Request.Method == http.MethodHead && resp.Request.URL.String() == raw {
				images[index].Size = resp.ContentLength
			}
		})
	}
	workers.Wait()
}

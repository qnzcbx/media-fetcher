package bluesky

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func isVideoPlaylist(u *url.URL) bool {
	return publicHTTPS(u) && u.Host == "video.bsky.app" &&
		strings.HasPrefix(u.Path, "/watch/") && strings.HasSuffix(u.Path, ".m3u8")
}

// 只从公开播放清单读取时长。下载使用 PDS Blob，不请求分片。
func playlistDuration(ctx context.Context, raw string) float64 {
	u, err := url.Parse(raw)
	if err != nil || !isVideoPlaylist(u) {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	client := clientFor(isVideoPlaylist, 6*time.Second)
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return 0
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0
		}
		const limit = 128 << 10
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || len(body) > limit ||
			!strings.HasPrefix(string(body), "#EXTM3U") {
			return 0
		}
		duration, next := readPlaylist(string(body))
		if next == "" {
			return duration
		}
		u, err = resp.Request.URL.Parse(next)
		if err != nil || !isVideoPlaylist(u) {
			return 0
		}
	}
	return 0
}

func readPlaylist(body string) (float64, string) {
	var duration float64
	expectVariant := false
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			expectVariant = true
		} else if expectVariant && line != "" && !strings.HasPrefix(line, "#") {
			return 0, line
		} else if info, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			raw, _, _ := strings.Cut(info, ",")
			if length, err := strconv.ParseFloat(raw, 64); err == nil && length > 0 && !math.IsInf(length, 0) {
				duration += length
			}
		} else if line == "#EXT-X-ENDLIST" && duration <= 24*60*60 {
			return duration, ""
		}
	}
	return 0, ""
}

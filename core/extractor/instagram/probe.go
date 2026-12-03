package instagram

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	_ "golang.org/x/image/webp"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

type prefix struct {
	data   []byte
	total  int64
	ranged bool
}

func probePrefix(ctx context.Context, client *http.Client, source, address string, limit int) (prefix, error) {
	if !IsMediaURL(address) {
		return prefix{}, extractor.ErrAPIDenied
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return prefix{}, extractor.ErrUnsupportedMedia
	}
	downloader.ApplySafeHeaders(req, nil, "", source)
	req.Header.Set("Range", "bytes=0-"+strconv.Itoa(limit-1))
	resp, err := client.Do(req)
	if err != nil {
		return prefix{}, networkError(ctx, err, "探测 Instagram 媒体")
	}
	defer resp.Body.Close()
	out := prefix{total: max(0, resp.ContentLength)}
	var want int64
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusPartialContent:
		s, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes 0-")
		if !ok {
			return prefix{}, extractor.ErrUnsupportedMedia
		}
		endText, totalText, _ := strings.Cut(s, "/")
		end, e1 := strconv.ParseInt(endText, 10, 64)
		total, e2 := strconv.ParseInt(totalText, 10, 64)
		if e1 != nil || e2 != nil || end < 0 || end >= int64(limit) || total <= end {
			return prefix{}, extractor.ErrUnsupportedMedia
		}
		out.ranged, out.total, want = true, total, end+1
	default:
		return prefix{}, statusError(resp.StatusCode)
	}
	out.data, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)))
	if err != nil || len(out.data) == 0 || want > 0 && int64(len(out.data)) != want {
		return prefix{}, networkError(ctx, err, "读取 Instagram 媒体")
	}
	return out, nil
}

func imageFormat(data []byte) (image.Config, string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if format == "jpeg" {
		format = "jpg"
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 32_000_000 {
		return image.Config{}, "", fmt.Errorf("%w：无效的 Instagram 图片", extractor.ErrUnsupportedMedia)
	}
	return cfg, format, nil
}

func videoProbe(ctx context.Context, data []byte) (downloader.MediaProbe, error) {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return downloader.MediaProbe{}, extractor.ErrUnsupportedMedia
	}
	f, err := os.CreateTemp("", "mfetch-instagram-probe-*.mp4")
	if err != nil {
		return downloader.MediaProbe{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return downloader.MediaProbe{}, extractor.ErrUnsupportedMedia
	}
	return downloader.ProbeMedia(ctx, f.Name())
}

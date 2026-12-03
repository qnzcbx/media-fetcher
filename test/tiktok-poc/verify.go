package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/webp"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/ytdlp"
	coreruntime "media-fetcher/core/runtime"
	"media-fetcher/pkg/httpguard"
)

type mediaResult struct {
	Source  string  `json:"source,omitempty"`
	Format  string  `json:"format"`
	Width   int     `json:"width,omitempty"`
	Height  int     `json:"height,omitempty"`
	Video   string  `json:"video_codec,omitempty"`
	Audio   string  `json:"audio_codec,omitempty"`
	Seconds float64 `json:"seconds,omitempty"`
	Bytes   int64   `json:"bytes,omitempty"`
	Range   bool    `json:"range"`
	Path    string  `json:"local_path,omitempty"`
}

func newMediaClient(jar http.CookieJar) *http.Client {
	return &http.Client{Transport: httpguard.NewTransport(mediaHost), Jar: jar, Timeout: 60 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 4 || !mediaURL(req.URL.String()) {
			return extractor.ErrAPIDenied
		}
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		return nil
	}}
}

type sample struct {
	data   []byte
	total  int64
	ranged bool
}

var contentRange = regexp.MustCompile(`^bytes 0-([0-9]+)/([1-9][0-9]*)$`)

func prefix(ctx context.Context, client *http.Client, referer, address string, limit int) (sample, error) {
	if !mediaURL(address) {
		return sample{}, extractor.ErrAPIDenied
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return sample{}, extractor.ErrUnsupportedMedia
	}
	downloader.ApplySafeHeaders(req, nil, "Mozilla/5.0", referer)
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", limit-1))
	resp, err := client.Do(req)
	if err != nil {
		return sample{}, networkError(ctx, err)
	}
	defer resp.Body.Close()
	out := sample{total: max(0, resp.ContentLength)}
	var count int64
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusPartialContent:
		m := contentRange.FindStringSubmatch(resp.Header.Get("Content-Range"))
		if m == nil {
			return sample{}, downloader.ErrInvalidContentRange
		}
		end, e1 := strconv.ParseInt(m[1], 10, 64)
		total, e2 := strconv.ParseInt(m[2], 10, 64)
		if e1 != nil || e2 != nil || end >= int64(limit) || end >= total {
			return sample{}, downloader.ErrInvalidContentRange
		}
		out.ranged, out.total, count = true, total, end+1
	default:
		return sample{}, statusError(resp.StatusCode)
	}
	out.data, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)))
	if err != nil || len(out.data) == 0 || count > 0 && int64(len(out.data)) != count {
		return sample{}, networkError(ctx, err)
	}
	return out, nil
}

func isMP4(data []byte) bool {
	return len(data) >= 12 && string(data[4:8]) == "ftyp"
}

func probeMusic(ctx context.Context, client *http.Client, referer, address string) (mediaResult, error) {
	p, err := prefix(ctx, client, referer, address, 4096)
	if err != nil {
		return mediaResult{}, err
	}
	typ := "mp3"
	switch {
	case isMP4(p.data):
		typ = "mp4"
	case bytes.HasPrefix(p.data, []byte("ID3")), len(p.data) > 2 && p.data[0] == 0xff && p.data[1]&0xe0 == 0xe0:
	default:
		return mediaResult{}, fmt.Errorf("%w：背景音乐响应没有可识别的音频文件头", extractor.ErrUnsupportedMedia)
	}
	return mediaResult{Format: typ, Bytes: p.total, Range: p.ranged}, nil
}

func verifyNative(ctx context.Context, client *http.Client, r report, index int, out string) (mediaResult, error) {
	if len(r.Photos) == 0 {
		if index > len(r.Video) {
			return mediaResult{}, fmt.Errorf("%w：视频候选序号不存在", extractor.ErrUnsupportedMedia)
		}
		return verifyVideo(ctx, client, r.Source, r.Video[index-1], out)
	}
	if index > len(r.Photos) {
		return mediaResult{}, fmt.Errorf("%w：图片位置不存在", extractor.ErrUnsupportedMedia)
	}
	return verifyPhoto(ctx, client, r.Source, r.Photos[index-1], out)
}

func verifyPhoto(ctx context.Context, client *http.Client, referer string, photo photo, out string) (mediaResult, error) {
	var best extractor.MediaDownloadTrack
	var firstErr error
	for _, raw := range photo.links[:min(len(photo.links), 6)] {
		p, err := prefix(ctx, client, referer, raw, 256<<10)
		if err != nil {
			if errors.Is(err, extractor.ErrAPIDenied) {
				return mediaResult{}, err
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(p.data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 {
			continue
		}
		// 允许缩放取整误差，拒绝更大的裁切版。
		if photo.Width > 0 && photo.Height > 0 && photo.Width <= 8192 && photo.Height <= 8192 {
			delta := cfg.Width*photo.Height - cfg.Height*photo.Width
			if max(delta, -delta) > 2*max(photo.Width, photo.Height) {
				continue
			}
		}
		if cfg.Width*cfg.Height > best.Width*best.Height {
			best = extractor.MediaDownloadTrack{URL: raw, Width: cfg.Width, Height: cfg.Height, Size: p.total, Range: p.ranged}
		}
	}
	if best.URL == "" {
		if firstErr != nil {
			return mediaResult{}, firstErr
		}
		return mediaResult{}, fmt.Errorf("%w：未找到完整构图图片", extractor.ErrUnsupportedMedia)
	}
	dir, cleanup, err := sampleDir(out)
	if err != nil {
		return mediaResult{}, err
	}
	defer cleanup()
	plan := extractor.MediaDownloadPlan{Kind: extractor.DownloadImage, Main: best}
	path, format, err := downloader.DownloadMediaPlan(ctx, client, plan, dir, referer, nil)
	if err != nil {
		return mediaResult{}, downloadError(ctx, err)
	}
	return fileResult(path, out, mediaResult{Source: "imagePost", Format: format, Width: best.Width, Height: best.Height, Range: best.Range})
}

func verifyVideo(ctx context.Context, client *http.Client, referer string, candidate videoCandidate, out string) (mediaResult, error) {
	p, err := prefix(ctx, client, referer, candidate.address, 4096)
	if err != nil {
		return mediaResult{}, err
	}
	if !isMP4(p.data) {
		return mediaResult{}, fmt.Errorf("%w：响应没有 MP4 文件头", extractor.ErrUnsupportedMedia)
	}
	dir, cleanup, err := sampleDir(out)
	if err != nil {
		return mediaResult{}, err
	}
	defer cleanup()
	opts := downloader.DownloadOptions{
		OutputDir: dir, Filename: "video.mp4", Referer: referer, UserAgent: "Mozilla/5.0", MaxBytes: 150 << 20,
		ExpectedSize: p.total, MaxRetries: 1,
	}
	if p.total > opts.MaxBytes {
		return mediaResult{}, fmt.Errorf("%w：媒体超过 PoC 下载上限", extractor.ErrUnsupportedMedia)
	}
	if p.ranged && p.total > 0 {
		opts.ChunkSize = 2 << 20
	}
	path, err := downloader.New(client).Download(ctx, nil, candidate.address, opts)
	if err != nil {
		return mediaResult{}, downloadError(ctx, err)
	}
	m, err := downloader.ProbeMedia(ctx, path)
	if err != nil || !strings.Contains(","+m.Format.Name+",", ",mp4,") || m.Seconds() <= 0 {
		return mediaResult{}, fmt.Errorf("%w：ffprobe 无法确认完整 MP4", extractor.ErrUnsupportedMedia)
	}
	result := mediaResult{Source: candidate.Source, Format: "mp4", Seconds: m.Seconds(), Range: p.ranged}
	for _, stream := range m.Streams {
		switch stream.Type {
		case "video":
			result.Video, result.Width, result.Height = stream.Codec, stream.Width, stream.Height
		case "audio":
			result.Audio = stream.Codec
		}
	}
	if result.Width <= 0 || result.Height <= 0 {
		return mediaResult{}, fmt.Errorf("%w：MP4 没有视频轨", extractor.ErrUnsupportedMedia)
	}
	result, err = fileResult(path, out, result)
	if err == nil && p.total > 0 && result.Bytes != p.total {
		return mediaResult{}, downloader.ErrIncompleteDownload
	}
	return result, err
}

func sampleDir(parent string) (string, func(), error) {
	dir, err := os.MkdirTemp(parent, "mfetch-tiktok-")
	if err != nil {
		return "", nil, err
	}
	return dir, func() {
		if parent == "" {
			_ = os.RemoveAll(dir)
		}
	}, nil
}

func fileResult(path, out string, result mediaResult) (mediaResult, error) {
	info, err := os.Stat(path)
	if err != nil {
		return mediaResult{}, err
	}
	result.Bytes = info.Size()
	if out != "" {
		result.Path = path
	}
	return result, nil
}

func downloadError(ctx context.Context, err error) error {
	var status *downloader.HTTPStatusError
	if errors.As(err, &status) {
		return statusError(status.Code)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return networkError(ctx, urlErr)
	}
	return err
}

type toolReport struct {
	ElapsedMS int64            `json:"elapsed_ms"`
	Video     []videoCandidate `json:"video,omitempty"`
	AudioOnly int              `json:"audio_only_count,omitempty"`
	File      *mediaResult     `json:"file,omitempty"`
	Error     string           `json:"error,omitempty"`
}

func compareTool(ctx context.Context, client *http.Client, t target, verify bool, out string) *toolReport {
	result := &toolReport{}
	bin, err := coreruntime.ResolveYTDLP(coreruntime.Options{})
	if err != nil {
		result.Error = "现有 yt-dlp 不可用"
		return result
	}
	ctxTool, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	start := time.Now()
	data, diag, err := ytdlp.Run(ctxTool, bin.Path, []string{
		"--ignore-config", "--no-config-locations", "--no-cookies", "--no-cookies-from-browser",
		"--no-plugin-dirs", "--no-cache-dir", "--no-js-runtimes", "--no-playlist",
		"--socket-timeout", "12", "--retries", "0", "--extractor-retries", "0",
		"--use-extractors", "tiktok", "--skip-download", "--dump-single-json", "--", t.address,
	})
	result.ElapsedMS = time.Since(start).Milliseconds()
	if err != nil {
		msg := strings.ToLower(diag)
		switch {
		case ctxTool.Err() != nil:
			result.Error = ctxTool.Err().Error()
		case strings.Contains(msg, "unsupported url"), strings.Contains(msg, "no suitable extractor"):
			result.Error = "yt-dlp 不支持该帖子链接"
		case strings.Contains(msg, "429"), strings.Contains(msg, "403"), strings.Contains(msg, "login"), strings.Contains(msg, "captcha"), strings.Contains(msg, "region"):
			result.Error = "yt-dlp 遇到平台访问限制"
		default:
			result.Error = "yt-dlp 未取得该帖的媒体规格"
		}
		return result
	}
	var root struct {
		ID      json.Number
		Formats []struct {
			URL, Protocol, Ext, VCodec, ACodec string
			Width, Height                      int
			FileSize                           int64
			TBR                                float64
			Manifest                           string `json:"manifest_url"`
			Fragments                          []json.RawMessage
			DRM                                json.RawMessage `json:"has_drm"`
		}
	}
	if json.Unmarshal(data, &root) != nil || string(root.ID) != t.id {
		result.Error = "yt-dlp 响应与目标帖子不符"
		return result
	}
	for i := len(root.Formats) - 1; i >= 0; i-- {
		f := root.Formats[i]
		if f.VCodec == "none" && f.ACodec != "" && f.ACodec != "none" {
			result.AudioOnly++
		}
		if f.Protocol != "https" || f.Ext != "mp4" || f.Width <= 0 || f.Height <= 0 ||
			f.VCodec == "" || f.VCodec == "none" || f.ACodec == "none" || f.Manifest != "" || len(f.Fragments) > 0 ||
			len(f.DRM) != 0 && string(f.DRM) != "false" && string(f.DRM) != "null" || !mediaURL(f.URL) {
			continue
		}
		result.Video = append(result.Video, videoCandidate{"yt-dlp", f.Width, f.Height, int(f.TBR * 1000), f.VCodec, f.FileSize, f.URL})
	}
	if !verify || len(result.Video) == 0 {
		return result
	}
	file, err := verifyVideo(ctx, client, t.address, result.Video[0], out)
	if err != nil {
		result.Error = err.Error()
	} else {
		result.File = &file
	}
	return result
}

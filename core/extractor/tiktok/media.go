package tiktok

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/webp"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

const (
	maxItems           = 32
	maxVideoCandidates = 16
	maxMirrors         = 3
)

var (
	contentRange   = regexp.MustCompile(`^bytes 0-([0-9]+)/([1-9][0-9]*)$`)
	imageObject    = regexp.MustCompile(`^/tos-[A-Za-z0-9_-]+/[A-Za-z0-9_-]{8,128}$`)
	imageSelection = regexp.MustCompile(`^image-[a-f0-9]{64}$`)
	imageStream    = regexp.MustCompile(`^image:[1-9][0-9]{0,3}x[1-9][0-9]{0,3}:(jpg|png|webp)$`)
	videoStream    = regexp.MustCompile(`^mp4:[a-f0-9]{64}$`)
)

func ValidSelection(post, media, stream string) bool {
	return postID.MatchString(post) && (media == post && videoStream.MatchString(stream) ||
		imageSelection.MatchString(media) && imageStream.MatchString(stream))
}

type sample struct {
	data   []byte
	total  int64
	ranged bool
}

func prefix(ctx context.Context, client *http.Client, ref, address string, limit int) (sample, error) {
	if !mediaURL(address) {
		return sample{}, extractor.ErrAPIDenied
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return sample{}, extractor.ErrUnsupportedMedia
	}
	downloader.ApplySafeHeaders(req, nil, "", ref)
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", limit-1))
	resp, err := client.Do(req)
	if err != nil {
		return sample{}, networkError(ctx, err)
	}
	defer resp.Body.Close()
	out := sample{total: max(0, resp.ContentLength)}
	var expected int64
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusPartialContent:
		m := contentRange.FindStringSubmatch(resp.Header.Get("Content-Range"))
		if m == nil {
			return sample{}, downloader.ErrInvalidContentRange
		}
		end, endErr := strconv.ParseInt(m[1], 10, 64)
		total, totalErr := strconv.ParseInt(m[2], 10, 64)
		if endErr != nil || totalErr != nil || end != min(int64(limit), total)-1 ||
			resp.ContentLength >= 0 && resp.ContentLength != end+1 {
			return sample{}, downloader.ErrInvalidContentRange
		}
		out.ranged, out.total, expected = true, total, end+1
	default:
		return sample{}, statusError(resp.StatusCode)
	}
	out.data, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)))
	if err != nil || len(out.data) == 0 || expected > 0 && int64(len(out.data)) != expected {
		return sample{}, networkError(ctx, err)
	}
	return out, nil
}

type variant struct {
	stream  extractor.VideoStream
	plan    extractor.MediaDownloadPlan
	mirrors []string
	seconds float64
	rate    float64
}

func mediaLinks(raw []string, limit int) []string {
	var urls []string
	for _, address := range raw {
		if mediaURL(address) && !slices.Contains(urls, address) {
			urls = append(urls, address)
			if len(urls) == limit {
				break
			}
		}
	}
	return urls
}

func imageObjectKey(u *url.URL) string {
	dir, name := path.Split(u.EscapedPath())
	object, _, _ := strings.Cut(name, "~")
	key := dir + object
	if !imageObject.MatchString(key) {
		return ""
	}
	return key
}

func imageID(urls []string) string {
	var key string
	for _, raw := range urls {
		u := httpsURL(raw)
		if u == nil || !strings.Contains(u.EscapedPath(), "~") {
			return ""
		}
		identity := imageObjectKey(u)
		if identity == "" || key != "" && key != identity {
			return ""
		}
		key = identity
	}
	if key == "" {
		return ""
	}
	// 媒体 ID 也参与历史缩略图命名，使用 Windows 文件名允许的字符。
	return fmt.Sprintf("image-%x", sha256.Sum256([]byte(key)))
}

func probeImage(ctx context.Context, c *http.Client, ref string, img imageEntry, urls []string) (variant, error) {
	var best variant
	var failure error
	if img.Width <= 0 || img.Height <= 0 || img.Width > 8192 || img.Height > 8192 {
		return best, extractor.ErrUnsupportedMedia
	}
	for _, address := range urls {
		data, err := prefix(ctx, c, ref, address, 128<<10)
		if err != nil {
			failure = preferredError(failure, err)
			if errors.Is(err, extractor.ErrAPIDenied) {
				break
			}
			continue
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data.data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 ||
			cfg.Width*cfg.Height > 32_000_000 || data.total > 24<<20 {
			continue
		}
		delta := cfg.Width*img.Height - cfg.Height*img.Width
		if max(delta, -delta) > 2*max(img.Width, img.Height) || cfg.Width*cfg.Height <= best.stream.Width*best.stream.Height {
			continue
		}
		if format == "jpeg" {
			format = "jpg"
		}
		best = variant{
			stream: extractor.VideoStream{StreamKey: fmt.Sprintf("image:%dx%d:%s", cfg.Width, cfg.Height, format),
				Width: cfg.Width, Height: cfg.Height, Container: format, Size: data.total, QualityLabel: "完整图片"},
			plan: extractor.MediaDownloadPlan{Kind: extractor.DownloadImage, Main: extractor.MediaDownloadTrack{
				URL: address, Width: cfg.Width, Height: cfg.Height, Size: data.total, Range: data.ranged,
				PrefixBytes: len(data.data), PrefixHash: fmt.Sprintf("%x", sha256.Sum256(data.data))}},
		}
		if cfg.Width == img.Width && cfg.Height == img.Height {
			break
		}
	}
	if best.stream.StreamKey == "" {
		return best, preferredError(failure, fmt.Errorf("%w：TikTok 图片缺少可验证的完整构图", extractor.ErrUnsupportedMedia))
	}
	return best, nil
}

func probeVideo(ctx context.Context, c *http.Client, ref string, addresses []string) (variant, error) {
	var failure error
	for i, address := range addresses {
		data, err := prefix(ctx, c, ref, address, 512<<10)
		if err == nil {
			var spec variant
			spec, err = inspectVideo(ctx, address, data)
			if err == nil {
				// 备用地址来自同一表示，并在实际使用前再次核对文件前缀和长度。
				spec.mirrors = slices.Clone(addresses[i+1:])
				return spec, nil
			}
		}
		failure = preferredError(failure, err)
		if ctx.Err() != nil || errors.Is(err, extractor.ErrAPIDenied) {
			break
		}
	}
	return variant{}, preferredError(failure, extractor.ErrUnsupportedMedia)
}

func inspectVideo(ctx context.Context, address string, data sample) (variant, error) {
	if len(data.data) < 12 || string(data.data[4:8]) != "ftyp" || data.total > 500<<20 {
		return variant{}, extractor.ErrUnsupportedMedia
	}
	f, err := os.CreateTemp("", "mfetch-tiktok-probe-*.mp4")
	if err != nil {
		return variant{}, err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data.data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return variant{}, err
	}
	info, err := downloader.ProbeMedia(ctx, f.Name())
	if ctx.Err() != nil {
		return variant{}, ctx.Err()
	}
	if err != nil || info.Seconds() <= 0 || !slices.Contains(strings.Split(info.Format.Name, ","), "mp4") {
		return variant{}, extractor.ErrUnsupportedMedia
	}
	var v extractor.VideoStream
	var videoCount int
	var rate float64
	for _, track := range info.Streams {
		switch track.Type {
		case "video":
			videoCount++
			v.Width, v.Height, v.Codec = track.Width, track.Height, downloader.NormalizeVideoCodec(track.Codec)
			n, d, _ := strings.Cut(track.FrameRate, "/")
			numerator, _ := strconv.ParseFloat(n, 64)
			denominator, _ := strconv.ParseFloat(d, 64)
			if denominator > 0 && numerator/denominator > 0 && numerator/denominator <= 240 {
				rate = numerator / denominator
				v.FrameRate = strconv.FormatFloat(rate, 'f', 0, 64)
			}
		case "audio":
			v.HasAudio = true
		}
	}
	if videoCount != 1 || v.Width <= 0 || v.Height <= 0 || v.Width > 8192 || v.Height > 8192 ||
		!slices.Contains([]string{"avc", "hevc", "av1", "mpeg4"}, v.Codec) {
		return variant{}, extractor.ErrUnsupportedMedia
	}
	kind := extractor.DownloadSilent
	if v.HasAudio {
		kind = extractor.DownloadProgressive
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(data.data))
	keyInput := fmt.Sprintf("%s:%d:%d", hash, len(data.data), data.total)
	v.StreamKey = fmt.Sprintf("mp4:%x", sha256.Sum256([]byte(keyInput)))
	v.Container, v.Size = "mp4", data.total
	if v.Size > 0 {
		v.Bandwidth = int64(float64(v.Size) * 8 / info.Seconds())
	}
	track := extractor.MediaDownloadTrack{URL: address, Codec: v.Codec, Width: v.Width, Height: v.Height, Size: v.Size,
		Range: data.ranged, PrefixBytes: len(data.data), PrefixHash: hash}
	return variant{stream: v, plan: extractor.MediaDownloadPlan{Kind: kind, Main: track}, seconds: info.Seconds(), rate: rate}, nil
}

func preferredError(old, next error) error {
	if old == nil || errors.Is(next, extractor.ErrAPIDenied) ||
		(!errors.Is(old, extractor.ErrAPIDenied) && errors.Is(next, extractor.ErrNetworkFailed)) {
		return next
	}
	return old
}

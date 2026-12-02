package twitter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/ytdlp"
	coreruntime "media-fetcher/core/runtime"
)

var linkPattern = regexp.MustCompile(`https?://[^\s<>"'，。！？；【】（）]+`)
var postPath = regexp.MustCompile(`^/(?:i/web|[a-zA-Z0-9_]{1,15})/status/([1-9][0-9]{0,19})(/video/[1-9][0-9]{0,2})?/?$`)
var mediaIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

type target struct {
	post, canonical, media string
	indexed                bool
}

func parseTarget(raw string) (target, error) {
	if link := linkPattern.FindString(raw); link != "" {
		raw = strings.TrimRight(link, `,.)]）》】`)
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Port() != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return target{}, extractor.ErrInvalidURL
	}
	switch strings.ToLower(u.Hostname()) {
	case "x.com", "twitter.com", "www.x.com", "www.twitter.com", "mobile.twitter.com":
	default:
		return target{}, extractor.ErrInvalidURL
	}
	m := postPath.FindStringSubmatch(u.EscapedPath())
	if m == nil {
		return target{}, extractor.ErrInvalidURL
	}
	media := u.Query().Get("mfetch_media")
	if media != "" && (!mediaIDPattern.MatchString(media) || m[2] != "") {
		return target{}, extractor.ErrInvalidURL
	}
	return target{post: m[1], canonical: "https://x.com/i/web/status/" + m[1] + m[2], media: media, indexed: m[2] != ""}, nil
}

// CleanSource 清理分享参数，保留明确指定的平台视频序号。
func CleanSource(raw string) string {
	t, err := parseTarget(raw)
	if err != nil {
		return ""
	}
	return t.canonical
}

// Extractor 只使用匿名 X 帖子元数据与受信任的直连媒体。
type Extractor struct {
	client *http.Client
	probe  func(context.Context, string, map[string]string) (downloader.MediaProbe, int64, bool, error)
}

func New(cred *auth.CredentialService) *Extractor {
	client := MediaClient(cred.GetAnonymousClient("twitter"))
	e := &Extractor{client: client}
	e.probe = e.probePrefix
	return e
}
func (*Extractor) SiteID() string        { return "twitter" }
func (*Extractor) Match(raw string) bool { _, err := parseTarget(raw); return err == nil }

func (e *Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if opt.RequireAuth || opt.AccountID != "" {
		return nil, fmt.Errorf("%w: X 当前仅支持匿名解析", extractor.ErrAPIDenied)
	}
	t, err := parseTarget(raw)
	if err != nil {
		return nil, err
	}
	tool, err := coreruntime.ResolveYTDLP(coreruntime.Options{})
	if err != nil {
		return nil, fmt.Errorf("未找到 X 解析组件 yt-dlp: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	playlist := "--yes-playlist"
	if t.indexed {
		playlist = "--no-playlist"
	}
	args := []string{"--ignore-config", "--no-config-locations", "--no-cookies", "--no-cookies-from-browser", "--no-js-runtimes", "--no-cache-dir", "--no-plugin-dirs", "--skip-download", "--dump-single-json", "--use-extractors", "twitter", "--socket-timeout", "12", playlist, "--", t.canonical}
	rawJSON, stderr, err := ytdlp.Run(ctx, tool.Path, args)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, classify(stderr)
	}
	return e.parse(ctx, t, rawJSON)
}

func classify(stderr string) error {
	s := strings.ToLower(stderr)
	switch {
	case strings.Contains(s, "guest token"):
		return fmt.Errorf("%w: X 匿名访客令牌获取失败", extractor.ErrAPIDenied)
	case strings.Contains(s, "429") || strings.Contains(s, "rate limit"):
		return fmt.Errorf("%w: X 请求频率受限", extractor.ErrAPIDenied)
	case strings.Contains(s, "no suitable extractor"):
		return unsupported()
	case strings.Contains(s, "login") || strings.Contains(s, "log in") || strings.Contains(s, "protected"):
		return fmt.Errorf("%w: 此 X 帖子需要登录或访问授权", extractor.ErrAPIDenied)
	case strings.Contains(s, "not found") || strings.Contains(s, "deleted") || strings.Contains(s, "404") || strings.Contains(s, "does not exist"):
		return fmt.Errorf("%w: X 帖子不存在或已删除", extractor.ErrAPIDenied)
	case strings.Contains(s, "no video could be found") || strings.Contains(s, "is not a video"):
		return fmt.Errorf("%w: X 帖子未返回视频，可能仅有静态图片或匿名元数据不可用", extractor.ErrUnsupportedMedia)
	case strings.Contains(s, "403") || strings.Contains(s, "401") || strings.Contains(s, "unavailable"):
		return fmt.Errorf("%w: X 匿名访问受限或指定媒体不可用", extractor.ErrAPIDenied)
	case strings.Contains(s, "proxy") || strings.Contains(s, "timed out") || strings.Contains(s, "unable to download") || strings.Contains(s, "connection"):
		return fmt.Errorf("%w: X 网络或代理异常", extractor.ErrNetworkFailed)
	default:
		return fmt.Errorf("%w: X 未能返回可用帖子元数据", extractor.ErrAPIDenied)
	}
}

type entry struct {
	ID         string            `json:"id"`
	Post       string            `json:"display_id"`
	Title      string            `json:"title"`
	Thumbnail  string            `json:"thumbnail"`
	Uploader   string            `json:"uploader"`
	Type       string            `json:"_type"`
	Extractor  string            `json:"extractor"`
	Duration   float64           `json:"duration"`
	Live       bool              `json:"is_live"`
	LiveStatus string            `json:"live_status"`
	Entries    []entry           `json:"entries"`
	Headers    map[string]string `json:"http_headers"`
	Formats    []format          `json:"formats"`
}
type format struct {
	ID       string            `json:"format_id"`
	URL      string            `json:"url"`
	Protocol string            `json:"protocol"`
	Ext      string            `json:"ext"`
	Video    string            `json:"vcodec"`
	Audio    string            `json:"acodec"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	FPS      float64           `json:"fps"`
	TBR      float64           `json:"tbr"`
	Size     int64             `json:"filesize"`
	DRM      any               `json:"has_drm"`
	Headers  map[string]string `json:"http_headers"`
}

func (e *Extractor) parse(ctx context.Context, t target, raw []byte) (*extractor.MediaInfo, error) {
	var post entry
	if json.Unmarshal(raw, &post) != nil {
		return nil, fmt.Errorf("%w: X 元数据格式无效", extractor.ErrAPIDenied)
	}
	if post.Extractor != "" && post.Extractor != "twitter" {
		return nil, unsupported()
	}
	entries := post.Entries
	if post.Type != "playlist" {
		entries = []entry{post}
	}
	if t.indexed && post.Type == "playlist" {
		return nil, fmt.Errorf("%w: X 未能定位链接指定的视频", extractor.ErrAPIDenied)
	}
	source := t.canonical
	if t.media != "" {
		source += "?mfetch_media=" + t.media
	}
	result := &extractor.MediaInfo{SiteID: "twitter", ID: t.post, Title: post.Title, Author: post.Uploader, IsAnonymous: true, SourceURL: source, Type: extractor.MediaTypeVideo}
	for _, item := range entries {
		if !belongsToPost(item, t.post) || !hasDirectFormat(item) {
			continue
		}
		label := fmt.Sprintf("视频 %d", len(result.Episodes)+1)
		if item.Duration > 0 && item.Duration < 86400 {
			label += fmt.Sprintf(" · %d:%02d", int(item.Duration)/60, int(item.Duration)%60)
		}
		result.Episodes = append(result.Episodes, extractor.Episode{ID: item.ID, Title: label, URL: t.canonical + "?mfetch_media=" + item.ID})
	}
	if t.media != "" && len(result.Episodes) == 0 {
		return nil, fmt.Errorf("%w: 所选 X 媒体已失效", extractor.ErrResourceExpired)
	}
	if len(result.Episodes) == 0 {
		return nil, unsupported()
	}
	if len(result.Episodes) > 1 && t.media == "" {
		return result, nil
	}
	for _, item := range entries {
		if !belongsToPost(item, t.post) || !hasDirectFormat(item) || t.media != "" && item.ID != t.media {
			continue
		}
		result.ID = item.ID
		result.Title = item.Title
		result.Author = item.Uploader
		if trustedURL(item.Thumbnail, "pbs.twimg.com") {
			result.CoverURL = item.Thumbnail
		}
		if item.Duration > 0 && item.Duration < 86400 {
			result.Duration = time.Duration(item.Duration * float64(time.Second))
		}
		result.ProgressiveStreams = e.streams(ctx, t.post, item)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(result.ProgressiveStreams) == 0 {
			return nil, fmt.Errorf("%w: X 直连媒体轨道探测失败，请检查 ffprobe 或网络", extractor.ErrUnsupportedMedia)
		}
		if t.indexed {
			result.Episodes = nil
		}
		return result, nil
	}
	return nil, fmt.Errorf("%w: 所选 X 媒体已失效", extractor.ErrResourceExpired)
}

func belongsToPost(e entry, post string) bool {
	return mediaIDPattern.MatchString(e.ID) && e.Post == post && (e.Extractor == "" || e.Extractor == "twitter") && !e.Live && (e.LiveStatus == "" || e.LiveStatus == "not_live")
}
func unsupported() error {
	return fmt.Errorf("%w: X 没有受支持的 HTTPS 直连 MP4（暂不支持 HLS 或外链）", extractor.ErrUnsupportedMedia)
}
func direct(f format) bool {
	return f.Protocol == "https" && f.Ext == "mp4" && f.ID != "" && f.Video != "none" && (f.DRM == nil || f.DRM == false) && trustedURL(f.URL, "video.twimg.com")
}
func hasDirectFormat(e entry) bool {
	for _, f := range e.Formats {
		if direct(f) {
			return true
		}
	}
	return false
}

func (e *Extractor) streams(ctx context.Context, post string, item entry) []extractor.VideoStream {
	const rangeChunkSize = 10 << 20
	var streams []extractor.VideoStream
	seen := map[string]bool{}
	for i := len(item.Formats) - 1; i >= 0; i-- {
		f := item.Formats[i]
		if !direct(f) {
			continue
		}
		u, _ := url.Parse(f.URL)
		// 路径不含时效查询参数，避免同码率变体或重新解析时选错资源。
		key := post + ":" + item.ID + ":" + f.ID + ":" + u.EscapedPath()
		if seen[key] {
			continue
		}
		seen[key] = true
		headers := downloader.SanitizeHeaders(item.Headers)
		if headers == nil {
			headers = map[string]string{}
		}
		for k, v := range downloader.SanitizeHeaders(f.Headers) {
			headers[k] = v
		}
		codec, hasAudio := f.Video, f.Audio != "" && f.Audio != "none" && f.Audio != "unknown"
		animated := strings.HasPrefix(u.Path, "/tweet_video/")
		size := f.Size
		var chunkSize int64
		fps := f.FPS
		if animated || codec == "" || codec == "unknown" || f.Audio == "" || f.Audio == "unknown" {
			p, n, hasRange, err := e.probe(ctx, f.URL, headers)
			if err != nil {
				continue
			}
			if n > 0 {
				size = n
			}
			if hasRange && size > rangeChunkSize {
				chunkSize = rangeChunkSize
			}
			codec = ""
			hasAudio = false
			for _, track := range p.Streams {
				switch track.Type {
				case "video":
					codec = track.Codec
					if f.Width <= 0 || f.Height <= 0 {
						f.Width, f.Height = track.Width, track.Height
					}
					if fps <= 0 {
						fps = frameRate(track.FrameRate)
					}
				case "audio":
					hasAudio = true
				}
			}
			if codec == "" || animated && hasAudio {
				continue
			}
		}
		label := "MP4"
		if f.Width > 0 && f.Height > 0 {
			label = fmt.Sprintf("%d × %d", f.Width, f.Height)
		}
		group := fmt.Sprintf("%dx%d@%g", f.Width, f.Height, fps)
		if f.Width <= 0 || f.Height <= 0 {
			group = f.ID
		}
		fpsLabel := ""
		if fps > 0 && fps <= 1000 {
			fpsLabel = strconv.FormatFloat(math.Round(fps*100)/100, 'f', -1, 64)
		}
		streams = append(streams, extractor.VideoStream{ID: i, StreamKey: key, QualityGroupKey: group, QualityLabel: label, URL: f.URL, Headers: headers, Container: "mp4", MIMEType: "video/mp4", Width: f.Width, Height: f.Height, FrameRate: fpsLabel, Codec: codec, Bandwidth: int64(f.TBR * 1000), Size: size, ChunkSize: chunkSize, HasAudio: hasAudio, Animated: animated})
	}
	return streams
}

func trustedURL(raw, host string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, host) && u.User == nil
}

// MediaClient 复用应用代理，且 MP4 请求及跳转始终限定在平台 CDN。
func MediaClient(base *http.Client) *http.Client {
	client := *base
	client.Jar = nil
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !trustedURL(req.URL.String(), "video.twimg.com") {
			return errors.New("X 媒体跳转超出 CDN 边界")
		}
		return nil
	}
	return &client
}

// probePrefix 只读取有限 MP4 文件头，用本地 ffprobe 核验未知轨道，不将远端地址交给子进程。
func (e *Extractor) probePrefix(ctx context.Context, raw string, headers map[string]string) (downloader.MediaProbe, int64, bool, error) {
	const limit = 1 << 20
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return downloader.MediaProbe{}, 0, false, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", "bytes=0-1048575")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := e.client.Do(req)
	if err != nil {
		return downloader.MediaProbe{}, 0, false, err
	}
	defer resp.Body.Close()
	size := int64(0)
	if resp.StatusCode == http.StatusPartialContent {
		var start, end, total int64
		if n, _ := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); n != 3 || start != 0 || end < 0 || end >= limit || total <= end {
			return downloader.MediaProbe{}, 0, false, errors.New("无效的 MP4 探测区间")
		}
		size = total
	} else if resp.StatusCode == http.StatusOK {
		size = max(0, resp.ContentLength)
	} else {
		return downloader.MediaProbe{}, 0, false, errors.New("MP4 探测请求失败")
	}
	f, err := os.CreateTemp("", "mfetch-x-probe-*.mp4")
	if err != nil {
		return downloader.MediaProbe{}, 0, false, err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, io.LimitReader(resp.Body, limit))
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return downloader.MediaProbe{}, 0, false, errors.Join(err, closeErr)
	}
	p, err := downloader.ProbeMedia(ctx, f.Name())
	if err != nil {
		return p, 0, false, err
	}
	if !strings.Contains(","+p.Format.Name+",", ",mp4,") {
		return p, 0, false, errors.New("资源不是 MP4")
	}
	return p, size, resp.StatusCode == http.StatusPartialContent, nil
}

// IsCoverURL 限制 X 封面来源。
func IsCoverURL(raw string) bool { return trustedURL(raw, "pbs.twimg.com") }

func frameRate(raw string) float64 {
	a, b, ok := strings.Cut(raw, "/")
	if !ok {
		return 0
	}
	n, e1 := strconv.ParseFloat(a, 64)
	d, e2 := strconv.ParseFloat(b, 64)
	if e1 != nil || e2 != nil || d <= 0 || n <= 0 {
		return 0
	}
	if v := n / d; v > 0 && v <= 1000 {
		return v
	}
	return 0
}

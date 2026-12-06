package twitter

import (
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	_ "golang.org/x/image/webp"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const SiteID = "twitter"

var (
	linkPattern    = regexp.MustCompile(`https?://[^\s<>"'，。！？；【】（）]+`)
	postPath       = regexp.MustCompile(`^/(?:i/web|i|[a-zA-Z0-9_]{1,15})/status/([1-9][0-9]{0,19})(?:/(video|photo)/([1-9][0-9]{0,2}))?/?$`)
	articlePath    = regexp.MustCompile(`^/i/article/([1-9][0-9]{0,19})/?$`)
	mediaIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
)

type target struct {
	post      string
	articleID string
	canonical string
	mediaKind string // "" | "photo" | "video"
	index     int
}

func isTwitterHost(host string) bool {
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), ".")) {
	case "x.com", "twitter.com", "www.x.com", "www.twitter.com", "mobile.x.com", "mobile.twitter.com":
		return true
	default:
		return false
	}
}

func parseTarget(raw string) (target, error) {
	if link := linkPattern.FindString(raw); link != "" {
		raw = strings.TrimRight(link, `,.)]）》】`)
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Port() != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return target{}, extractor.ErrInvalidURL
	}
	if !isTwitterHost(u.Hostname()) {
		return target{}, extractor.ErrInvalidURL
	}
	escapedPath := u.EscapedPath()
	if m := articlePath.FindStringSubmatch(escapedPath); m != nil {
		return target{
			articleID: m[1],
			canonical: "https://x.com/i/article/" + m[1],
		}, nil
	}
	m := postPath.FindStringSubmatch(escapedPath)
	if m == nil {
		return target{}, extractor.ErrInvalidURL
	}
	var suffix string
	var index int
	if m[2] != "" && m[3] != "" {
		index, _ = strconv.Atoi(m[3])
		suffix = "/" + m[2] + "/" + m[3]
	}
	return target{
		post:      m[1],
		canonical: "https://x.com/i/web/status/" + m[1] + suffix,
		mediaKind: m[2],
		index:     index,
	}, nil
}

// CleanSource 清理分享参数，保留明确指定的平台图片/视频序号或文章身份。
func CleanSource(raw string) string {
	t, err := parseTarget(raw)
	if err != nil {
		return ""
	}
	return t.canonical
}

func trustedURL(raw, host string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, host) && u.User == nil && u.Opaque == "" && u.Fragment == ""
}

// IsCoverURL 限制 X 封面与图片预览来源。
func IsCoverURL(raw string) bool { return trustedURL(raw, "pbs.twimg.com") }

// IsMediaURL 检查 X 允许的直连图片与视频 CDN 域名。
func IsMediaURL(raw string) bool {
	return trustedURL(raw, "pbs.twimg.com") || trustedURL(raw, "video.twimg.com")
}

// ValidSelection 检查来自入口的帖子、媒体及规格标识。
func ValidSelection(postID, mediaID, streamKey string) bool {
	return mediaIDPattern.MatchString(postID) && mediaIDPattern.MatchString(mediaID) && streamKey != "" && len(streamKey) <= 2048
}

func defaultBaseTransport(base *http.Client) *http.Transport {
	if base != nil {
		if t, ok := base.Transport.(*http.Transport); ok && t != nil {
			return t
		}
	}
	if t, ok := http.DefaultTransport.(*http.Transport); ok && t != nil {
		return t
	}
	return &http.Transport{}
}

// MediaClient 复用应用代理，且重定向始终限定在受信任的 X 媒体 CDN，不携带 CookieJar。
func MediaClient(base *http.Client) *http.Client {
	var client http.Client
	if base != nil {
		client = *base
	}
	client.Jar = nil
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !IsMediaURL(req.URL.String()) {
			return errors.New("X 媒体跳转超出 CDN 边界")
		}
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		return nil
	}
	return &client
}

// ImageClient 返回仅允许 pbs.twimg.com 的匿名图片客户端（用于原图下载及文章插图归档）。
func ImageClient(base *http.Client) *http.Client {
	transport := httpguard.WithProxy(httpguard.NewTransport(func(host string) bool {
		return strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(host), "."), "pbs.twimg.com")
	}), defaultBaseTransport(base))
	return &http.Client{
		Timeout:   0,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !IsCoverURL(req.URL.String()) {
				return errors.New("X 图片跳转超出 CDN 边界")
			}
			req.Header.Del("Cookie")
			req.Header.Del("Authorization")
			return nil
		},
	}
}

// DownloadClient 按媒体种类限定下载客户端的 CDN 边界。
func DownloadClient(stream extractor.VideoStream, base *http.Client) *http.Client {
	if strings.HasPrefix(stream.MIMEType, "image/") {
		return ImageClient(base)
	}
	client := MediaClient(base)
	client.Timeout = 0
	return client
}

// DownloadLimit 返回图片或视频单文件大小安全上限。
func DownloadLimit(stream extractor.VideoStream) int64 {
	if stream.Size > 0 {
		return stream.Size
	}
	if strings.HasPrefix(stream.MIMEType, "image/") {
		return 32 << 20
	}
	return 0
}

// ValidateImageFile 校验已下载的 X 图片非空、未截断且真实图像格式与声明容器一致。
func ValidateImageFile(ctx context.Context, path string, stream extractor.VideoStream) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() <= 0 {
		return fmt.Errorf("%w：下载的图片为空", downloader.ErrIncompleteDownload)
	}
	if stream.Size > 0 && st.Size() < stream.Size {
		return fmt.Errorf("%w：图片下载不完整", downloader.ErrIncompleteDownload)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	var head [512]byte
	n, _ := io.ReadFull(f, head[:])
	if n == 0 {
		return fmt.Errorf("%w：图片内容为空", downloader.ErrIncompleteDownload)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, format, err := image.DecodeConfig(f)
	if err != nil {
		return fmt.Errorf("%w：X 返回的不是有效图片文件", extractor.ErrUnsupportedMedia)
	}
	actual := normalizeImageFormat(format)
	want := normalizeImageFormat(stream.Container)
	if want != "" && actual != want {
		return fmt.Errorf("%w：图片实际格式(%s)与预期(%s)不一致", extractor.ErrUnsupportedMedia, actual, want)
	}
	return nil
}

func normalizeImageFormat(ext string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), ".")) {
	case "jpg", "jpeg":
		return "jpg"
	case "png":
		return "png"
	case "webp":
		return "webp"
	case "gif":
		return "gif"
	default:
		return ""
	}
}

func imageMIME(container string) string {
	switch normalizeImageFormat(container) {
	case "jpg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	default:
		return ""
	}
}

// pbsImageURL 根据 X pbs.twimg.com 图片原链接生成指定尺寸（orig/large/medium/small）的规范地址与扩展名。
func pbsImageURL(raw, size string) (string, string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !IsCoverURL(raw) {
		return "", ""
	}
	q := u.Query()
	ext := normalizeImageFormat(q.Get("format"))
	basePath := u.Path
	if ext == "" {
		if dot := strings.LastIndexByte(basePath, '.'); dot >= 0 && dot > strings.LastIndexByte(basePath, '/') {
			if parsed := normalizeImageFormat(basePath[dot+1:]); parsed != "" {
				ext = parsed
				basePath = basePath[:dot]
			}
		}
	}
	if ext == "" {
		ext = "jpg"
	}
	q.Set("format", ext)
	q.Set("name", size)
	out := url.URL{
		Scheme:   "https",
		Host:     "pbs.twimg.com",
		Path:     basePath,
		RawQuery: q.Encode(),
	}
	return out.String(), ext
}

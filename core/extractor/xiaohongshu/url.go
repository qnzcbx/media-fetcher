package xiaohongshu

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const (
	SiteID        = "xiaohongshu"
	maxPageBytes  = 8 << 20
	maxMediaItems = 32
	mobileUA      = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Mobile/15E148 Safari/604.1"
)

var (
	linkPattern  = regexp.MustCompile(`https?://[^\s<>"'，。！？；【】（）]+`)
	shortPathRe  = regexp.MustCompile(`^/o/([A-Za-z0-9_-]{4,32})/?$`)
	notePathRe   = regexp.MustCompile(`^/(explore|discovery/item)/([0-9a-fA-F]{24})/?$`)
	noteIDRe     = regexp.MustCompile(`^[0-9a-f]{24}$`)
	mediaIDRe    = regexp.MustCompile(`^(?:img|live|vid)-[0-9]{2}-[0-9a-f]{8}$`)
	selectionKey = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
	fileIDRe     = regexp.MustCompile(`^[A-Za-z0-9_./-]{6,256}$`)

	errLoginRequired   = fmt.Errorf("%w：小红书要求登录才能查看该笔记", extractor.ErrAPIDenied)
	errCaptchaRequired = fmt.Errorf("%w：小红书触发安全验证，请稍后重试或重新复制分享链接", extractor.ErrAPIDenied)
	errRateLimited     = fmt.Errorf("%w：小红书请求过于频繁，请稍后再试", extractor.ErrAPIDenied)
	errLinkExpired     = fmt.Errorf("%w：链接可能已失效，请从小红书重新复制分享链接", extractor.ErrResourceExpired)
	errMissingContext  = fmt.Errorf("%w：链接缺少有效访问参数，请从小红书重新复制分享链接", extractor.ErrResourceExpired)
	errNoteUnavailable = fmt.Errorf("%w：笔记不存在、已删除或暂不可公开访问", extractor.ErrResourceExpired)
)

type target struct {
	isShort    bool
	shortHost  string
	shortCode  string
	noteKind   string // "explore" | "discovery/item"
	noteID     string
	xsecToken  string
	xsecSource string
	fetchURL   string // 带必要访问上下文的请求链接
	sourceURL  string // 保留必要访问来源（短链不含裸 token；完整链仅保留 xsec_token/xsec_source 以支持重解析）
}

func isShortHost(host string) bool {
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), ".")) {
	case "xhslink.com", "xhslink.cn":
		return true
	default:
		return false
	}
}

func isMainHost(host string) bool {
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), ".")) {
	case "xiaohongshu.com", "www.xiaohongshu.com", "m.xiaohongshu.com":
		return true
	default:
		return false
	}
}

func isPageHost(host string) bool {
	return isShortHost(host) || isMainHost(host)
}

func isCDNHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" || strings.Contains(h, "..") {
		return false
	}
	return h == "ci.xiaohongshu.com" || strings.HasSuffix(h, ".xhscdn.com")
}

func httpsHost(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && u.User == nil && u.Opaque == "" &&
		u.Hostname() != "" && strings.EqualFold(u.Host, u.Hostname())
}

// parseURL 解析小红书官方短链、完整笔记链接或 App 分享文案。
func parseURL(raw string) (target, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return target{}, extractor.ErrInvalidURL
	}
	candidates := linkPattern.FindAllString(trimmed, 8)
	if len(candidates) == 0 {
		candidates = []string{trimmed}
	}
	for _, cand := range candidates {
		cand = strings.TrimRight(cand, `,.)]）》】~！!？?；;`)
		if t, err := parseSingleURL(cand); err == nil {
			return t, nil
		}
	}
	return target{}, extractor.ErrInvalidURL
}

func parseSingleURL(raw string) (target, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Opaque != "" || u.Port() != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return target{}, extractor.ErrInvalidURL
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if isShortHost(host) {
		m := shortPathRe.FindStringSubmatch(u.EscapedPath())
		if m == nil {
			return target{}, extractor.ErrInvalidURL
		}
		clean := "https://" + host + "/o/" + m[1]
		return target{
			isShort:   true,
			shortHost: host,
			shortCode: m[1],
			fetchURL:  clean,
			sourceURL: clean,
		}, nil
	}
	if isMainHost(host) {
		m := notePathRe.FindStringSubmatch(u.EscapedPath())
		if m == nil {
			return target{}, extractor.ErrInvalidURL
		}
		kind := strings.ToLower(m[1])
		noteID := strings.ToLower(m[2])
		q := u.Query()
		xsecToken := strings.TrimSpace(q.Get("xsec_token"))
		xsecSource := strings.TrimSpace(q.Get("xsec_source"))

		kept := url.Values{}
		if xsecToken != "" {
			kept.Set("xsec_token", xsecToken)
		}
		if xsecSource != "" {
			kept.Set("xsec_source", xsecSource)
		}
		base := "https://www.xiaohongshu.com/" + kind + "/" + noteID
		full := base
		if enc := kept.Encode(); enc != "" {
			full += "?" + enc
		}
		return target{
			noteKind:   kind,
			noteID:     noteID,
			xsecToken:  xsecToken,
			xsecSource: xsecSource,
			fetchURL:   full,
			sourceURL:  full,
		}, nil
	}
	return target{}, extractor.ErrInvalidURL
}

// CleanSource 从原始链接或小红书 App 分享文案中提取规范化链接，保留必要的 xsec_token/xsec_source。
func CleanSource(raw string) string {
	t, err := parseURL(raw)
	if err != nil {
		return ""
	}
	return t.sourceURL
}

// SafeCanonicalURL 返回不含临时访问令牌的稳定笔记规范链接（用于文章归档与日志）。
func SafeCanonicalURL(noteID string) string {
	id := strings.ToLower(strings.TrimSpace(noteID))
	if !noteIDRe.MatchString(id) {
		return ""
	}
	return "https://www.xiaohongshu.com/explore/" + id
}

// RedactURL 移除 URL 中的敏感访问令牌与签名参数，防止泄露到错误文案或日志。
func RedactURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	return u.String()
}

// ValidSelection 校验小红书媒体选择的笔记 ID、资源身份与规格键。
func ValidSelection(postID, mediaID, streamKey string) bool {
	return noteIDRe.MatchString(postID) && mediaIDRe.MatchString(mediaID) && selectionKey.MatchString(streamKey)
}

func makeMediaID(prefix string, photoIndex int, seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return fmt.Sprintf("%s-%02d-%s", prefix, photoIndex, hex.EncodeToString(sum[:4]))
}

// normalizeCDNURL 将受信任的小红书 CDN 地址统一升级为 HTTPS 并校验域名与结构安全。
func normalizeCDNURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	} else if strings.HasPrefix(strings.ToLower(raw), "http://") {
		raw = "https://" + raw[len("http://"):]
	}
	u, err := url.Parse(raw)
	if err != nil || !httpsHost(u) || !isCDNHost(u.Hostname()) || u.Path == "" || u.Fragment != "" {
		return ""
	}
	return u.String()
}

// IsMediaURL 校验 URL 是否位于受信任的小红书官方媒体 CDN 域名下。
func IsMediaURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && httpsHost(u) && isCDNHost(u.Hostname()) && u.Path != "" && u.Fragment == ""
}

// IsCoverURL 校验封面/插图 URL 是否属于受信任的小红书图片 CDN。
func IsCoverURL(raw string) bool {
	return IsMediaURL(raw)
}

func sanitizeFileID(raw string) string {
	s := strings.TrimSpace(strings.TrimPrefix(raw, "/"))
	if s == "" || strings.Contains(s, "..") || !fileIDRe.MatchString(s) {
		return ""
	}
	return s
}

func newSafeTransport(allow func(string) bool) *http.Transport {
	return httpguard.NewTransport(allow)
}

// MediaClient 创建仅允许访问小红书受信任媒体 CDN 的匿名 HTTP 客户端。
func MediaClient(timeout time.Duration) *http.Client {
	client := &http.Client{
		Transport: newSafeTransport(isCDNHost),
		Timeout:   timeout,
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !IsMediaURL(req.URL.String()) {
			return extractor.ErrAPIDenied
		}
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		return nil
	}
	return client
}

// PreviewClient 返回用于桌面端封面预览的小红书受信任 CDN 客户端。
func PreviewClient() *http.Client {
	return MediaClient(10 * time.Second)
}

// ImageClient 返回供公共文章归档下载小红书静态插图的受信任客户端。
func ImageClient(base *http.Client) *http.Client {
	var rt http.RoundTripper = httpguard.NewTransport(isCDNHost)
	if base != nil {
		if bt, ok := base.Transport.(*http.Transport); ok {
			rt = httpguard.WithProxy(httpguard.NewTransport(isCDNHost), bt)
		}
	}
	client := &http.Client{
		Transport: rt,
		Timeout:   30 * time.Second,
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !IsCoverURL(req.URL.String()) {
			return extractor.ErrAPIDenied
		}
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		return nil
	}
	return client
}

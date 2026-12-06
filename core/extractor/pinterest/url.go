// Package pinterest 实现 Pinterest 公开 Pin（单图、GIF、直连 MP4 视频、多图 Carousel 与 Story Pin）的 Go 原生解析。
package pinterest

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"media-fetcher/core/extractor"
)

const SiteID = "pinterest"

var (
	pinPathRe    = regexp.MustCompile(`^/pin/(?:[^/]+--)?([1-9][0-9]{0,23})(?:/sent)?/?$`)
	shortCodeRe  = regexp.MustCompile(`^/([A-Za-z0-9_-]{3,32})/?$`)
	pinIDRe      = regexp.MustCompile(`^[1-9][0-9]{0,23}$`)
	mediaIDRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)
	streamKeyRe  = regexp.MustCompile(`^[A-Za-z0-9._:-]{3,160}$`)
	pinterestTLD = map[string]bool{
		"com": true, "fr": true, "de": true, "ch": true, "jp": true, "cl": true,
		"ca": true, "it": true, "co.uk": true, "nz": true, "ru": true, "com.au": true,
		"at": true, "pt": true, "co.kr": true, "es": true, "com.mx": true, "dk": true,
		"ph": true, "th": true, "com.uy": true, "co": true, "nl": true, "info": true,
		"kr": true, "ie": true, "vn": true, "com.vn": true, "ec": true, "mx": true,
		"in": true, "pe": true, "co.at": true, "hu": true, "co.in": true, "co.nz": true,
		"id": true, "com.ec": true, "com.py": true, "tw": true, "be": true, "uk": true,
		"com.bo": true, "com.pe": true, "se": true, "no": true, "fi": true, "pl": true,
		"br": true, "com.br": true, "ar": true, "com.ar": true, "sg": true, "my": true,
		"hk": true,
	}
)

// Target 描述已校验的 Pinterest Pin 或 pin.it 短链目标。
type Target struct {
	PinID     string
	ShortCode string
	Canonical string
}

// IsPinterestHost 判断域名是否为受支持的 Pinterest 官方主站或地区子域。
func IsPinterestHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" {
		return false
	}
	idx := strings.Index(h, "pinterest.")
	if idx < 0 {
		return false
	}
	if idx > 0 {
		prefix := h[:idx]
		if !strings.HasSuffix(prefix, ".") {
			return false
		}
		sub := strings.TrimSuffix(prefix, ".")
		if sub == "" || strings.Contains(sub, "..") {
			return false
		}
	}
	tld := h[idx+len("pinterest."):]
	return pinterestTLD[tld]
}

// IsMediaHost 限定 Pinterest 官方图片/视频 CDN 域名白名单。
func IsMediaHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return h == "pinimg.com" || strings.HasSuffix(h, ".pinimg.com")
}

// IsCoverURL 校验封面/预览图地址是否属于安全的 Pinterest 官方 CDN HTTPS 地址。
func IsCoverURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" ||
		u.Host != u.Hostname() || u.Path == "" || u.Fragment != "" {
		return false
	}
	return IsMediaHost(u.Hostname())
}

// ParseURL 识别 Pinterest 单 Pin 链接与 pin.it 分享短链，拒绝首页、搜索页、用户主页与画板等非单 Pin 链接。
func ParseURL(raw string) (Target, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Opaque != "" || u.Port() != "" {
		return Target{}, fmt.Errorf("%w：无效的 Pinterest 链接", extractor.ErrInvalidURL)
	}
	host := strings.ToLower(u.Hostname())
	if host == "pin.it" || host == "www.pin.it" {
		m := shortCodeRe.FindStringSubmatch(u.Path)
		if m == nil {
			return Target{}, fmt.Errorf("%w：无效的 pin.it 短链接", extractor.ErrInvalidURL)
		}
		return Target{
			ShortCode: m[1],
			Canonical: "https://pin.it/" + m[1],
		}, nil
	}
	if IsPinterestHost(host) {
		m := pinPathRe.FindStringSubmatch(u.Path)
		if m == nil {
			return Target{}, fmt.Errorf("%w：仅支持具体的 Pinterest Pin 链接", extractor.ErrInvalidURL)
		}
		return Target{
			PinID:     m[1],
			Canonical: CanonicalPinURL(m[1]),
		}, nil
	}
	return Target{}, fmt.Errorf("%w：不是 Pinterest 链接", extractor.ErrInvalidURL)
}

// CanonicalPinURL 返回去除追踪参数后的标准 Pin 链接。
func CanonicalPinURL(pinID string) string {
	return "https://www.pinterest.com/pin/" + pinID + "/"
}

// CleanSource 清洗 Pinterest 链接的追踪参数与片段，保留规范资源身份。
func CleanSource(raw string) string {
	t, err := ParseURL(raw)
	if err != nil {
		return ""
	}
	return t.Canonical
}

// ValidSelection 校验媒体选择集合中的 Pin 身份、资源身份与规格键格式。
func ValidSelection(postID, mediaID, streamKey string) bool {
	if !pinIDRe.MatchString(postID) || !mediaIDRe.MatchString(mediaID) || !streamKeyRe.MatchString(streamKey) {
		return false
	}
	return strings.HasPrefix(streamKey, postID+":"+mediaID+":")
}

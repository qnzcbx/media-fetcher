package xunlei

import (
	"net/url"
	"regexp"
	"strings"
)

const SiteID = "xunlei"

// ParsedShare 描述从原始链接或中文分享文案中提取的迅雷云盘分享标识与可选提取码。
type ParsedShare struct {
	ShareID      string
	Passcode     string
	CanonicalURL string
}

var (
	xunleiShareURLRe = regexp.MustCompile(`(?i)https?://pan\.xunlei\.com/s/([A-Za-z0-9_-]{6,64})(?:[/?#][^\s\x{3000}"'<>）)】》]*)?`)
	// 仅识别明确标签引导的提取码，避免把普通正文或分享 ID 片段误判为提取码。
	xunleiPasscodeRe = regexp.MustCompile(`(?i)(?:提取码|访问码|密码)\s*[:：=]?\s*([A-Za-z0-9]{4,8})\b`)
	xunleiShareIDRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{6,64}$`)
)

// ParseShareURL 从 URL 或包含迅雷分享链接的分享文案中解析 share_id 与可选提取码。
// 明确拒绝 magnet / ed2k / thunder / torrent 等非官方公开分享协议。
func ParseShareURL(raw string) (ParsedShare, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ParsedShare{}, false
	}
	lower := strings.ToLower(trimmed)
	for _, forbidden := range []string{"magnet:", "ed2k://", "thunder://"} {
		if strings.HasPrefix(lower, forbidden) {
			return ParsedShare{}, false
		}
	}

	loc := xunleiShareURLRe.FindStringSubmatchIndex(trimmed)
	if loc == nil {
		return ParsedShare{}, false
	}
	matchedURL := strings.TrimRight(trimmed[loc[0]:loc[1]], ".,;:!?)）】》\"'")
	shareID := trimmed[loc[2]:loc[3]]
	if !xunleiShareIDRe.MatchString(shareID) {
		return ParsedShare{}, false
	}

	passcode := ""
	if parsed, err := url.Parse(matchedURL); err == nil {
		q := parsed.Query()
		for _, key := range []string{"pwd", "pass_code", "code"} {
			if v := strings.TrimSpace(q.Get(key)); v != "" && isValidPasscode(v) {
				passcode = v
				break
			}
		}
	}
	if passcode == "" {
		// 仅在 URL 之外的显式中文标签中提取密码
		withoutURL := trimmed[:loc[0]] + " " + trimmed[loc[1]:]
		if m := xunleiPasscodeRe.FindStringSubmatch(withoutURL); len(m) >= 2 && isValidPasscode(m[1]) {
			passcode = strings.TrimSpace(m[1])
		}
	}

	return ParsedShare{
		ShareID:      shareID,
		Passcode:     passcode,
		CanonicalURL: "https://pan.xunlei.com/s/" + shareID,
	}, true
}

func isValidPasscode(v string) bool {
	if len(v) < 4 || len(v) > 8 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

// CleanSource 清洗迅雷分享链接，剔除 query 中的 pwd/pass_code 与分享文案噪声，仅保留标准分享链接。
// 若不是迅雷分享链接则返回空字符串，与其余平台 CleanSource 契约一致。
func CleanSource(raw string) string {
	if parsed, ok := ParseShareURL(raw); ok {
		return parsed.CanonicalURL
	}
	return ""
}

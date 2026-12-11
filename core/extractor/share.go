package extractor

import (
	"net/url"
	"regexp"
	"strings"
)

var shareURLPattern = regexp.MustCompile(`(?:https?|at)://[^\s\p{Z}<>"'，。！？；：、【】（）《》〈〉「」『』〖〗“”‘’]+`)
var sharePasscodePattern = regexp.MustCompile(`(?i)(?:提取码|访问码|密码)\s*[:：=]?\s*([A-Za-z0-9]{4,8})(?:[^A-Za-z0-9]|$)|\bpwd\s*[:：=]\s*([A-Za-z0-9]{4,8})(?:[^A-Za-z0-9]|$)`)
var validSharePasscode = regexp.MustCompile(`^[A-Za-z0-9]{4,8}$`)

// ShareURLs 从移动端分享文案中按出现顺序取出链接。
func ShareURLs(raw string) []string {
	links := shareURLPattern.FindAllString(raw, -1)
	for i, link := range links {
		links[i] = strings.TrimRight(link, `])`)
	}
	return links
}

// FindSharedURL 为显式粘贴选择文案中第一个已支持的链接。
func (r *Registry) FindSharedURL(raw string) (Extractor, string, error) {
	candidates := ShareURLs(raw)
	if len(candidates) == 0 {
		// 仍由已注册的解析器决定是否接受非链接形式的输入。
		candidates = []string{strings.TrimSpace(raw)}
	}
	for _, candidate := range candidates {
		if ext, err := r.Find(candidate); err == nil {
			return ext, candidate, nil
		}
	}
	return nil, "", ErrInvalidURL
}

// SharePasscode 仅供已识别的网盘分享入口使用。URL 自带的提取码优先。
func SharePasscode(raw, selected string) string {
	if u, err := url.Parse(selected); err == nil {
		if code := strings.TrimSpace(u.Query().Get("pwd")); validSharePasscode.MatchString(code) {
			return code
		}
	}
	if len(ShareURLs(raw)) != 1 {
		return ""
	}
	match := sharePasscodePattern.FindStringSubmatch(raw)
	if match == nil {
		return ""
	}
	return match[1] + match[2]
}

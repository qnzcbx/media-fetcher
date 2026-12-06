package quark

import (
	"net/url"
	"regexp"
	"strings"

	"media-fetcher/core/extractor"
)

const SiteID = "quark"

var (
	linkTokenRe   = regexp.MustCompile(`https?://[^\s<>"'，。！？；【】（）]+`)
	sharePathRe   = regexp.MustCompile(`^/s/([A-Za-z0-9]{6,32})(?:/.*)?$`)
	shareIDRe     = regexp.MustCompile(`^[A-Za-z0-9]{6,32}$`)
	passcodeValRe = regexp.MustCompile(`^[A-Za-z0-9]{4}$`)
	// 仅识别明确标注的提取码/密码字段，避免将分享文案中的普通四位字符误认为提取码。
	explicitPasscodeRe = regexp.MustCompile(`(?i)(?:提取码|访问码|密码|pwd)\s*[:：=]\s*([A-Za-z0-9]{4})(?:\b|[^A-Za-z0-9]|$)`)
)

type shareTarget struct {
	shareID  string
	passcode string
	source   string
}

func isQuarkShareHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return h == "pan.quark.cn"
}

func isQuarkDownloadHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return h == "quark.cn" || strings.HasSuffix(h, ".quark.cn")
}

// ParseShareInput 解析夸克分享链接或完整分享文案，返回分享 ID 与显式提取码。
func ParseShareInput(raw string) (shareID, passcode string, err error) {
	t, err := parseShareTarget(raw)
	if err != nil {
		return "", "", err
	}
	return t.shareID, t.passcode, nil
}

func parseShareTarget(raw string) (shareTarget, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return shareTarget{}, extractor.ErrInvalidURL
	}

	link := trimmed
	if m := linkTokenRe.FindString(trimmed); m != "" {
		link = strings.TrimRight(m, `,.)]）》】`)
	}

	u, err := url.Parse(link)
	if err != nil || u.User != nil || u.Opaque != "" || u.Port() != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return shareTarget{}, extractor.ErrInvalidURL
	}
	if !isQuarkShareHost(u.Hostname()) {
		return shareTarget{}, extractor.ErrInvalidURL
	}
	m := sharePathRe.FindStringSubmatch(u.EscapedPath())
	if m == nil {
		return shareTarget{}, extractor.ErrInvalidURL
	}
	shareID := m[1]
	passcode := ""
	if qPwd := strings.TrimSpace(u.Query().Get("pwd")); passcodeValRe.MatchString(qPwd) {
		passcode = qPwd
	}
	if passcode == "" {
		if pm := explicitPasscodeRe.FindStringSubmatch(trimmed); pm != nil {
			passcode = pm[1]
		}
	}
	return shareTarget{
		shareID:  shareID,
		passcode: passcode,
		source:   "https://pan.quark.cn/s/" + shareID,
	}, nil
}

// CleanSource 清洗夸克分享链接为规范 URL（不将敏感提取码写入公开 SourceURL）。
func CleanSource(raw string) string {
	t, err := parseShareTarget(raw)
	if err != nil {
		return ""
	}
	return t.source
}

// ValidPasscode 校验夸克 4 位字母数字提取码格式。
func ValidPasscode(code string) bool {
	return passcodeValRe.MatchString(strings.TrimSpace(code))
}

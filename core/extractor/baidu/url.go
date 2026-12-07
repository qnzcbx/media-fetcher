package baidu

import (
	"net/url"
	"regexp"
	"strings"

	"media-fetcher/core/extractor"
)

const SiteID = "baidu"

var (
	linkTokenRe = regexp.MustCompile(`https?://[^\s<>"'，。！？；【】（）]+`)
	// 百度分享链接标准路径：/s/1<shortID>（API 参数 surl/shorturl 不含前导 1）
	sharePathRe   = regexp.MustCompile(`^/s/1([A-Za-z0-9_-]{6,64})(?:/.*)?$`)
	shortIDRe     = regexp.MustCompile(`^[A-Za-z0-9_-]{6,64}$`)
	passcodeValRe = regexp.MustCompile(`^[A-Za-z0-9]{4}$`)
	// 仅识别明确标注的提取码/访问码/密码字段，严禁将普通 4 位字母数字片段误认为提取码。
	explicitPasscodeRe = regexp.MustCompile(`(?i)(?:提取码|访问码|密码|pwd)\s*(?:[:：=]\s*|\s+)([A-Za-z0-9]{4})(?:\b|[^A-Za-z0-9]|$)`)
)

type shareTarget struct {
	shortID  string // 不含前导 1，对应百度 API 的 surl / shorturl
	passcode string
	source   string // 规范化后的无提取码分享链接 https://pan.baidu.com/s/1<shortID>
}

func isBaiduShareHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return h == "pan.baidu.com" || h == "yun.baidu.com"
}

func isBaiduDownloadHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, domain := range []string{"baidu.com", "baidupcs.com", "baidubce.com"} {
		if h == domain || strings.HasSuffix(h, "."+domain) {
			return true
		}
	}
	return false
}

// ParseShareInput 解析百度网盘分享链接或完整中文分享文案，返回短链 ID（不含前导 1）与显式提取码。
func ParseShareInput(raw string) (shortID, passcode string, err error) {
	t, err := parseShareTarget(raw)
	if err != nil {
		return "", "", err
	}
	return t.shortID, t.passcode, nil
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
	if !isBaiduShareHost(u.Hostname()) {
		return shareTarget{}, extractor.ErrInvalidURL
	}

	shortID := ""
	p := u.EscapedPath()
	if m := sharePathRe.FindStringSubmatch(p); m != nil {
		shortID = m[1]
	} else if p == "/share/init" {
		surl := strings.TrimSpace(u.Query().Get("surl"))
		if shortIDRe.MatchString(surl) {
			shortID = surl
		}
	}
	if shortID == "" {
		return shareTarget{}, extractor.ErrInvalidURL
	}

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
		shortID:  shortID,
		passcode: passcode,
		source:   "https://pan.baidu.com/s/1" + shortID,
	}, nil
}

// CleanSource 清洗百度网盘分享链接为规范 URL（剥离提取码查询参数，避免敏感字段持久化）。
func CleanSource(raw string) string {
	t, err := parseShareTarget(raw)
	if err != nil {
		return ""
	}
	return t.source
}

// ValidPasscode 校验百度网盘 4 位字母数字提取码格式。
func ValidPasscode(code string) bool {
	return passcodeValRe.MatchString(strings.TrimSpace(code))
}

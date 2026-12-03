package httpguard

import (
	"net/url"
	"strings"
)

// NormalizeCDN 只对已知的站点 CDN 补齐或升级 HTTPS。
func NormalizeCDN(raw string, hostAllowed func(string) bool) string {
	target, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || target.User != nil || target.Host != target.Hostname() ||
		target.Path == "" || target.Fragment != "" || !hostAllowed(strings.ToLower(target.Hostname())) {
		return ""
	}
	switch target.Scheme {
	case "", "http", "https":
		target.Scheme = "https"
	default:
		return ""
	}
	target.Host = strings.ToLower(target.Host)
	if !target.IsAbs() || target.Host == "" {
		return ""
	}
	return target.String()
}

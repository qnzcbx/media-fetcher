package bilibili

import (
	"strings"

	"media-fetcher/pkg/httpguard"
)

func CoverHost(host string) bool {
	return strings.HasSuffix(host, ".hdslb.com") || strings.HasSuffix(host, ".biliimg.com")
}

func NormalizeCover(raw string) string {
	return httpguard.NormalizeCDN(raw, CoverHost)
}

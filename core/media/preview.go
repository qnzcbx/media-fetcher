package media

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/bilibili"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/fanqie"
	"media-fetcher/core/extractor/instagram"
	"media-fetcher/core/extractor/jjwxc"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/extractor/pinterest"
	"media-fetcher/core/extractor/qidian"
	"media-fetcher/core/extractor/qqreader"
	"media-fetcher/core/extractor/threads"
	"media-fetcher/core/extractor/twitter"
	"media-fetcher/core/extractor/xiaohongshu"
	"media-fetcher/pkg/httpguard"
)

func previewHost(site, host string) bool {
	host = strings.ToLower(host)
	subdomain := func(domain string) bool {
		return strings.HasSuffix(host, "."+domain)
	}
	switch site {
	case "bilibili":
		return bilibili.CoverHost(host)
	case "youtube":
		return subdomain("ytimg.com") || host == "img.youtube.com"
	case "twitter":
		return host == "pbs.twimg.com"
	case fanqie.SiteID:
		return fanqie.CoverHost(host)
	case jjwxc.SiteID:
		return jjwxc.CoverHost(host)
	case qidian.SiteID:
		return qidian.CoverHost(host)
	case qqreader.SiteID:
		return qqreader.CoverHost(host)
	}
	return false
}

func PreviewAllowed(site, raw string) bool {
	return PreviewURL(site, raw) != ""
}

func PreviewURL(site, raw string) string {
	switch site {
	case "bilibili":
		return bilibili.NormalizeCover(raw)
	case lofter.SiteID:
		return lofter.ImageURL(raw)
	case fanqie.SiteID:
		return fanqie.NormalizeCover(raw)
	case jjwxc.SiteID:
		return jjwxc.NormalizeCover(raw)
	case qidian.SiteID:
		return qidian.NormalizeCover(raw)
	case qqreader.SiteID:
		return qqreader.NormalizeCover(raw)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" ||
		u.Host != u.Hostname() || u.Path == "" || u.Fragment != "" {
		return ""
	}
	ok := false
	switch site {
	case bluesky.SiteID:
		ok = bluesky.IsCoverURL(raw)
	case instagram.SiteID:
		ok = instagram.IsMediaURL(raw)
	case threads.SiteID:
		ok = threads.IsCoverURL(raw)
	case pinterest.SiteID:
		ok = pinterest.IsCoverURL(raw)
	case "twitter":
		ok = twitter.IsCoverURL(raw)
	case xiaohongshu.SiteID:
		ok = xiaohongshu.IsCoverURL(raw)
	default:
		ok = previewHost(site, u.Hostname())
	}
	if ok {
		return raw
	}
	return ""
}

func PreviewClient(site, raw string, creds *auth.CredentialService) *http.Client {
	var client *http.Client
	switch site {
	case bluesky.SiteID:
		client = bluesky.PreviewClient()
	case instagram.SiteID:
		client = instagram.MediaClient(10 * time.Second)
	case threads.SiteID:
		client = threads.PreviewClient()
	case pinterest.SiteID:
		client = pinterest.PreviewClient()
	case xiaohongshu.SiteID:
		client = xiaohongshu.PreviewClient()
	case lofter.SiteID:
		client = lofter.ImageClient(raw, creds.GetAnonymousClient(site))
	default:
		base := creds.GetAnonymousClient(site).Transport.(*http.Transport)
		direct := httpguard.NewTransport(func(host string) bool { return previewHost(site, host) })
		client = &http.Client{Timeout: 10 * time.Second, Transport: httpguard.WithProxy(direct, base)}
	}
	platformRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || PreviewURL(site, req.URL.String()) != req.URL.String() {
			return extractor.ErrAPIDenied
		}
		if platformRedirect != nil {
			if err := platformRedirect(req, via); err != nil {
				return err
			}
		}
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		return nil
	}
	return client
}

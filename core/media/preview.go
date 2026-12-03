package media

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/instagram"
	"media-fetcher/core/extractor/twitter"
	"media-fetcher/pkg/httpguard"
)

func previewHost(site, host string) bool {
	host = strings.ToLower(host)
	subdomain := func(domain string) bool {
		return strings.HasSuffix(host, "."+domain)
	}
	switch site {
	case "bilibili":
		return subdomain("hdslb.com") || subdomain("biliimg.com")
	case "lofter":
		return subdomain("lf127.net") || strings.HasPrefix(host, "imglf") && (subdomain("127.net") || subdomain("126.net"))
	case "youtube":
		return subdomain("ytimg.com") || host == "img.youtube.com"
	case "twitter":
		return host == "pbs.twimg.com"
	}
	return false
}

func PreviewAllowed(site, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" ||
		u.Host != u.Hostname() || u.Path == "" || u.Fragment != "" {
		return false
	}
	switch site {
	case bluesky.SiteID:
		return bluesky.IsCoverURL(raw)
	case instagram.SiteID:
		return instagram.IsMediaURL(raw)
	case "twitter":
		return twitter.IsCoverURL(raw)
	default:
		return previewHost(site, u.Hostname())
	}
}

func PreviewClient(site string, creds *auth.CredentialService) *http.Client {
	var client *http.Client
	switch site {
	case bluesky.SiteID:
		client = bluesky.PreviewClient()
	case instagram.SiteID:
		client = instagram.MediaClient(10 * time.Second)
	default:
		base := creds.GetAnonymousClient(site).Transport.(*http.Transport)
		direct := httpguard.NewTransport(func(host string) bool { return previewHost(site, host) })
		client = &http.Client{Timeout: 10 * time.Second, Transport: httpguard.WithProxy(direct, base)}
	}
	platformRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !PreviewAllowed(site, req.URL.String()) {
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

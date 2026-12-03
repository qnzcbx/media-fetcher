package tiktok

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const maxPage = 8 << 20
const SiteID = "tiktok"

var (
	postPath  = regexp.MustCompile(`^/@[A-Za-z0-9_.-]{0,64}/(video|photo)/([1-9][0-9]{0,19})/?$`)
	shortPath = regexp.MustCompile(`^/[A-Za-z0-9]{4,24}/?$`)
	postID    = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	shareLink = regexp.MustCompile(`https://[^\s<>"'，。！？；【】（）]+`)
)

type target struct{ address, id, kind string }

func httpsURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || !strings.EqualFold(u.Host, u.Hostname()) {
		return nil
	}
	return u
}

func parseTarget(raw string) (target, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "https://") || strings.ContainsAny(raw, " \t\r\n") {
		raw = strings.TrimRight(shareLink.FindString(raw), ",.)]）】")
	}
	u := httpsURL(raw)
	if u == nil {
		return target{}, extractor.ErrInvalidURL
	}
	host := strings.ToLower(u.Hostname())
	path := u.EscapedPath()
	switch host {
	case "www.tiktok.com", "tiktok.com":
		if m := postPath.FindStringSubmatch(path); m != nil {
			return target{address: "https://www.tiktok.com" + strings.TrimSuffix(path, "/"), id: m[2], kind: m[1]}, nil
		}
		if suffix, ok := strings.CutPrefix(path, "/t"); ok && shortPath.MatchString(suffix) {
			return target{address: "https://www.tiktok.com" + strings.TrimSuffix(path, "/") + "/"}, nil
		}
	case "vm.tiktok.com", "vt.tiktok.com":
		if shortPath.MatchString(path) {
			return target{address: "https://" + host + strings.TrimSuffix(path, "/") + "/"}, nil
		}
	}
	return target{}, extractor.ErrInvalidURL
}

func CleanSource(raw string) string {
	t, _ := parseTarget(raw)
	return t.address
}

func mediaHost(host string) bool {
	host = strings.ToLower(host)
	for _, suffix := range []string{".tiktokcdn.com", ".tiktokcdn-us.com", ".tiktokcdn-eu.com"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	// 实测播放地址使用 v16-webapp-prime.us.tiktok.com。
	return strings.HasPrefix(host, "v") && strings.Contains(host, "-webapp-") && strings.HasSuffix(host, ".tiktok.com")
}

func mediaURL(raw string) bool {
	u := httpsURL(raw)
	return u != nil && mediaHost(u.Hostname()) && u.Path != "" && u.Fragment == ""
}

func pageClient(start target, jar http.CookieJar) *http.Client {
	transport := httpguard.NewTransport(func(h string) bool {
		switch strings.ToLower(h) {
		case "www.tiktok.com", "tiktok.com", "vm.tiktok.com", "vt.tiktok.com":
			return true
		}
		return false
	})
	transport.DisableCompression = false
	return &http.Client{Transport: transport, Jar: jar, Timeout: 18 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		next, err := parseTarget(req.URL.String())
		if strings.HasPrefix(req.URL.Path, "/login") || strings.HasPrefix(req.URL.Path, "/captcha") {
			return fmt.Errorf("%w：TikTok 要求登录或访问验证", extractor.ErrAPIDenied)
		}
		if err != nil || len(via) >= 4 {
			if req.URL.Scheme == "https" && req.URL.Host == "www.tiktok.com" && req.URL.Path == "/" && start.id == "" {
				return fmt.Errorf("%w：短链接仅跳转到 TikTok 首页", extractor.ErrResourceExpired)
			}
			return fmt.Errorf("%w：TikTok 跳转超出单帖范围", extractor.ErrAPIDenied)
		}
		// 短链一旦解析到帖子，后续跳转也必须保持该帖子身份。
		for _, prev := range via {
			t, _ := parseTarget(prev.URL.String())
			if t.id != "" && t.id != next.id {
				return fmt.Errorf("%w：TikTok 跳转改变了帖子身份", extractor.ErrAPIDenied)
			}
		}
		req.URL.RawQuery, req.URL.Fragment = "", ""
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		return nil
	}}
}

func fetchPage(ctx context.Context, start target, jar http.CookieJar) ([]byte, target, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, start.address, nil)
	if err != nil {
		return nil, target{}, extractor.ErrInvalidURL
	}
	downloader.ApplySafeHeaders(req, nil, "", "")
	req.Header.Set("Accept", "text/html")
	client := pageClient(start, jar)
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return nil, target{}, networkError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, target{}, statusError(resp.StatusCode)
	}
	final, err := parseTarget(resp.Request.URL.String())
	if err != nil || final.id == "" {
		return nil, target{}, fmt.Errorf("%w：短链接没有定位到帖子", extractor.ErrResourceExpired)
	}
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if typ != "text/html" {
		return nil, target{}, extractor.ErrUnsupportedMedia
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, maxPage+1))
	if err != nil {
		return nil, target{}, networkError(ctx, err)
	}
	if len(page) > maxPage {
		return nil, target{}, fmt.Errorf("%w：TikTok 页面超出大小限制", extractor.ErrUnsupportedMedia)
	}
	return page, final, nil
}

func statusError(code int) error {
	kind := extractor.ErrAPIDenied
	if code == http.StatusTooManyRequests {
		return fmt.Errorf("%w：TikTok 请求过于频繁（HTTP 429）", kind)
	}
	switch {
	case code == 404 || code == 410:
		kind = extractor.ErrResourceExpired
	case code >= 500:
		kind = extractor.ErrNetworkFailed
	}
	return fmt.Errorf("%w（HTTP %d）", kind, code)
}

func networkError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, known := range []error{extractor.ErrAPIDenied, extractor.ErrResourceExpired} {
		if errors.Is(err, known) {
			// net/http 的外层错误可能包含完整的签名地址。
			var wrapped *url.Error
			if errors.As(err, &wrapped) {
				return wrapped.Err
			}
			return known
		}
	}
	if errors.Is(err, httpguard.ErrNonPublicHost) {
		return extractor.ErrAPIDenied
	}
	return fmt.Errorf("%w：TikTok 请求未完成", extractor.ErrNetworkFailed)
}

type addressList struct {
	URLs []string `json:"UrlList"`
}

type imageEntry struct {
	Width  int         `json:"imageWidth"`
	Height int         `json:"imageHeight"`
	Image  addressList `json:"imageURL"`
}

type post struct {
	ID      json.Number `json:"id"`
	Caption string      `json:"desc"`
	Author  struct {
		Handle  string `json:"uniqueId"`
		Private bool   `json:"privateAccount"`
	}
	Private    bool `json:"privateItem"`
	Friends    bool `json:"forFriend"`
	Secret     bool
	Prohibited bool `json:"isProhibited"`
	TakenDown  int  `json:"takeDown"`
	Video      struct {
		Cover, PlayAddr, DownloadAddr string
		BitrateInfo                   []struct {
			Format   string
			PlayAddr addressList
		}
	}
	ImagePost *struct{ Images []imageEntry }
}

type detail struct {
	Status *int `json:"statusCode"`
	Info   struct {
		Post *post `json:"itemStruct"`
	} `json:"itemInfo"`
}

type pageData struct {
	Post      *post
	Structure string
	Canonical string
}

func parsePage(raw []byte, id string) (pageData, error) {
	var hydration struct {
		Scope map[string]json.RawMessage `json:"__DEFAULT_SCOPE__"`
	}
	var sigi struct{ ItemModule map[string]*post }
	z := html.NewTokenizer(bytes.NewReader(raw))
	z.SetMaxBuf(maxPage)
	var script string
	for token := z.Next(); token != html.ErrorToken; token = z.Next() {
		switch token {
		case html.StartTagToken:
			tag := z.Token()
			for _, a := range tag.Attr {
				if a.Key == "id" && (a.Val == "captcha-verify-container" || a.Val == "captcha_container") {
					return pageData{}, fmt.Errorf("%w：TikTok 请求访问验证", extractor.ErrAPIDenied)
				}
				if tag.Data == "script" && a.Key == "id" {
					script = a.Val
				}
			}
		case html.TextToken:
			switch script {
			case "__UNIVERSAL_DATA_FOR_REHYDRATION__":
				if err := json.Unmarshal(z.Raw(), &hydration); err != nil {
					return pageData{}, fmt.Errorf("%w：TikTok 水合数据无效", extractor.ErrUnsupportedMedia)
				}
			case "SIGI_STATE", "sigi-persisted-data":
				_ = json.Unmarshal(z.Raw(), &sigi)
			}
		case html.EndTagToken:
			script = ""
		}
	}
	for _, key := range []string{"webapp.video-detail", "webapp.photo-detail"} {
		if payload := hydration.Scope[key]; len(payload) != 0 {
			var d detail
			if json.Unmarshal(payload, &d) != nil || d.Status == nil {
				return pageData{}, fmt.Errorf("%w：TikTok 帖子数据无效", extractor.ErrUnsupportedMedia)
			}
			if *d.Status != 0 {
				kind := extractor.ErrAPIDenied
				if *d.Status == 10221 {
					kind = extractor.ErrResourceExpired
				}
				return pageData{}, fmt.Errorf("%w：当前环境无法访问目标帖子（TikTok 状态 %d）", kind, *d.Status)
			}
			return checkedPage(d.Info.Post, id, "__UNIVERSAL_DATA_FOR_REHYDRATION__")
		}
	}
	if p := sigi.ItemModule[id]; p != nil {
		return checkedPage(p, id, "SIGI_STATE")
	}
	var seo struct{ Canonical string }
	if json.Unmarshal(hydration.Scope["seo.abtest"], &seo) == nil {
		return pageData{Canonical: seo.Canonical}, nil
	}
	return pageData{}, nil
}

func checkedPage(p *post, id, structure string) (pageData, error) {
	if p == nil || string(p.ID) != id || p.Author.Handle == "" {
		return pageData{}, fmt.Errorf("%w：TikTok 响应与目标帖子不符", extractor.ErrUnsupportedMedia)
	}
	if p.Private || p.Friends || p.Secret || p.Prohibited || p.TakenDown != 0 || p.Author.Private {
		return pageData{}, fmt.Errorf("%w：TikTok 帖子未向公众开放", extractor.ErrAPIDenied)
	}
	return pageData{Post: p, Structure: structure}, nil
}

func extract(ctx context.Context, start target, jar http.CookieJar) (pageData, target, error) {
	raw, current, err := fetchPage(ctx, start, jar)
	if err != nil {
		return pageData{}, target{}, err
	}
	page, err := parsePage(raw, current.id)
	if err != nil || page.Post != nil {
		return page, current, err
	}
	alias, ok := photoAlias(current, page.Canonical)
	if ok {
		raw, _, err = fetchPage(ctx, alias, jar)
		if err != nil {
			return pageData{}, target{}, err
		}
		page, err = parsePage(raw, current.id)
		if err != nil {
			return pageData{}, current, err
		}
		if page.Post != nil && page.Post.ImagePost != nil {
			return page, current, nil
		}
	}
	return pageData{}, current, fmt.Errorf("%w：TikTok 页面缺少目标帖子的公开媒体数据", extractor.ErrUnsupportedMedia)
}

func photoAlias(current target, canonical string) (target, bool) {
	if strings.HasPrefix(canonical, "/@") {
		canonical = "https://www.tiktok.com" + canonical
	}
	next, err := parseTarget(canonical)
	if current.kind != "photo" || err != nil || next.id != current.id {
		return target{}, false
	}
	// 公开图片页的 SEO 标识仍指向同一帖子，视频详情路由可能为它提供图集数据。
	if next.kind == "photo" {
		next.address = strings.Replace(next.address, "/photo/", "/video/", 1)
		next.kind = "video"
	}
	return next, true
}

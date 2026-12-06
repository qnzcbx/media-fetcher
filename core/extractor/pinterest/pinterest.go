package pinterest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const (
	defaultUserAgent   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	maxAPIResponseSize = 4 << 20
	maxImageBytes      = 64 << 20
	maxVideoBytes      = 512 << 20
	maxShortHops       = 6
)

var (
	errInvalidRedirect = errors.New("Pinterest 跳转到了不受信任的地址")
	errNotFound        = errors.New("Pinterest Pin 不存在或已删除")
)

// Extractor 实现 Pinterest 公开 Pin 的原生解析。
type Extractor struct {
	apiClient   *http.Client
	shortClient *http.Client
	mediaClient *http.Client
	apiOrigin   string
	shortOrigin string
}

func defaultBaseTransport() *http.Transport {
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		return base
	}
	return &http.Transport{Proxy: http.ProxyFromEnvironment}
}

// New 创建默认的匿名 Pinterest 原生解析器。
func New() *Extractor {
	base := defaultBaseTransport()
	apiTransport := httpguard.WithProxy(httpguard.NewTransport(isAllowedAPIHost), base)
	shortTransport := httpguard.WithProxy(httpguard.NewTransport(isAllowedRedirectHost), base)
	mediaTransport := httpguard.WithProxy(httpguard.NewTransport(IsMediaHost), base)

	return &Extractor{
		apiClient: &http.Client{
			Timeout:   20 * time.Second,
			Transport: apiTransport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 || req.URL.Scheme != "https" || !isAllowedAPIHost(req.URL.Hostname()) {
					return errInvalidRedirect
				}
				req.Header.Del("Cookie")
				req.Header.Del("Authorization")
				return nil
			},
		},
		shortClient: &http.Client{
			Timeout:   15 * time.Second,
			Transport: shortTransport,
			// 手动跟踪短链跳转以逐跳校验目标主机并提取最终 Pin ID。
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		mediaClient: &http.Client{
			Timeout:   15 * time.Second,
			Transport: mediaTransport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 || !IsCoverURL(req.URL.String()) {
					return errInvalidRedirect
				}
				req.Header.Del("Cookie")
				req.Header.Del("Authorization")
				return nil
			},
		},
		apiOrigin:   "https://www.pinterest.com",
		shortOrigin: "https://api.pinterest.com",
	}
}

func (*Extractor) SiteID() string { return SiteID }
func (*Extractor) Match(raw string) bool {
	_, err := ParseURL(raw)
	return err == nil
}

func isAllowedAPIHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return h == "www.pinterest.com" || h == "api.pinterest.com" || IsPinterestHost(h)
}

func isAllowedRedirectHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return h == "pin.it" || h == "www.pin.it" || isAllowedAPIHost(h)
}

// PreviewClient 返回仅允许 Pinterest 官方图片 CDN 的匿名预览客户端。
func PreviewClient() *http.Client {
	transport := httpguard.WithProxy(httpguard.NewTransport(IsMediaHost), defaultBaseTransport())
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !IsCoverURL(req.URL.String()) {
				return extractor.ErrAPIDenied
			}
			req.Header.Del("Cookie")
			req.Header.Del("Authorization")
			return nil
		},
	}
}

// DownloadClient 返回仅允许 Pinterest 官方图片/视频 CDN 的无超时流式下载客户端。
func DownloadClient() *http.Client {
	transport := httpguard.WithProxy(httpguard.NewTransport(IsMediaHost), defaultBaseTransport())
	return &http.Client{
		Timeout:   0,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !IsCoverURL(req.URL.String()) {
				return extractor.ErrAPIDenied
			}
			req.Header.Del("Cookie")
			req.Header.Del("Authorization")
			return nil
		},
	}
}

// DownloadLimit 返回单资源下载大小上限，优先使用解析阶段已核实的真实长度。
func DownloadLimit(stream extractor.VideoStream) int64 {
	if stream.Size > 0 {
		return stream.Size
	}
	if stream.Container == "mp4" {
		return maxVideoBytes
	}
	return maxImageBytes
}

// Extract 解析公开 Pinterest Pin（含 pin.it 短链），返回统一 MediaItems 资源集合。
func (e *Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opt.RequireAuth || opt.AccountID != "" {
		return nil, fmt.Errorf("%w：Pinterest 仅支持匿名访问公开内容", extractor.ErrAPIDenied)
	}
	target, err := ParseURL(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	pinID := target.PinID
	if pinID == "" && target.ShortCode != "" {
		pinID, err = e.resolveShortLink(ctx, target.ShortCode)
		if err != nil {
			return nil, err
		}
	}
	canonical := CanonicalPinURL(pinID)

	pin, err := e.fetchPin(ctx, pinID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(pin.ID) != "" && strings.TrimSpace(pin.ID) != pinID {
		return nil, fmt.Errorf("%w：返回的 Pin 身份与目标不一致", extractor.ErrResourceExpired)
	}

	return e.buildMediaInfo(ctx, pinID, canonical, pin)
}

func (e *Extractor) resolveShortLink(ctx context.Context, code string) (string, error) {
	cur := strings.TrimRight(e.shortOrigin, "/") + "/url_shortener/" + code + "/redirect/"
	for hop := 0; hop < maxShortHops; hop++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cur, nil)
		if err != nil {
			return "", fmt.Errorf("%w：构造短链请求失败", extractor.ErrInvalidURL)
		}
		req.Header.Set("User-Agent", defaultUserAgent)
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")

		resp, err := e.shortClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("%w：解析 pin.it 短链接失败（%v）", extractor.ErrNetworkFailed, err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()

		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			return "", &extractor.RateLimitError{
				StatusCode: resp.StatusCode,
				RetryAfter: extractor.ParseRetryAfter(resp.Header.Get("Retry-After"), 5*time.Second),
				Message:    fmt.Sprintf("Pinterest 短链服务限频（HTTP %d）", resp.StatusCode),
			}
		}
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
			return "", fmt.Errorf("%w：该 pin.it 短链接无效或已过期", extractor.ErrResourceExpired)
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			if loc == "" {
				return "", fmt.Errorf("%w：短链接缺少有效跳转目标", extractor.ErrResourceExpired)
			}
			baseU, _ := url.Parse(cur)
			nextU, perr := baseU.Parse(loc)
			if perr != nil || (nextU.Scheme != "https" && nextU.Scheme != "http") || nextU.User != nil || nextU.Port() != "" {
				return "", fmt.Errorf("%w：短链接跳转地址无效", extractor.ErrAPIDenied)
			}
			if !isAllowedRedirectHost(nextU.Hostname()) {
				return "", fmt.Errorf("%w：短链接跳转到非 Pinterest 域名", extractor.ErrAPIDenied)
			}
			if parsed, err := ParseURL(nextU.String()); err == nil && parsed.PinID != "" {
				return parsed.PinID, nil
			}
			// 跳转到登录页、首页或画板而非具体 Pin 时停止继续跟随。
			if IsPinterestHost(nextU.Hostname()) && !strings.HasPrefix(nextU.Path, "/url_shortener/") {
				if strings.HasPrefix(nextU.Path, "/login") {
					return "", fmt.Errorf("%w：该 Pinterest 短链接指向需要登录的资源", extractor.ErrAPIDenied)
				}
				return "", fmt.Errorf("%w：该 pin.it 短链接指向的不是单个公开 Pin（可能为画板或已失效）", extractor.ErrUnsupportedMedia)
			}
			cur = nextU.String()
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return "", fmt.Errorf("%w：Pinterest 短链服务拒绝访问（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
		}
		return "", fmt.Errorf("%w：短链接未返回有效跳转（HTTP %d）", extractor.ErrResourceExpired, resp.StatusCode)
	}
	return "", fmt.Errorf("%w：pin.it 短链接跳转次数超过上限", extractor.ErrAPIDenied)
}

type pinResourceEnvelope struct {
	ResourceResponse struct {
		Status  string          `json:"status"`
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Error   *pinAPIError    `json:"error"`
		Data    json.RawMessage `json:"data"`
	} `json:"resource_response"`
}

type pinAPIError struct {
	Status     string `json:"status"`
	HTTPStatus int    `json:"http_status"`
	Code       int    `json:"code"`
	Message    string `json:"message"`
}

type pinData struct {
	ID                 string                  `json:"id"`
	Title              string                  `json:"title"`
	GridTitle          string                  `json:"grid_title"`
	SEOTitle           string                  `json:"seo_title"`
	Description        string                  `json:"description"`
	CloseupDescription string                  `json:"closeup_unified_description"`
	Domain             string                  `json:"domain"`
	IsVideo            bool                    `json:"is_video"`
	Pinner             *pinUser                `json:"pinner"`
	CloseupAttribution *pinUser                `json:"closeup_attribution"`
	Images             map[string]pinImageSpec `json:"images"`
	Videos             *pinVideoGroup          `json:"videos"`
	StoryPinData       *pinStoryData           `json:"story_pin_data"`
	CarouselData       *pinCarouselData        `json:"carousel_data"`
	Embed              *pinEmbed               `json:"embed"`
}

type pinUser struct {
	Username string `json:"username"`
	FullName string `json:"full_name"`
}

type pinImageSpec struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type pinVideoGroup struct {
	ID        string                  `json:"id"`
	VideoList map[string]pinVideoSpec `json:"video_list"`
}

type pinVideoSpec struct {
	URL       string  `json:"url"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Duration  float64 `json:"duration"`
	Thumbnail string  `json:"thumbnail"`
}

type pinStoryData struct {
	ID        string         `json:"id"`
	PageCount int            `json:"page_count"`
	IsDeleted bool           `json:"is_deleted"`
	Pages     []pinStoryPage `json:"pages"`
}

type pinStoryPage struct {
	ID             string          `json:"id"`
	ImageSignature string          `json:"image_signature"`
	Image          *pinImageHolder `json:"image"`
	ImageAdjusted  *pinImageHolder `json:"image_adjusted"`
	Video          *pinVideoGroup  `json:"video"`
	Blocks         []pinStoryBlock `json:"blocks"`
}

type pinStoryBlock struct {
	ID             string          `json:"id"`
	Type           string          `json:"type"`
	ImageSignature string          `json:"image_signature"`
	Image          *pinImageHolder `json:"image"`
	Video          *pinVideoGroup  `json:"video"`
}

type pinImageHolder struct {
	Images map[string]pinImageSpec `json:"images"`
}

type pinCarouselData struct {
	ID            string            `json:"id"`
	CarouselSlots []pinCarouselSlot `json:"carousel_slots"`
}

type pinCarouselSlot struct {
	ID      string                  `json:"id"`
	Title   string                  `json:"title"`
	Details string                  `json:"details"`
	Images  map[string]pinImageSpec `json:"images"`
}

type pinEmbed struct {
	Type string `json:"type"`
	Src  string `json:"src"`
}

func (e *Extractor) fetchPin(ctx context.Context, pinID string) (pinData, error) {
	optionsJSON, err := json.Marshal(map[string]any{
		"options": map[string]any{
			"id":            pinID,
			"field_set_key": "unauth_react_main_pin",
		},
	})
	if err != nil {
		return pinData{}, err
	}
	q := url.Values{}
	q.Set("source_url", "/pin/"+pinID+"/")
	q.Set("data", string(optionsJSON))
	endpoint := strings.TrimRight(e.apiOrigin, "/") + "/resource/PinResource/get/?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return pinData{}, fmt.Errorf("%w：构造 Pinterest 请求失败", extractor.ErrInvalidURL)
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/json, text/javascript, */*, q=0.01")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("X-Pinterest-PWS-Handler", "www/pin/[id].js")
	req.Header.Set("Referer", "https://www.pinterest.com/")

	resp, err := e.apiClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return pinData{}, ctx.Err()
		}
		if errors.Is(err, errInvalidRedirect) {
			return pinData{}, fmt.Errorf("%w：Pinterest 页面跳转到受限区域", extractor.ErrAPIDenied)
		}
		return pinData{}, fmt.Errorf("%w：请求 Pinterest 失败（%v）", extractor.ErrNetworkFailed, err)
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseSize+1))
	if readErr != nil {
		if ctx.Err() != nil {
			return pinData{}, ctx.Err()
		}
		return pinData{}, fmt.Errorf("%w：读取 Pinterest 响应失败", extractor.ErrNetworkFailed)
	}
	if len(raw) > maxAPIResponseSize {
		return pinData{}, fmt.Errorf("%w：Pinterest 响应体积超出上限", extractor.ErrAPIDenied)
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return pinData{}, &extractor.RateLimitError{
			StatusCode: resp.StatusCode,
			RetryAfter: extractor.ParseRetryAfter(resp.Header.Get("Retry-After"), 5*time.Second),
			Message:    fmt.Sprintf("Pinterest 请求限频（HTTP %d）", resp.StatusCode),
		}
	}
	if resp.StatusCode >= 500 {
		return pinData{}, fmt.Errorf("%w：Pinterest 服务暂时不可用（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}

	var env pinResourceEnvelope
	if json.Unmarshal(raw, &env) != nil {
		if resp.StatusCode == http.StatusNotFound {
			return pinData{}, fmt.Errorf("%w：%v", extractor.ErrResourceExpired, errNotFound)
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return pinData{}, fmt.Errorf("%w：该 Pinterest 资源需要登录或触发访问限制（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
		}
		return pinData{}, fmt.Errorf("%w：无法解析 Pinterest 返回数据（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}

	if env.ResourceResponse.Error != nil {
		apiErr := env.ResourceResponse.Error
		if resp.StatusCode == http.StatusNotFound || apiErr.HTTPStatus == http.StatusNotFound || apiErr.Code == 50 {
			return pinData{}, fmt.Errorf("%w：%v", extractor.ErrResourceExpired, errNotFound)
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
			apiErr.HTTPStatus == http.StatusUnauthorized || apiErr.HTTPStatus == http.StatusForbidden {
			return pinData{}, fmt.Errorf("%w：该 Pinterest 资源为私密内容或需要登录访问", extractor.ErrAPIDenied)
		}
		return pinData{}, fmt.Errorf("%w：Pinterest 接口拒绝访问（code=%d %s）", extractor.ErrAPIDenied, apiErr.Code, strings.TrimSpace(apiErr.Message))
	}

	if resp.StatusCode == http.StatusNotFound {
		return pinData{}, fmt.Errorf("%w：%v", extractor.ErrResourceExpired, errNotFound)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return pinData{}, fmt.Errorf("%w：该 Pinterest 资源为私密内容或需要登录访问", extractor.ErrAPIDenied)
	}
	if resp.StatusCode != http.StatusOK {
		return pinData{}, fmt.Errorf("%w：Pinterest 接口返回 HTTP %d", extractor.ErrAPIDenied, resp.StatusCode)
	}

	trimmed := bytes.TrimSpace(env.ResourceResponse.Data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return pinData{}, fmt.Errorf("%w：%v", extractor.ErrResourceExpired, errNotFound)
	}
	var data pinData
	if err := json.Unmarshal(trimmed, &data); err != nil {
		return pinData{}, fmt.Errorf("%w：解析 Pinterest Pin 元数据失败", extractor.ErrAPIDenied)
	}
	return data, nil
}

type probedMedia struct {
	contentType string
	size        int64
}

func (e *Extractor) headMedia(ctx context.Context, rawURL string) (probedMedia, error) {
	if !IsCoverURL(rawURL) {
		return probedMedia{}, fmt.Errorf("%w：不受信任的 Pinterest 媒体地址", extractor.ErrAPIDenied)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return probedMedia{}, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	resp, err := e.mediaClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return probedMedia{}, ctx.Err()
		}
		return probedMedia{}, fmt.Errorf("%w：探测 Pinterest 媒体规格失败", extractor.ErrNetworkFailed)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return probedMedia{}, &extractor.RateLimitError{
			StatusCode: resp.StatusCode,
			RetryAfter: extractor.ParseRetryAfter(resp.Header.Get("Retry-After"), 3*time.Second),
		}
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return probedMedia{}, extractor.ErrResourceExpired
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return probedMedia{}, fmt.Errorf("%w：媒体 CDN 返回 HTTP %d", extractor.ErrAPIDenied, resp.StatusCode)
	}
	ct := ""
	if rawCT := resp.Header.Get("Content-Type"); rawCT != "" {
		if parsed, _, perr := mime.ParseMediaType(rawCT); perr == nil {
			ct = strings.ToLower(parsed)
		}
	}
	return probedMedia{
		contentType: ct,
		size:        max(int64(0), resp.ContentLength),
	}, nil
}

func (e *Extractor) buildMediaInfo(ctx context.Context, pinID, canonical string, pin pinData) (*extractor.MediaInfo, error) {
	title := pickTitle(pin, pinID)
	author := pickAuthor(pin)
	pinPreview := pickPreviewURL(pin.Images)

	var (
		items       []extractor.MediaItem
		unavailable int
		firstErr    error
	)
	recordErr := func(err error) {
		if firstErr == nil && err != nil {
			firstErr = err
		}
	}

	switch {
	case pin.StoryPinData != nil && len(pin.StoryPinData.Pages) > 0:
		if pin.StoryPinData.IsDeleted {
			return nil, fmt.Errorf("%w：%v", extractor.ErrResourceExpired, errNotFound)
		}
		items, unavailable, firstErr = e.extractStoryPin(ctx, pinID, canonical, title, pin, pinPreview)

	case pin.CarouselData != nil && len(pin.CarouselData.CarouselSlots) > 0:
		items, unavailable, firstErr = e.extractCarouselPin(ctx, pinID, canonical, title, pin.CarouselData.CarouselSlots)

	case pin.Videos != nil && len(pin.Videos.VideoList) > 0:
		item, err := e.buildVideoItem(ctx, pinID, "video", 1, title, canonical, pin.Videos.VideoList, pinPreview)
		if err != nil {
			unavailable = 1
			recordErr(err)
		} else {
			items = append(items, item)
		}

	case len(pin.Images) > 0:
		item, err := e.buildImageItem(ctx, pinID, "image", 1, title, canonical, pin.Images, true)
		if err != nil {
			unavailable = 1
			recordErr(err)
		} else {
			items = append(items, item)
		}

	default:
		return nil, fmt.Errorf("%w：该 Pinterest Pin 未包含可下载的图片或视频资源", extractor.ErrUnsupportedMedia)
	}

	if len(items) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("%w：该 Pinterest Pin 没有可下载的媒体规格", extractor.ErrUnsupportedMedia)
	}
	if len(items) > 1 {
		for i := range items {
			items[i].Index = i + 1
			items[i].Title = fmt.Sprintf("%s %02d", title, i+1)
		}
	}

	info := &extractor.MediaInfo{
		ID:               pinID,
		SiteID:           SiteID,
		Title:            title,
		Author:           author,
		CoverURL:         items[0].CoverURL,
		Type:             items[0].Type,
		SourceURL:        canonical,
		IsAnonymous:      true,
		MediaItems:       items,
		UnavailableMedia: unavailable,
	}
	return info, nil
}

const maxMediaItems = 32

func (e *Extractor) extractStoryPin(ctx context.Context, pinID, canonical, title string, pin pinData, pinPreview string) ([]extractor.MediaItem, int, error) {
	story := pin.StoryPinData
	var (
		items       []extractor.MediaItem
		unavailable int
		firstErr    error
		seenIDs     = map[string]bool{}
	)
	singlePage := len(story.Pages) == 1
	seq := 0
	for pIdx, pg := range story.Pages {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		pageID := sanitizeMediaID(pg.ID, fmt.Sprintf("p%d", pIdx+1))
		mediaBlocksInPage := 0
		for _, blk := range pg.Blocks {
			if isStoryVideoBlock(blk) || isStoryImageBlock(blk) {
				mediaBlocksInPage++
			}
		}

		// 若页面有直接视频或图片块，按块顺序提取；跳过段落文本和贴纸块。
		foundBlockMedia := false
		for bIdx, blk := range pg.Blocks {
			switch {
			case isStoryVideoBlock(blk):
				foundBlockMedia = true
				if len(items) >= maxMediaItems {
					unavailable++
					continue
				}
				seq++
				itemID := uniqueMediaID(seenIDs, fmt.Sprintf("v-%s-%d", pageID, bIdx+1))
				cover := pickPreviewURL(pageImages(pg, blk))
				if cover == "" {
					cover = pinPreview
				}
				item, err := e.buildVideoItem(ctx, pinID, itemID, seq, title, canonical, blk.Video.VideoList, cover)
				if err != nil {
					unavailable++
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				items = append(items, item)

			case isStoryImageBlock(blk):
				foundBlockMedia = true
				if len(items) >= maxMediaItems {
					unavailable++
					continue
				}
				seq++
				itemID := uniqueMediaID(seenIDs, fmt.Sprintf("i-%s-%d", pageID, bIdx+1))
				imgMap := pageImages(pg, blk)
				if singlePage && mediaBlocksInPage == 1 && len(pin.Images) > 0 {
					imgMap = mergeImageMaps(pin.Images, imgMap)
				}
				item, err := e.buildImageItem(ctx, pinID, itemID, seq, title, canonical, imgMap, true)
				if err != nil {
					unavailable++
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				items = append(items, item)
			}
		}

		if !foundBlockMedia && pg.Video != nil && len(pg.Video.VideoList) > 0 {
			if len(items) >= maxMediaItems {
				unavailable++
				continue
			}
			seq++
			itemID := uniqueMediaID(seenIDs, "v-"+pageID)
			cover := pickPreviewURL(pageImages(pg, pinStoryBlock{}))
			if cover == "" {
				cover = pinPreview
			}
			item, err := e.buildVideoItem(ctx, pinID, itemID, seq, title, canonical, pg.Video.VideoList, cover)
			if err != nil {
				unavailable++
				if firstErr == nil {
					firstErr = err
				}
			} else {
				items = append(items, item)
			}
		} else if !foundBlockMedia {
			if imgMap := pageImages(pg, pinStoryBlock{}); len(imgMap) > 0 {
				if len(items) >= maxMediaItems {
					unavailable++
					continue
				}
				seq++
				itemID := uniqueMediaID(seenIDs, "i-"+pageID)
				item, err := e.buildImageItem(ctx, pinID, itemID, seq, title, canonical, imgMap, true)
				if err != nil {
					unavailable++
					if firstErr == nil {
						firstErr = err
					}
				} else {
					items = append(items, item)
				}
			}
		}
	}
	return items, unavailable, firstErr
}

func (e *Extractor) extractCarouselPin(ctx context.Context, pinID, canonical, title string, slots []pinCarouselSlot) ([]extractor.MediaItem, int, error) {
	overflow := 0
	if len(slots) > maxMediaItems {
		overflow = len(slots) - maxMediaItems
		slots = slots[:maxMediaItems]
	}
	type slotRes struct {
		item extractor.MediaItem
		err  error
	}
	results := make([]slotRes, len(slots))
	seenIDs := map[string]bool{}
	ids := make([]string, len(slots))
	for i, sl := range slots {
		ids[i] = uniqueMediaID(seenIDs, sanitizeMediaID(sl.ID, fmt.Sprintf("slot-%d", i+1)))
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, sl := range slots {
		wg.Add(1)
		go func(idx int, slot pinCarouselSlot, itemID string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx].err = ctx.Err()
				return
			}
			item, err := e.buildImageItem(ctx, pinID, itemID, idx+1, title, canonical, slot.Images, true)
			results[idx] = slotRes{item: item, err: err}
		}(i, sl, ids[i])
	}
	wg.Wait()

	var (
		items       []extractor.MediaItem
		unavailable = overflow
		firstErr    error
	)
	for _, r := range results {
		if r.err != nil {
			unavailable++
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		items = append(items, r.item)
	}
	return items, unavailable, firstErr
}

func (e *Extractor) buildImageItem(
	ctx context.Context,
	pinID, mediaID string,
	index int,
	title, canonical string,
	images map[string]pinImageSpec,
	tryOriginals bool,
) (extractor.MediaItem, error) {
	best, bestKey := pickBestImage(images)
	if best.URL == "" || !IsCoverURL(best.URL) {
		return extractor.MediaItem{}, fmt.Errorf("%w：缺少有效的 Pinterest 图片地址", extractor.ErrUnsupportedMedia)
	}
	preview := pickPreviewURL(images)
	if preview == "" {
		preview = best.URL
	}

	// 若上游列表未直接返回 orig/originals，仅在 HEAD 实测确认有效图片响应后才升级为 originals，否则严格回退已返回的最高分辨率版本。
	chosenURL := best.URL
	chosenW, chosenH := best.Width, best.Height
	var probed probedMedia
	var probeErr error

	if tryOriginals && bestKey != "orig" && bestKey != "originals" {
		if cand := deriveOriginalsURL(best.URL, bestKey); cand != "" && cand != best.URL {
			if p, err := e.headMedia(ctx, cand); err == nil && imageFormatFromMIME(p.contentType) != "" {
				chosenURL = cand
				probed = p
				// 原图可能大于缩略图尺寸，待实际下载时确认真实宽高。
				chosenW, chosenH = 0, 0
			}
		}
	}
	if probed.contentType == "" {
		probed, probeErr = e.headMedia(ctx, chosenURL)
		if probeErr != nil {
			// 若 originals 失效则尝试回退至已返回的次高分辨率版本。
			if fallback, _ := pickFallbackImage(images, chosenURL); fallback.URL != "" {
				if fp, ferr := e.headMedia(ctx, fallback.URL); ferr == nil && imageFormatFromMIME(fp.contentType) != "" {
					chosenURL = fallback.URL
					chosenW, chosenH = fallback.Width, fallback.Height
					probed = fp
					probeErr = nil
				}
			}
		}
	}
	if probeErr != nil {
		return extractor.MediaItem{}, probeErr
	}

	ext := imageFormatFromMIME(probed.contentType)
	if ext == "" {
		ext = imageFormatFromURL(chosenURL)
	}
	if ext == "" {
		return extractor.MediaItem{}, fmt.Errorf("%w：不受支持的 Pinterest 图片格式（%s）", extractor.ErrUnsupportedMedia, probed.contentType)
	}

	isGIF := ext == "gif"
	mediaType := extractor.MediaTypeImage
	if isGIF {
		mediaType = extractor.MediaTypeAnimated
	}
	label := strings.ToUpper(ext)
	if chosenW > 0 && chosenH > 0 {
		label = fmt.Sprintf("%s %dx%d", label, chosenW, chosenH)
	}
	streamKey := fmt.Sprintf("%s:%s:img-%s", pinID, mediaID, ext)
	stream := extractor.VideoStream{
		ID:           1,
		StreamKey:    streamKey,
		QualityLabel: label,
		Container:    ext,
		Width:        chosenW,
		Height:       chosenH,
		Size:         probed.size,
		URL:          chosenURL,
		Animated:     isGIF,
		Headers:      map[string]string{"User-Agent": defaultUserAgent},
	}

	return extractor.MediaItem{
		ID:                 mediaID,
		PostID:             pinID,
		Index:              index,
		Type:               mediaType,
		Title:              title,
		CoverURL:           preview,
		SourceURL:          canonical,
		ProgressiveStreams: []extractor.VideoStream{stream},
	}, nil
}

func (e *Extractor) buildVideoItem(
	ctx context.Context,
	pinID, mediaID string,
	index int,
	title, canonical string,
	videoList map[string]pinVideoSpec,
	fallbackCover string,
) (extractor.MediaItem, error) {
	type rawVideo struct {
		formatID string
		spec     pinVideoSpec
	}
	var (
		mp4Candidates []rawVideo
		hasHLS        bool
		cover         string
		durationSec   float64
	)
	seenURL := map[string]bool{}
	for fid, spec := range videoList {
		if cover == "" && IsCoverURL(spec.Thumbnail) {
			cover = spec.Thumbnail
		}
		if spec.Duration > 0 && durationSec == 0 {
			durationSec = spec.Duration / 1000.0
		}
		u := strings.TrimSpace(spec.URL)
		if u == "" || !IsCoverURL(u) || seenURL[u] {
			continue
		}
		lowerU := strings.ToLower(u)
		lowerID := strings.ToLower(fid)
		if strings.Contains(lowerID, "hls") || strings.HasSuffix(path.Ext(lowerU), ".m3u8") || strings.Contains(lowerU, ".m3u8") {
			hasHLS = true
			continue
		}
		if !strings.HasSuffix(strings.ToLower(path.Ext(strings.Split(lowerU, "?")[0])), ".mp4") {
			continue
		}
		seenURL[u] = true
		mp4Candidates = append(mp4Candidates, rawVideo{formatID: fid, spec: spec})
	}
	if cover == "" && IsCoverURL(fallbackCover) {
		cover = fallbackCover
	}
	if len(mp4Candidates) == 0 {
		if hasHLS {
			return extractor.MediaItem{}, fmt.Errorf("%w：该 Pinterest 视频仅提供暂不支持的 HLS 播放列表流", extractor.ErrUnsupportedMedia)
		}
		return extractor.MediaItem{}, fmt.Errorf("%w：该 Pinterest 视频没有可用的直连 MP4 规格", extractor.ErrUnsupportedMedia)
	}

	type probedVideo struct {
		raw  rawVideo
		meta probedMedia
		err  error
	}
	probed := make([]probedVideo, len(mp4Candidates))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, cand := range mp4Candidates {
		wg.Add(1)
		go func(idx int, c rawVideo) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				probed[idx].err = ctx.Err()
				return
			}
			m, err := e.headMedia(ctx, c.spec.URL)
			probed[idx] = probedVideo{raw: c, meta: m, err: err}
		}(i, cand)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return extractor.MediaItem{}, err
	}

	var (
		streams  []extractor.VideoStream
		firstErr error
	)
	for _, pv := range probed {
		if pv.err != nil {
			if firstErr == nil {
				firstErr = pv.err
			}
			continue
		}
		if pv.meta.contentType != "" && !strings.HasPrefix(pv.meta.contentType, "video/") && pv.meta.contentType != "application/octet-stream" {
			continue
		}
		dur := pv.raw.spec.Duration / 1000.0
		if dur <= 0 {
			dur = durationSec
		}
		var bw int64
		if pv.meta.size > 0 && dur > 0 {
			bw = int64(math.Round(float64(pv.meta.size) * 8.0 / dur))
		}
		fid := sanitizeMediaID(pv.raw.formatID, "mp4")
		w, h := pv.raw.spec.Width, pv.raw.spec.Height
		shortSide := min(w, h)
		qLabel := "MP4"
		if shortSide > 0 {
			qLabel = fmt.Sprintf("%dp", shortSide)
		}
		streams = append(streams, extractor.VideoStream{
			StreamKey:    fmt.Sprintf("%s:%s:vid-%s", pinID, mediaID, fid),
			QualityLabel: qLabel,
			Container:    "mp4",
			Codec:        "avc1",
			Width:        w,
			Height:       h,
			Bandwidth:    bw,
			Size:         pv.meta.size,
			HasAudio:     true,
			URL:          pv.raw.spec.URL,
			Headers:      map[string]string{"User-Agent": defaultUserAgent},
		})
	}
	if len(streams) == 0 {
		if firstErr != nil {
			return extractor.MediaItem{}, firstErr
		}
		return extractor.MediaItem{}, fmt.Errorf("%w：Pinterest 视频规格不可用", extractor.ErrResourceExpired)
	}

	// 按分辨率（像素面积）降序，同分辨率按真实文件大小/码率降序，保证默认选中最高画质。
	sort.SliceStable(streams, func(i, j int) bool {
		ai := streams[i].Width * streams[i].Height
		aj := streams[j].Width * streams[j].Height
		if ai != aj {
			return ai > aj
		}
		if streams[i].Size != streams[j].Size {
			return streams[i].Size > streams[j].Size
		}
		return streams[i].StreamKey < streams[j].StreamKey
	})

	// 若存在多档同分辨率不同码率（如 V_EXP3..V_EXP7），标注清晰档位后缀避免用户误选同一标签。
	labelCount := map[string]int{}
	for _, s := range streams {
		labelCount[s.QualityLabel]++
	}
	for i := range streams {
		streams[i].ID = i + 1
		if labelCount[streams[i].QualityLabel] > 1 && streams[i].Size > 0 {
			streams[i].QualityLabel = fmt.Sprintf("%s · %.1f MB", streams[i].QualityLabel, float64(streams[i].Size)/(1024*1024))
		}
	}

	return extractor.MediaItem{
		ID:                 mediaID,
		PostID:             pinID,
		Index:              index,
		Type:               extractor.MediaTypeVideo,
		Title:              title,
		CoverURL:           cover,
		DurationSeconds:    durationSec,
		SourceURL:          canonical,
		ProgressiveStreams: streams,
	}, nil
}

// ValidateFile 校验已下载的 Pinterest 图片或视频文件头与真实格式一致，防止 HTML 错误页或截断文件落地。
func ValidateFile(ctx context.Context, filePath string, stream extractor.VideoStream) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return fmt.Errorf("%w：下载的 Pinterest 文件为空", downloader.ErrIncompleteDownload)
	}
	if stream.Size > 0 && info.Size() != stream.Size {
		return fmt.Errorf("%w：下载文件体积与声明不一致（%d / %d）", downloader.ErrIncompleteDownload, info.Size(), stream.Size)
	}

	switch stream.Container {
	case "jpg", "png", "webp", "gif":
		cfg, format, err := image.DecodeConfig(f)
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return fmt.Errorf("%w：下载的图片文件无效或已损坏", extractor.ErrUnsupportedMedia)
		}
		normalized := format
		if normalized == "jpeg" {
			normalized = "jpg"
		}
		if normalized != stream.Container {
			return fmt.Errorf("%w：图片真实格式（%s）与声明格式（%s）不一致", extractor.ErrUnsupportedMedia, normalized, stream.Container)
		}
		return nil
	case "mp4":
		var header [16]byte
		if _, err := io.ReadFull(f, header[:12]); err != nil {
			return fmt.Errorf("%w：下载的视频文件不完整", downloader.ErrIncompleteDownload)
		}
		if string(header[4:8]) != "ftyp" {
			return fmt.Errorf("%w：下载文件不是有效的 MP4 视频", extractor.ErrUnsupportedMedia)
		}
		if probe, err := downloader.ProbeMedia(ctx, filePath); err == nil {
			hasVideo := false
			for _, st := range probe.Streams {
				if st.Type == "video" {
					hasVideo = true
					break
				}
			}
			if !hasVideo {
				return fmt.Errorf("%w：MP4 文件不包含有效视频轨", extractor.ErrUnsupportedMedia)
			}
		}
		return nil
	default:
		return extractor.ErrUnsupportedMedia
	}
}

func isStoryVideoBlock(blk pinStoryBlock) bool {
	return (blk.Type == "story_pin_video_block" || blk.Video != nil) && blk.Video != nil && len(blk.Video.VideoList) > 0
}

func isStoryImageBlock(blk pinStoryBlock) bool {
	return blk.Type == "story_pin_image_block" && blk.Image != nil && len(blk.Image.Images) > 0
}

func pageImages(pg pinStoryPage, blk pinStoryBlock) map[string]pinImageSpec {
	if blk.Image != nil && len(blk.Image.Images) > 0 {
		return blk.Image.Images
	}
	if pg.Image != nil && len(pg.Image.Images) > 0 {
		return pg.Image.Images
	}
	if pg.ImageAdjusted != nil && len(pg.ImageAdjusted.Images) > 0 {
		return pg.ImageAdjusted.Images
	}
	return nil
}

func mergeImageMaps(primary, secondary map[string]pinImageSpec) map[string]pinImageSpec {
	out := make(map[string]pinImageSpec, len(primary)+len(secondary))
	for k, v := range secondary {
		out[k] = v
	}
	for k, v := range primary {
		out[k] = v
	}
	return out
}

func pickBestImage(images map[string]pinImageSpec) (pinImageSpec, string) {
	for _, key := range []string{"orig", "originals"} {
		if spec, ok := images[key]; ok && IsCoverURL(spec.URL) {
			return spec, key
		}
	}
	var best pinImageSpec
	bestKey := ""
	bestArea := -1
	for k, spec := range images {
		if !IsCoverURL(spec.URL) {
			continue
		}
		area := spec.Width * spec.Height
		if area > bestArea || (area == bestArea && k < bestKey) {
			best = spec
			bestKey = k
			bestArea = area
		}
	}
	return best, bestKey
}

func pickFallbackImage(images map[string]pinImageSpec, excludeURL string) (pinImageSpec, string) {
	var best pinImageSpec
	bestKey := ""
	bestArea := -1
	for k, spec := range images {
		if !IsCoverURL(spec.URL) || spec.URL == excludeURL {
			continue
		}
		area := spec.Width * spec.Height
		if area > bestArea || (area == bestArea && k < bestKey) {
			best = spec
			bestKey = k
			bestArea = area
		}
	}
	return best, bestKey
}

func pickPreviewURL(images map[string]pinImageSpec) string {
	for _, key := range []string{"736x", "564x", "474x", "236x", "750x", "orig", "originals"} {
		if spec, ok := images[key]; ok && IsCoverURL(spec.URL) {
			return spec.URL
		}
	}
	best, _ := pickBestImage(images)
	return best.URL
}

func deriveOriginalsURL(rawURL, sizeKey string) string {
	if sizeKey == "" {
		return ""
	}
	token := "/" + sizeKey + "/"
	if !strings.Contains(rawURL, token) {
		return ""
	}
	cand := strings.Replace(rawURL, token, "/originals/", 1)
	if !IsCoverURL(cand) {
		return ""
	}
	return cand
}

func imageFormatFromMIME(ct string) string {
	switch strings.ToLower(strings.TrimSpace(ct)) {
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/png":
		return "png"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	default:
		return ""
	}
}

func imageFormatFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".jpg", ".jpeg":
		return "jpg"
	case ".png":
		return "png"
	case ".webp":
		return "webp"
	case ".gif":
		return "gif"
	default:
		return ""
	}
}

func pickTitle(pin pinData, pinID string) string {
	for _, candidate := range []string{pin.Title, pin.GridTitle, pin.SEOTitle, pin.CloseupDescription, pin.Description} {
		s := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(candidate, "\r", " "), "\n", " "))
		if s == "" {
			continue
		}
		if r := []rune(s); len(r) > 80 {
			return strings.TrimSpace(string(r[:80]))
		}
		return s
	}
	return "Pinterest " + pinID
}

func pickAuthor(pin pinData) string {
	if pin.CloseupAttribution != nil {
		if s := strings.TrimSpace(pin.CloseupAttribution.FullName); s != "" {
			return s
		}
		if s := strings.TrimSpace(pin.CloseupAttribution.Username); s != "" {
			return s
		}
	}
	if pin.Pinner != nil {
		if s := strings.TrimSpace(pin.Pinner.FullName); s != "" {
			return s
		}
		if s := strings.TrimSpace(pin.Pinner.Username); s != "" {
			return s
		}
	}
	return ""
}

func sanitizeMediaID(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return fallback
	}
	if b.Len() > 64 {
		return b.String()[:64]
	}
	return b.String()
}

func uniqueMediaID(seen map[string]bool, base string) string {
	if !seen[base] {
		seen[base] = true
		return base
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s-%d", base, n)
		if !seen[cand] {
			seen[cand] = true
			return cand
		}
	}
}

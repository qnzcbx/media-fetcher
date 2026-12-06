package threads

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"media-fetcher/core/extractor"
)

type imageCandidate struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type videoVersion struct {
	Type   int    `json:"type"`
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type textFragment struct {
	FragmentType    string   `json:"fragment_type"`
	Plaintext       string   `json:"plaintext"`
	StylingInfo     []string `json:"styling_info"`
	LinkifiedWebURL string   `json:"linkified_web_url"`
	LinkFragment    *struct {
		URI         string `json:"uri"`
		DisplayText string `json:"display_text"`
	} `json:"link_fragment"`
	MentionFragment *struct {
		MentionedUser struct {
			Username string `json:"username"`
		} `json:"mentioned_user"`
	} `json:"mention_fragment"`
}

type textFragmentsBlock struct {
	Fragments []textFragment `json:"fragments"`
}

type linkPreviewAttachment struct {
	Title      string `json:"title"`
	URL        string `json:"url"`
	DisplayURL string `json:"display_url"`
}

type snippetAttachmentInfo struct {
	Title                 string                 `json:"title"`
	LinkPreviewAttachment *linkPreviewAttachment `json:"link_preview_attachment"`
	TextFragments         *textFragmentsBlock    `json:"text_fragments"`
}

type giphyMediaInfo struct {
	FirstPartyCDNProxiedImages *struct {
		FixedHeight *struct {
			URL    string `json:"url"`
			WebP   string `json:"webp"`
			Width  string `json:"width"`
			Height string `json:"height"`
		} `json:"fixed_height"`
	} `json:"first_party_cdn_proxied_images"`
	Images *struct {
		FixedHeight *struct {
			URL    string `json:"url"`
			WebP   string `json:"webp"`
			Width  string `json:"width"`
			Height string `json:"height"`
		} `json:"fixed_height"`
	} `json:"images"`
	ID    string `json:"id"`
	Title string `json:"title"`
}

type postNode struct {
	Code                 string      `json:"code"`
	PK                   json.Number `json:"pk"`
	ID                   string      `json:"id"`
	MediaType            int         `json:"media_type"`
	OriginalWidth        int         `json:"original_width"`
	OriginalHeight       int         `json:"original_height"`
	TakenAt              int64       `json:"taken_at"`
	HasAudio             *bool       `json:"has_audio"`
	VideoDuration        float64     `json:"video_duration"`
	AccessibilityCaption string      `json:"accessibility_caption"`
	Caption              *struct {
		Text string `json:"text"`
	} `json:"caption"`
	User struct {
		Username  string `json:"username"`
		FullName  string `json:"full_name"`
		IsPrivate bool   `json:"text_post_app_is_private"`
	} `json:"user"`
	Images *struct {
		Candidates []imageCandidate `json:"candidates"`
	} `json:"image_versions2"`
	Videos       []videoVersion  `json:"video_versions"`
	DASHManifest string          `json:"video_dash_manifest"`
	Carousel     []postNode      `json:"carousel_media"`
	GiphyMedia   *giphyMediaInfo `json:"giphy_media_info"`
	TextPostInfo *textPostInfo   `json:"text_post_app_info"`
	CanonicalURL string          `json:"canonical_url"`
}

type textPostInfo struct {
	IsPostUnavailable     bool                   `json:"is_post_unavailable"`
	PostTombstoneInfo     json.RawMessage        `json:"post_tombstone_info"`
	TextFragments         *textFragmentsBlock    `json:"text_fragments"`
	SnippetAttachmentInfo *snippetAttachmentInfo `json:"snippet_attachment_info"`
	LinkPreviewAttachment *linkPreviewAttachment `json:"link_preview_attachment"`
	ShareInfo             *struct {
		QuotedPost *struct {
			Code string `json:"code"`
			User struct {
				Username string `json:"username"`
			} `json:"user"`
		} `json:"quoted_post"`
	} `json:"share_info"`
}

func (n postNode) mediaID() string {
	if gifID, ok := strings.CutPrefix(n.Code, "gif:"); ok && shortcodeRe.MatchString(gifID) {
		return n.Code
	}
	if shortcodeRe.MatchString(n.Code) {
		return n.Code
	}
	if mediaPKRe.MatchString(string(n.PK)) {
		return "pk:" + string(n.PK)
	}
	if pk, _, ok := strings.Cut(n.ID, "_"); ok && mediaPKRe.MatchString(pk) {
		return "pk:" + pk
	}
	return ""
}

func (n postNode) richnessScore() int {
	score := 0
	if n.Caption != nil && strings.TrimSpace(n.Caption.Text) != "" {
		score += 4
	}
	if n.Images != nil && len(n.Images.Candidates) > 0 {
		score += 4
	}
	if len(n.Videos) > 0 {
		score += 8
	}
	if n.DASHManifest != "" {
		score += 6
	}
	if len(n.Carousel) > 0 {
		score += 10 + len(n.Carousel)
	}
	if n.TextPostInfo != nil {
		score += 2
		if n.TextPostInfo.SnippetAttachmentInfo != nil {
			score += 12
		}
		if n.TextPostInfo.TextFragments != nil {
			score += len(n.TextPostInfo.TextFragments.Fragments)
		}
	}
	return score
}

// extractPagePost 从 Threads 服务端渲染 HTML 的 data-sjs JSON 中精准定位目标 shortcode 对应的帖子。
// 绝不回退选择页面中的推荐帖、回复帖或其他作者帖子。
func extractPagePost(body []byte, targetCode, finalURL string) (*postNode, string, error) {
	// 优先从规范重定向地址或页面 og:url 解析分享链接的真实 shortcode。
	if targetCode == "" && finalURL != "" {
		if parsed, err := parseURL(finalURL); err == nil && parsed.code != "" {
			targetCode = parsed.code
		}
	}

	z := html.NewTokenizer(bytes.NewReader(body))
	z.SetMaxBuf(maxPageBytes)

	var (
		isJSON     bool
		ogURL      string
		candidates []postNode
	)
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := z.Token()
			isJSON = false
			if tag.Data == "script" && tt == html.StartTagToken {
				for _, a := range tag.Attr {
					if a.Key == "type" && strings.EqualFold(strings.TrimSpace(a.Val), "application/json") {
						isJSON = true
					}
				}
			} else if tag.Data == "meta" {
				var prop, content string
				for _, a := range tag.Attr {
					if a.Key == "property" {
						prop = a.Val
					} else if a.Key == "content" {
						content = a.Val
					}
				}
				if prop == "og:url" && content != "" && ogURL == "" {
					ogURL = content
				}
			}
		case html.EndTagToken:
			isJSON = false
		case html.TextToken:
			if !isJSON {
				continue
			}
			raw := z.Raw()
			isJSON = false
			if !bytes.Contains(raw, []byte(`"code"`)) {
				continue
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			var parsed any
			if dec.Decode(&parsed) != nil {
				continue
			}
			collectCandidatePosts(parsed, &candidates)
		}
	}

	if targetCode == "" && ogURL != "" {
		if parsed, err := parseURL(ogURL); err == nil && parsed.code != "" {
			targetCode = parsed.code
		}
	}
	if targetCode == "" {
		return nil, "", fmt.Errorf("%w：未能从分享链接确认目标 Threads 帖子身份", extractor.ErrResourceExpired)
	}

	var best *postNode
	bestScore := -1
	for i := range candidates {
		c := &candidates[i]
		if c.Code != targetCode {
			continue
		}
		if s := c.richnessScore(); s > bestScore {
			best = c
			bestScore = s
		}
	}
	if best == nil {
		if bytes.Contains(body, []byte("/login")) && len(candidates) == 0 {
			return nil, targetCode, errLogin
		}
		return nil, targetCode, fmt.Errorf("%w：Threads 帖子不存在、已删除或未对匿名访问公开", extractor.ErrResourceExpired)
	}
	if best.User.IsPrivate {
		return nil, targetCode, errLogin
	}
	if best.TextPostInfo != nil && (best.TextPostInfo.IsPostUnavailable || (len(best.TextPostInfo.PostTombstoneInfo) > 2 && string(best.TextPostInfo.PostTombstoneInfo) != "null")) {
		return nil, targetCode, fmt.Errorf("%w：该 Threads 帖子已删除或当前不可访问", extractor.ErrResourceExpired)
	}
	return best, targetCode, nil
}

func collectCandidatePosts(val any, out *[]postNode) {
	switch v := val.(type) {
	case map[string]any:
		if code, ok := v["code"].(string); ok && shortcodeRe.MatchString(code) {
			if _, hasUser := v["user"]; hasUser {
				if _, hasMT := v["media_type"]; hasMT || v["text_post_app_info"] != nil || v["caption"] != nil {
					if data, err := json.Marshal(v); err == nil {
						var node postNode
						if json.Unmarshal(data, &node) == nil && node.Code == code {
							*out = append(*out, node)
						}
					}
				}
			}
		}
		for _, child := range v {
			collectCandidatePosts(child, out)
		}
	case []any:
		for _, child := range v {
			collectCandidatePosts(child, out)
		}
	}
}

// --- efg 参数时长解析（Threads 原生视频往往无 video_duration 字段，时长位于 efg base64 JSON 中） ---

func durationFromEFG(rawURL string) float64 {
	u, err := url.Parse(rawURL)
	if err != nil {
		return 0
	}
	efg := u.Query().Get("efg")
	if efg == "" {
		return 0
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(efg, "="))
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(efg)
		if err != nil {
			return 0
		}
	}
	var obj struct {
		DurationS float64 `json:"duration_s"`
	}
	if json.Unmarshal(decoded, &obj) == nil && obj.DurationS > 0 && obj.DurationS < 86400 {
		return obj.DurationS
	}
	return 0
}

// --- Threads 视频 DASH MPD 解析（复用与 Instagram 一致的单文件 SegmentBase 混流模型） ---

const maxManifestBytes = 512 << 10

type dashScope struct {
	Base       []string     `xml:"BaseURL"`
	MIME       string       `xml:"mimeType,attr"`
	Type       string       `xml:"contentType,attr"`
	Codec      string       `xml:"codecs,attr"`
	FPS        string       `xml:"frameRate,attr"`
	Width      int          `xml:"width,attr"`
	Height     int          `xml:"height,attr"`
	Bandwidth  int64        `xml:"bandwidth,attr"`
	Length     int64        `xml:"FBContentLength,attr"`
	Segment    *segmentBase `xml:"SegmentBase"`
	Template   *struct{}    `xml:"SegmentTemplate"`
	List       *struct{}    `xml:"SegmentList"`
	Protection *struct{}    `xml:"ContentProtection"`
}

type segmentBase struct {
	Index  string     `xml:"indexRange,attr"`
	Init   *dashRange `xml:"Initialization"`
	Source *dashRange `xml:"RepresentationIndex"`
}

type dashRange struct {
	URL   string `xml:"sourceURL,attr"`
	Bytes string `xml:"range,attr"`
}

type dashMPD struct {
	XMLName xml.Name `xml:"MPD"`
	dashScope
	Mode     string `xml:"type,attr"`
	Duration string `xml:"mediaPresentationDuration,attr"`
	Periods  []struct {
		dashScope
		Sets []struct {
			dashScope
			Tracks []struct {
				dashScope
				ID string `xml:"id,attr"`
			} `xml:"Representation"`
		} `xml:"AdaptationSet"`
	} `xml:"Period"`
}

type dashTrack struct {
	id        string
	kind      string
	track     extractor.MediaDownloadTrack
	fps       string
	bandwidth int64
}

type dashInfo struct {
	video, audio           []dashTrack
	duration               float64
	unsupported, protected bool
}

var (
	repIDRe      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,70}$`)
	byteRangeRe  = regexp.MustCompile(`^[0-9]{1,15}-[0-9]{1,15}$`)
	isoSecondsRe = regexp.MustCompile(`^PT(?:([0-9]+)H)?(?:([0-9]+)M)?(?:([0-9]+(?:\.[0-9]+)?)S)?$`)
)

func parseISODuration(raw string) float64 {
	m := isoSecondsRe.FindStringSubmatch(raw)
	if m == nil {
		return 0
	}
	h, _ := strconv.ParseFloat(m[1], 64)
	minVal, _ := strconv.ParseFloat(m[2], 64)
	sec, _ := strconv.ParseFloat(m[3], 64)
	if total := h*3600 + minVal*60 + sec; total > 0 && total <= 86400 {
		return total
	}
	return 0
}

func resolveDASHBase(base, ref string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return "", false
	}
	if !u.IsAbs() && base != "" {
		parent, _ := url.Parse(base)
		u = parent.ResolveReference(u)
	}
	resolved := u.String()
	return resolved, IsMediaURL(resolved)
}

func validByteRange(raw string) bool {
	if raw == "" {
		return true
	}
	if !byteRangeRe.MatchString(raw) {
		return false
	}
	a, b, _ := strings.Cut(raw, "-")
	start, _ := strconv.ParseInt(a, 10, 64)
	end, _ := strconv.ParseInt(b, 10, 64)
	return start <= end
}

func wholeDASHFile(base string, s *segmentBase) bool {
	if s == nil {
		return true
	}
	if !validByteRange(s.Index) {
		return false
	}
	for _, r := range []*dashRange{s.Init, s.Source} {
		if r == nil {
			continue
		}
		if !validByteRange(r.Bytes) {
			return false
		}
		if r.URL != "" {
			u, ok := resolveDASHBase(base, r.URL)
			if !ok || u != base {
				return false
			}
		}
	}
	return true
}

func inheritDASH(parent, child dashScope) (dashScope, bool) {
	if len(child.Base) > 1 {
		return dashScope{}, false
	}
	if len(child.Base) == 1 {
		base := ""
		if len(parent.Base) > 0 {
			base = parent.Base[0]
		}
		u, ok := resolveDASHBase(base, child.Base[0])
		if !ok {
			return dashScope{}, false
		}
		child.Base = []string{u}
	} else {
		child.Base = parent.Base
	}
	if child.MIME == "" {
		child.MIME = parent.MIME
	}
	if child.Type == "" {
		child.Type = parent.Type
	}
	if child.Codec == "" {
		child.Codec = parent.Codec
	}
	if child.FPS == "" {
		child.FPS = parent.FPS
	}
	if child.Width == 0 {
		child.Width = parent.Width
	}
	if child.Height == 0 {
		child.Height = parent.Height
	}
	if child.Segment == nil {
		child.Segment = parent.Segment
	}
	if child.Template == nil {
		child.Template = parent.Template
	}
	if child.List == nil {
		child.List = parent.List
	}
	if child.Protection == nil {
		child.Protection = parent.Protection
	}
	return child, true
}

func parseDASH(raw string) dashInfo {
	if raw == "" || len(raw) > maxManifestBytes {
		return dashInfo{}
	}
	var doc dashMPD
	if xml.Unmarshal([]byte(raw), &doc) != nil {
		return dashInfo{unsupported: true}
	}
	if doc.Mode != "" && doc.Mode != "static" {
		return dashInfo{unsupported: true}
	}
	info := dashInfo{duration: parseISODuration(doc.Duration)}
	if doc.Protection != nil {
		info.protected = true
		return info
	}
	root, ok := inheritDASH(dashScope{}, doc.dashScope)
	if !ok {
		return dashInfo{unsupported: true}
	}
	for _, period := range doc.Periods {
		ps, ok := inheritDASH(root, period.dashScope)
		if !ok {
			info.unsupported = true
			continue
		}
		if ps.Protection != nil {
			info.protected = true
			return info
		}
		for _, set := range period.Sets {
			ss, ok := inheritDASH(ps, set.dashScope)
			if !ok {
				info.unsupported = true
				continue
			}
			if ss.Protection != nil {
				info.protected = true
				return info
			}
			for _, rep := range set.Tracks {
				rs, ok := inheritDASH(ss, rep.dashScope)
				if !ok || rs.Template != nil || rs.List != nil || len(rs.Base) != 1 || !wholeDASHFile(rs.Base[0], rs.Segment) {
					info.unsupported = true
					continue
				}
				if rs.Protection != nil {
					info.protected = true
					return info
				}
				if !repIDRe.MatchString(rep.ID) {
					continue
				}
				kind := rs.Type
				if kind == "" {
					switch {
					case strings.HasPrefix(rs.MIME, "video/"):
						kind = "video"
					case strings.HasPrefix(rs.MIME, "audio/"):
						kind = "audio"
					}
				}
				track := dashTrack{
					id:        rep.ID,
					kind:      kind,
					fps:       normalizeFPS(rs.FPS),
					bandwidth: rs.Bandwidth,
					track: extractor.MediaDownloadTrack{
						URL:    rs.Base[0],
						Codec:  rs.Codec,
						Size:   max(int64(0), rs.Length),
						Width:  rs.Width,
						Height: rs.Height,
					},
				}
				switch kind {
				case "video":
					if rs.Width > 0 && rs.Height > 0 {
						info.video = append(info.video, track)
					}
				case "audio":
					info.audio = append(info.audio, track)
				}
			}
		}
	}
	return info
}

func normalizeFPS(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if a, b, ok := strings.Cut(raw, "/"); ok {
		n, e1 := strconv.ParseFloat(a, 64)
		d, e2 := strconv.ParseFloat(b, 64)
		if e1 == nil && e2 == nil && d > 0 && n > 0 && n/d <= 1000 {
			return strconv.FormatFloat(float64(int(n/d*100+0.5))/100, 'f', -1, 64)
		}
		return ""
	}
	if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && v <= 1000 {
		return strconv.FormatFloat(float64(int(v*100+0.5))/100, 'f', -1, 64)
	}
	return ""
}

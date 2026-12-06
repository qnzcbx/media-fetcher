package twitter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const (
	xGuestBearer         = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA"
	xGraphQLTweetPath    = "/graphql/qxWQxcMLiTPcavz9Qy5hwQ/TweetResultByRestId"
	xGuestActivatePath   = "/1.1/guest/activate.json"
	xDefaultAPIOrigin    = "https://api.x.com"
	xGuestTokenTTL       = 25 * time.Minute
	xMaxAPIResponseBytes = 8 << 20
	xMaxMediaItems       = 32
)

var (
	errGraphQLSchema  = errors.New("X GraphQL 接口返回异常或查询标识已变更")
	errTweetCardVideo = errors.New("X 帖子仅含卡片媒体，尝试视频辅助解析")
)

var xGraphQLFeatures = map[string]bool{
	"creator_subscriptions_tweet_preview_api_enabled":                         true,
	"premium_content_api_read_enabled":                                        false,
	"communities_web_enable_tweet_community_results_fetch":                    true,
	"c9s_tweet_anatomy_moderator_badge_enabled":                               true,
	"responsive_web_grok_analyze_button_fetch_trends_enabled":                 false,
	"responsive_web_grok_analyze_post_followups_enabled":                      false,
	"responsive_web_jetfuel_frame":                                            true,
	"responsive_web_grok_share_attachment_enabled":                            true,
	"responsive_web_grok_annotations_enabled":                                 true,
	"articles_preview_enabled":                                                true,
	"responsive_web_edit_tweet_api_enabled":                                   true,
	"graphql_is_translatable_rweb_tweet_is_translatable_enabled":              true,
	"view_counts_everywhere_api_enabled":                                      true,
	"longform_notetweets_consumption_enabled":                                 true,
	"responsive_web_twitter_article_tweet_consumption_enabled":                true,
	"tweet_awards_web_tipping_enabled":                                        false,
	"content_disclosure_indicator_enabled":                                    true,
	"content_disclosure_ai_generated_indicator_enabled":                       true,
	"responsive_web_grok_show_grok_translated_post":                           false,
	"responsive_web_grok_analysis_button_from_backend":                        true,
	"post_ctas_fetch_enabled":                                                 true,
	"freedom_of_speech_not_reach_fetch_enabled":                               true,
	"standardized_nudges_misinfo":                                             true,
	"tweet_with_visibility_results_prefer_gql_limited_actions_policy_enabled": true,
	"longform_notetweets_rich_text_read_enabled":                              true,
	"longform_notetweets_inline_media_enabled":                                true,
	"profile_label_improvements_enabled":                                      true,
	"responsive_web_profile_redirect_enabled":                                 false,
	"rweb_tipjar_consumption_enabled":                                         false,
	"verified_phone_label_enabled":                                            false,
	"responsive_web_grok_image_annotation_enabled":                            true,
	"responsive_web_grok_imagine_annotation_enabled":                          true,
	"responsive_web_grok_community_note_auto_translation_is_enabled":          false,
	"responsive_web_graphql_skip_user_profile_image_extensions_enabled":       false,
	"responsive_web_graphql_timeline_navigation_enabled":                      true,
	"responsive_web_enhance_cards_enabled":                                    false,
}

var xGraphQLFieldToggles = map[string]bool{
	"withArticleRichContentState": true,
	"withArticlePlainText":        false,
	"withGrokAnalyze":             false,
	"withDisallowedReplyControls": false,
}

func newAPIClient(base *http.Client) *http.Client {
	transport := httpguard.WithProxy(httpguard.NewTransport(func(host string) bool {
		h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		return h == "api.x.com" || h == "x.com"
	}), defaultBaseTransport(base))
	return &http.Client{
		Timeout:   20 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != "https" {
				return errors.New("X API 跳转超出允许范围")
			}
			h := strings.ToLower(strings.TrimSuffix(req.URL.Hostname(), "."))
			if h != "api.x.com" && h != "x.com" {
				return errors.New("X API 跳转超出允许域名")
			}
			req.Header.Del("Cookie")
			return nil
		},
	}
}

// --- GraphQL 响应数据结构 ---

type gqlTweetEnvelope struct {
	Data struct {
		TweetResult struct {
			Result json.RawMessage `json:"result"`
		} `json:"tweetResult"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
	} `json:"errors"`
}

type gqlTweetResult struct {
	Typename string    `json:"__typename"`
	Reason   string    `json:"reason"`
	Tweet    *gqlTweet `json:"tweet"`
	gqlTweet
}

type gqlTweet struct {
	RestID string `json:"rest_id"`
	Core   struct {
		UserResults struct {
			Result struct {
				Core struct {
					Name       string `json:"name"`
					ScreenName string `json:"screen_name"`
				} `json:"core"`
				Legacy struct {
					Name       string `json:"name"`
					ScreenName string `json:"screen_name"`
				} `json:"legacy"`
			} `json:"result"`
		} `json:"user_results"`
	} `json:"core"`
	Legacy struct {
		CreatedAt        string `json:"created_at"`
		FullText         string `json:"full_text"`
		Entities         *gqlEntitySet
		ExtendedEntities *struct {
			Media []gqlMedia `json:"media"`
		} `json:"extended_entities"`
	} `json:"legacy"`
	NoteTweet *struct {
		NoteTweetResults struct {
			Result *gqlNoteTweet `json:"result"`
		} `json:"note_tweet_results"`
	} `json:"note_tweet"`
	Article *struct {
		ArticleResults struct {
			Result *gqlArticle `json:"result"`
		} `json:"article_results"`
	} `json:"article"`
	Card json.RawMessage `json:"card"`
}

func (t *gqlTweet) authorInfo() (name, handle string) {
	u := t.Core.UserResults.Result
	name = strings.TrimSpace(u.Core.Name)
	if name == "" {
		name = strings.TrimSpace(u.Legacy.Name)
	}
	handle = strings.TrimSpace(u.Core.ScreenName)
	if handle == "" {
		handle = strings.TrimSpace(u.Legacy.ScreenName)
	}
	return name, handle
}

func (t *gqlTweet) noteTweetResult() *gqlNoteTweet {
	if t.NoteTweet == nil {
		return nil
	}
	return t.NoteTweet.NoteTweetResults.Result
}

func (t *gqlTweet) articleResult() *gqlArticle {
	if t.Article == nil {
		return nil
	}
	return t.Article.ArticleResults.Result
}

func (t *gqlTweet) mediaList() []gqlMedia {
	if t.Legacy.ExtendedEntities != nil && len(t.Legacy.ExtendedEntities.Media) > 0 {
		return t.Legacy.ExtendedEntities.Media
	}
	return nil
}

type gqlEntitySet struct {
	URLs []gqlURLEntity `json:"urls"`
}

type gqlURLEntity struct {
	URL         string `json:"url"`
	ExpandedURL string `json:"expanded_url"`
	DisplayURL  string `json:"display_url"`
}

type gqlNoteTweet struct {
	ID        string        `json:"id"`
	Text      string        `json:"text"`
	EntitySet *gqlEntitySet `json:"entity_set"`
	RichText  *struct {
		RichTextTags []gqlRichTextTag `json:"richtext_tags"`
	} `json:"richtext"`
}

type gqlRichTextTag struct {
	FromIndex     int      `json:"from_index"`
	ToIndex       int      `json:"to_index"`
	RichTextTypes []string `json:"richtext_types"`
}

type gqlMedia struct {
	IDStr         string `json:"id_str"`
	Type          string `json:"type"` // "photo" | "video" | "animated_gif"
	URL           string `json:"url"`  // t.co 媒体占位短链
	MediaURLHTTPS string `json:"media_url_https"`
	ExpandedURL   string `json:"expanded_url"`
	ExtAltText    string `json:"ext_alt_text"`
	OriginalInfo  struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"original_info"`
	VideoInfo *struct {
		DurationMillis int64             `json:"duration_millis"`
		Variants       []gqlVideoVariant `json:"variants"`
	} `json:"video_info"`
}

type gqlVideoVariant struct {
	Bitrate     int64  `json:"bitrate"`
	ContentType string `json:"content_type"`
	URL         string `json:"url"`
}

type gqlArticle struct {
	RestID      string `json:"rest_id"`
	Title       string `json:"title"`
	PreviewText string `json:"preview_text"`
	Metadata    *struct {
		FirstPublishedAtSecs int64 `json:"first_published_at_secs"`
	} `json:"metadata"`
	LifecycleState *struct {
		ModifiedAtSecs int64 `json:"modified_at_secs"`
	} `json:"lifecycle_state"`
	CoverMedia    *gqlArticleMediaEntity  `json:"cover_media"`
	MediaEntities []gqlArticleMediaEntity `json:"media_entities"`
	ContentState  *gqlArticleContentState `json:"content_state"`
}

type gqlArticleMediaEntity struct {
	MediaID   string               `json:"media_id"`
	MediaKey  string               `json:"media_key"`
	MediaInfo *gqlArticleMediaInfo `json:"media_info"`
}

type gqlArticleMediaInfo struct {
	OriginalImgURL    string `json:"original_img_url"`
	OriginalImgWidth  int    `json:"original_img_width"`
	OriginalImgHeight int    `json:"original_img_height"`
}

type gqlArticleContentState struct {
	Blocks    []gqlArticleBlock    `json:"blocks"`
	EntityMap gqlArticleEntityList `json:"entityMap"`
}

type gqlArticleBlock struct {
	Key               string                 `json:"key"`
	Text              string                 `json:"text"`
	Type              string                 `json:"type"`
	InlineStyleRanges []gqlArticleStyleRange `json:"inlineStyleRanges"`
	EntityRanges      []gqlArticleEntityRef  `json:"entityRanges"`
	Data              *gqlArticleBlockData   `json:"data"`
}

type gqlArticleStyleRange struct {
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	Style  string `json:"style"`
}

type gqlArticleEntityRef struct {
	Key    int `json:"key"`
	Offset int `json:"offset"`
	Length int `json:"length"`
}

type gqlArticleBlockData struct {
	Mentions []gqlTextRange `json:"mentions"`
	URLs     []gqlTextRange `json:"urls"`
}

type gqlTextRange struct {
	FromIndex int    `json:"fromIndex"`
	ToIndex   int    `json:"toIndex"`
	Text      string `json:"text"`
}

type gqlArticleEntityEntry struct {
	Key   string                `json:"key"`
	Value gqlArticleEntityValue `json:"value"`
}

// gqlArticleEntityList 兼容数组形式（X GraphQL 当前返回）和对象映射形式（标准 Draft.js）。
type gqlArticleEntityList []gqlArticleEntityEntry

func (l *gqlArticleEntityList) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*l = nil
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []gqlArticleEntityEntry
		if err := json.Unmarshal(data, &arr); err != nil {
			return err
		}
		*l = arr
		return nil
	}
	var obj map[string]gqlArticleEntityValue
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	arr := make([]gqlArticleEntityEntry, 0, len(obj))
	for k, v := range obj {
		arr = append(arr, gqlArticleEntityEntry{Key: k, Value: v})
	}
	*l = arr
	return nil
}

type gqlArticleEntityValue struct {
	Type string `json:"type"`
	Data struct {
		URL        string `json:"url"`
		Caption    string `json:"caption"`
		Markdown   string `json:"markdown"`
		TweetID    string `json:"tweetId"`
		MediaItems []struct {
			MediaID string `json:"mediaId"`
		} `json:"mediaItems"`
	} `json:"data"`
}

// --- Guest Token 与原生 GraphQL 请求 ---

func (e *Extractor) getGuestToken(ctx context.Context, forceRefresh bool) (string, error) {
	e.guestMu.Lock()
	if !forceRefresh && e.guestToken != "" && time.Since(e.guestAt) < xGuestTokenTTL {
		tok := e.guestToken
		e.guestMu.Unlock()
		return tok, nil
	}
	e.guestMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.apiOrigin+xGuestActivatePath, strings.NewReader(""))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+xGuestBearer)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")

	resp, err := e.apiClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w：无法获取 X 匿名访客令牌", extractor.ErrNetworkFailed)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", fmt.Errorf("%w：X 请求频率受限，请稍后再试", extractor.ErrAPIDenied)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("%w：X 匿名访客令牌请求被拒绝（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}

	var parsed struct {
		GuestToken string `json:"guest_token"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || strings.TrimSpace(parsed.GuestToken) == "" {
		return "", fmt.Errorf("%w：X 匿名访客令牌响应无效", extractor.ErrAPIDenied)
	}

	e.guestMu.Lock()
	e.guestToken = parsed.GuestToken
	e.guestAt = time.Now()
	e.guestMu.Unlock()
	return parsed.GuestToken, nil
}

func (e *Extractor) fetchTweetGraphQL(ctx context.Context, postID string) (*gqlTweet, error) {
	token, err := e.getGuestToken(ctx, false)
	if err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		tweet, retryToken, err := e.doTweetGraphQL(ctx, postID, token)
		if err == nil {
			return tweet, nil
		}
		if retryToken && attempt == 0 {
			token, err = e.getGuestToken(ctx, true)
			if err != nil {
				return nil, err
			}
			continue
		}
		return nil, err
	}
	return nil, fmt.Errorf("%w：X 匿名访问受限", extractor.ErrAPIDenied)
}

func (e *Extractor) doTweetGraphQL(ctx context.Context, postID, guestToken string) (*gqlTweet, bool, error) {
	variables, _ := json.Marshal(map[string]any{
		"tweetId":                postID,
		"withCommunity":          false,
		"includePromotedContent": false,
		"withVoice":              false,
	})
	features, _ := json.Marshal(xGraphQLFeatures)
	toggles, _ := json.Marshal(xGraphQLFieldToggles)

	q := url.Values{}
	q.Set("variables", string(variables))
	q.Set("features", string(features))
	q.Set("fieldToggles", string(toggles))

	endpoint := e.apiOrigin + xGraphQLTweetPath + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Authorization", "Bearer "+xGuestBearer)
	req.Header.Set("x-guest-token", guestToken)
	req.Header.Set("x-twitter-client-language", "en")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")

	resp, err := e.apiClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, false, fmt.Errorf("%w：X 网络请求失败", extractor.ErrNetworkFailed)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, xMaxAPIResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, false, fmt.Errorf("%w：读取 X 响应失败", extractor.ErrNetworkFailed)
	}
	if len(body) > xMaxAPIResponseBytes {
		return nil, false, fmt.Errorf("%w：X 响应体过大", extractor.ErrAPIDenied)
	}

	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return nil, false, fmt.Errorf("%w：X 请求频率受限，请稍后再试", extractor.ErrAPIDenied)
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, true, fmt.Errorf("%w：X 匿名访问受限或需要登录", extractor.ErrAPIDenied)
	case http.StatusBadRequest, http.StatusNotFound:
		return nil, false, errGraphQLSchema
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, fmt.Errorf("%w：X 服务暂时不可用（HTTP %d）", extractor.ErrNetworkFailed, resp.StatusCode)
	}

	var env gqlTweetEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, false, errGraphQLSchema
	}

	rawRes := strings.TrimSpace(string(env.Data.TweetResult.Result))
	if rawRes == "" || rawRes == "null" || rawRes == "{}" {
		for _, apiErr := range env.Errors {
			msg := strings.ToLower(apiErr.Message)
			if strings.Contains(msg, "not authorized") || strings.Contains(msg, "protected") {
				return nil, false, fmt.Errorf("%w：此 X 帖子需要登录或访问授权", extractor.ErrAPIDenied)
			}
			if strings.Contains(msg, "rate limit") {
				return nil, false, fmt.Errorf("%w：X 请求频率受限", extractor.ErrAPIDenied)
			}
		}
		return nil, false, fmt.Errorf("%w：X 帖子不存在或已删除", extractor.ErrResourceExpired)
	}

	var parsed gqlTweetResult
	if err := json.Unmarshal(env.Data.TweetResult.Result, &parsed); err != nil {
		return nil, false, errGraphQLSchema
	}

	switch parsed.Typename {
	case "TweetTombstone":
		return nil, false, fmt.Errorf("%w：X 帖子已删除或不可见", extractor.ErrResourceExpired)
	case "TweetUnavailable":
		switch parsed.Reason {
		case "Protected", "NsfwLoggedOut", "NsfwViewerHasNoStatedAge", "LoginRequired":
			return nil, false, fmt.Errorf("%w：此 X 帖子需要登录或受年龄/隐私限制", extractor.ErrAPIDenied)
		default:
			return nil, false, fmt.Errorf("%w：此 X 帖子当前不可访问", extractor.ErrAPIDenied)
		}
	case "TweetWithVisibilityResults":
		if parsed.Tweet != nil {
			return parsed.Tweet, false, nil
		}
		return nil, false, fmt.Errorf("%w：此 X 帖子受访问限制", extractor.ErrAPIDenied)
	}

	tweet := &parsed.gqlTweet
	if parsed.Tweet != nil {
		tweet = parsed.Tweet
	}
	if tweet.RestID != "" && tweet.RestID != postID {
		return nil, false, fmt.Errorf("%w：返回的帖子身份与链接不一致", extractor.ErrAPIDenied)
	}
	return tweet, false, nil
}

// --- 原生媒体与正文拼装 ---

func (e *Extractor) extractNative(ctx context.Context, t target) (*extractor.MediaInfo, error) {
	tweet, err := e.fetchTweetGraphQL(ctx, t.post)
	if err != nil {
		return nil, err
	}

	authorName, authorHandle := tweet.authorInfo()
	author := authorName
	if author == "" {
		author = authorHandle
	}
	attachments := tweet.mediaList()

	// 显式指定 /photo/{index} 或 /video/{index} 时，必须严格按未过滤的原始上游序号定位。
	type indexedAttachment struct {
		slot  int
		media gqlMedia
	}
	var selected []indexedAttachment
	overflow := 0
	if t.index > 0 {
		if t.index > len(attachments) {
			return nil, fmt.Errorf("%w：X 未能定位链接指定的媒体（序号 %d）", extractor.ErrResourceExpired, t.index)
		}
		m := attachments[t.index-1]
		if t.mediaKind == "photo" && m.Type != "photo" {
			return nil, fmt.Errorf("%w：链接指定的附件 #%d 不是图片", extractor.ErrUnsupportedMedia, t.index)
		}
		if t.mediaKind == "video" && m.Type == "photo" {
			return nil, fmt.Errorf("%w：链接指定的附件 #%d 不是视频", extractor.ErrUnsupportedMedia, t.index)
		}
		selected = []indexedAttachment{{slot: t.index, media: m}}
	} else {
		for i, m := range attachments {
			if len(selected) >= xMaxMediaItems {
				overflow++
				continue
			}
			selected = append(selected, indexedAttachment{slot: i + 1, media: m})
		}
	}

	// 构建正文 / 长推文 / X Article 归档对象（显式媒体序号链接只解析指定媒体）。
	var article *extractor.ArticleWork
	if t.index == 0 {
		article = buildArticleWork(t.post, t.canonical, tweet, authorName, authorHandle, attachments)
	}

	// 确定作品标题。
	title := ""
	if article != nil && article.Title != "" {
		title = article.Title
	} else {
		rawText := strings.TrimSpace(stripMediaShortURLs(tweet.Legacy.FullText, func() map[string]bool {
			m := map[string]bool{}
			for _, a := range attachments {
				if a.URL != "" {
					m[a.URL] = true
				}
			}
			return m
		}()))
		var paras []string
		if rawText != "" {
			paras = []string{rawText}
		}
		title = derivePostTitle(authorName, authorHandle, paras, t.post)
	}

	// 并行探测与构建各媒体附件（图片、直连 MP4 视频、GIF 动图）。
	items := make([]extractor.MediaItem, len(selected))
	errs := make([]error, len(selected))
	probeSlots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, att := range selected {
		wg.Add(1)
		go func(pos int, item indexedAttachment) {
			defer wg.Done()
			mediaItem, itemErr := e.buildNativeMediaItem(ctx, t, title, item.slot, item.media, probeSlots)
			items[pos] = mediaItem
			errs[pos] = itemErr
		}(i, att)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var (
		readyItems  []extractor.MediaItem
		unavailable = overflow
		firstErr    error
	)
	for i, it := range items {
		if errs[i] != nil || len(it.ProgressiveStreams) == 0 {
			unavailable++
			if firstErr == nil && errs[i] != nil {
				firstErr = errs[i]
			}
			continue
		}
		readyItems = append(readyItems, it)
	}

	// 若帖子无任何原生媒体且也无正文，检查是否存在卡片视频需要交由 yt-dlp 处理。
	if len(readyItems) == 0 && article == nil {
		if len(selected) > 0 && firstErr != nil {
			return nil, firstErr
		}
		if len(tweet.Card) > 2 && t.mediaKind != "photo" {
			return nil, errTweetCardVideo
		}
		if tweet.articleResult() != nil {
			return nil, fmt.Errorf("%w：该 X 文章当前仅返回摘要，未提供公开全文", extractor.ErrUnsupportedMedia)
		}
		return nil, fmt.Errorf("%w：此 X 帖子没有可下载的图片、视频或公开正文", extractor.ErrUnsupportedMedia)
	}

	info := &extractor.MediaInfo{
		SiteID:           SiteID,
		ID:               t.post,
		Title:            title,
		Author:           author,
		IsAnonymous:      true,
		SourceURL:        t.canonical,
		MediaItems:       readyItems,
		UnavailableMedia: unavailable,
		Article:          article,
	}

	if len(readyItems) > 0 {
		info.Type = readyItems[0].Type
		info.CoverURL = readyItems[0].CoverURL
	} else if article != nil {
		info.Type = extractor.MediaTypeDocument
		info.CoverURL = article.CoverURL
	}
	return info, nil
}

func (e *Extractor) buildNativeMediaItem(ctx context.Context, t target, title string, slot int, m gqlMedia, probeSlots chan struct{}) (extractor.MediaItem, error) {
	if !mediaIDPattern.MatchString(m.IDStr) {
		return extractor.MediaItem{}, fmt.Errorf("%w：X 媒体身份标识无效", extractor.ErrAPIDenied)
	}
	itemTitle := title
	if slot > 1 || t.index > 0 {
		itemTitle = fmt.Sprintf("%s %02d", title, slot)
	}
	switch m.Type {
	case "photo":
		return e.buildNativePhotoItem(ctx, t, itemTitle, slot, m, probeSlots)
	case "video", "animated_gif":
		return e.buildNativeVideoItem(ctx, t, itemTitle, slot, m, probeSlots)
	default:
		return extractor.MediaItem{}, fmt.Errorf("%w：暂不支持 X 媒体类型 %s", extractor.ErrUnsupportedMedia, m.Type)
	}
}

func (e *Extractor) buildNativePhotoItem(ctx context.Context, t target, title string, slot int, m gqlMedia, probeSlots chan struct{}) (extractor.MediaItem, error) {
	origURL, ext := pbsImageURL(m.MediaURLHTTPS, "orig")
	if origURL == "" {
		return extractor.MediaItem{}, fmt.Errorf("%w：X 图片地址无效", extractor.ErrAPIDenied)
	}
	previewURL, _ := pbsImageURL(m.MediaURLHTTPS, "medium")
	if previewURL == "" {
		previewURL = origURL
	}

	// 验证原图实际可访问性及大小；若 orig 不可用则明确回退到 large。
	chosenURL := origURL
	var size int64
	if ct, n, ok := e.headImage(ctx, origURL, probeSlots); ok {
		size = n
		if inferred := formatFromContentType(ct); inferred != "" {
			ext = inferred
		}
	} else {
		largeURL, largeExt := pbsImageURL(m.MediaURLHTTPS, "large")
		if largeURL == "" {
			return extractor.MediaItem{}, fmt.Errorf("%w：X 原图资源不可访问", extractor.ErrResourceExpired)
		}
		ct2, n2, ok2 := e.headImage(ctx, largeURL, probeSlots)
		if !ok2 {
			if ctx.Err() != nil {
				return extractor.MediaItem{}, ctx.Err()
			}
			return extractor.MediaItem{}, fmt.Errorf("%w：X 图片资源不可访问", extractor.ErrResourceExpired)
		}
		chosenURL = largeURL
		size = n2
		ext = largeExt
		if inferred := formatFromContentType(ct2); inferred != "" {
			ext = inferred
		}
	}

	mimeType := imageMIME(ext)
	if mimeType == "" {
		return extractor.MediaItem{}, fmt.Errorf("%w：不受支持的 X 图片格式", extractor.ErrUnsupportedMedia)
	}

	label := strings.ToUpper(ext)
	if m.OriginalInfo.Width > 0 && m.OriginalInfo.Height > 0 {
		label = fmt.Sprintf("%s · %d×%d", strings.ToUpper(ext), m.OriginalInfo.Width, m.OriginalInfo.Height)
	}
	streamKey := t.post + ":" + m.IDStr + ":img-" + ext
	stream := extractor.VideoStream{
		ID:              slot,
		StreamKey:       streamKey,
		QualityGroupKey: "img-" + ext,
		QualityLabel:    label,
		URL:             chosenURL,
		Container:       ext,
		MIMEType:        mimeType,
		Width:           m.OriginalInfo.Width,
		Height:          m.OriginalInfo.Height,
		Size:            size,
	}
	return extractor.MediaItem{
		ID:                 m.IDStr,
		PostID:             t.post,
		Index:              slot,
		Type:               extractor.MediaTypeImage,
		Title:              title,
		CoverURL:           previewURL,
		SourceURL:          t.canonical,
		ProgressiveStreams: []extractor.VideoStream{stream},
	}, nil
}

func (e *Extractor) headImage(ctx context.Context, raw string, probeSlots chan struct{}) (string, int64, bool) {
	if e.headImg != nil {
		return e.headImg(ctx, raw)
	}
	select {
	case probeSlots <- struct{}{}:
		defer func() { <-probeSlots }()
	case <-ctx.Done():
		return "", 0, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, raw, nil)
	if err != nil {
		return "", 0, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	resp, err := e.client.Do(req)
	if err != nil {
		return "", 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, false
	}
	ct := resp.Header.Get("Content-Type")
	if mt, _, err := mime.ParseMediaType(ct); err != nil || !strings.HasPrefix(strings.ToLower(mt), "image/") {
		return "", 0, false
	}
	return ct, max(int64(0), resp.ContentLength), true
}

func formatFromContentType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return ""
	}
	switch strings.ToLower(mt) {
	case "image/jpeg":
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

func (e *Extractor) buildNativeVideoItem(ctx context.Context, t target, title string, slot int, m gqlMedia, probeSlots chan struct{}) (extractor.MediaItem, error) {
	if m.VideoInfo == nil || len(m.VideoInfo.Variants) == 0 {
		return extractor.MediaItem{}, unsupported()
	}
	isAnimated := m.Type == "animated_gif"

	// 仅接受受信任的 video.twimg.com HTTPS 直连 MP4 变体。
	type variantCandidate struct {
		formatID string
		bitrate  int64
		rawURL   string
		parsed   *url.URL
		key      string
	}
	var candidates []variantCandidate
	seenKey := map[string]bool{}
	for _, v := range m.VideoInfo.Variants {
		if !strings.EqualFold(strings.TrimSpace(v.ContentType), "video/mp4") || !trustedURL(v.URL, "video.twimg.com") {
			continue
		}
		u, err := url.Parse(v.URL)
		if err != nil {
			continue
		}
		// 复用与 yt-dlp 一致的 formatID 和路径键，确保两条路线规格键语义完全统一。
		formatID := fmt.Sprintf("http-%d", v.Bitrate/1000)
		key := t.post + ":" + m.IDStr + ":" + formatID + ":" + u.EscapedPath()
		if seenKey[key] {
			continue
		}
		seenKey[key] = true
		candidates = append(candidates, variantCandidate{
			formatID: formatID,
			bitrate:  v.Bitrate,
			rawURL:   v.URL,
			parsed:   u,
			key:      key,
		})
	}
	if len(candidates) == 0 {
		return extractor.MediaItem{}, unsupported()
	}

	const rangeChunkSize = 10 << 20
	probed := make([]extractor.VideoStream, len(candidates))
	durations := make([]float64, len(candidates))
	var wg sync.WaitGroup
	for i, c := range candidates {
		wg.Add(1)
		go func(idx int, cand variantCandidate) {
			defer wg.Done()
			select {
			case probeSlots <- struct{}{}:
				defer func() { <-probeSlots }()
			case <-ctx.Done():
				return
			}
			p, n, hasRange, err := e.probe(ctx, cand.rawURL, nil)
			if err != nil {
				return
			}
			var (
				codec    string
				width    int
				height   int
				fps      float64
				hasAudio bool
			)
			for _, track := range p.Streams {
				switch track.Type {
				case "video":
					codec = track.Codec
					width = track.Width
					height = track.Height
					fps = frameRate(track.FrameRate)
				case "audio":
					hasAudio = true
				}
			}
			if codec == "" || (isAnimated && hasAudio) {
				return
			}
			if width <= 0 || height <= 0 {
				width, height = m.OriginalInfo.Width, m.OriginalInfo.Height
			}
			var chunkSize int64
			if hasRange && n > rangeChunkSize {
				chunkSize = rangeChunkSize
			}
			label := "MP4"
			if width > 0 && height > 0 {
				shortSide := min(width, height)
				label = fmt.Sprintf("%dp", shortSide)
				if fps >= 48 && fps <= 1000 {
					label += strconv.Itoa(int(math.Round(fps)))
				}
			}
			group := fmt.Sprintf("%dx%d@%g", width, height, fps)
			if width <= 0 || height <= 0 {
				group = cand.formatID
			}
			fpsLabel := ""
			if fps > 0 && fps <= 1000 {
				fpsLabel = strconv.FormatFloat(math.Round(fps*100)/100, 'f', -1, 64)
			}
			probed[idx] = extractor.VideoStream{
				ID:              idx,
				StreamKey:       cand.key,
				QualityGroupKey: group,
				QualityLabel:    label,
				URL:             cand.rawURL,
				Container:       "mp4",
				MIMEType:        "video/mp4",
				Width:           width,
				Height:          height,
				FrameRate:       fpsLabel,
				Codec:           codec,
				Bandwidth:       cand.bitrate,
				Size:            n,
				ChunkSize:       chunkSize,
				HasAudio:        hasAudio,
				Animated:        isAnimated,
			}
			durations[idx] = p.Seconds()
		}(i, c)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return extractor.MediaItem{}, err
	}

	var streams []extractor.VideoStream
	for _, s := range probed {
		if s.StreamKey != "" {
			streams = append(streams, s)
		}
	}
	if len(streams) == 0 {
		return extractor.MediaItem{}, fmt.Errorf("%w：X 直连媒体轨道探测失败，请检查 ffprobe 或网络", extractor.ErrUnsupportedMedia)
	}
	sort.SliceStable(streams, func(i, j int) bool {
		a, b := streams[i], streams[j]
		if shortA, shortB := min(a.Width, a.Height), min(b.Width, b.Height); shortA != shortB {
			return shortA > shortB
		}
		if a.Width*a.Height != b.Width*b.Height {
			return a.Width*a.Height > b.Width*b.Height
		}
		fpsA, _ := strconv.ParseFloat(a.FrameRate, 64)
		fpsB, _ := strconv.ParseFloat(b.FrameRate, 64)
		if fpsA != fpsB {
			return fpsA > fpsB
		}
		return a.Bandwidth > b.Bandwidth
	})

	duration := float64(m.VideoInfo.DurationMillis) / 1000.0
	if duration <= 0 || duration >= 86400 {
		duration = 0
		for _, s := range streams {
			if sec := durations[s.ID]; sec > 0 && sec < 86400 {
				duration = sec
				break
			}
		}
	}

	mediaType := extractor.MediaTypeVideo
	if isAnimated {
		mediaType = extractor.MediaTypeAnimated
	}
	cover := ""
	if IsCoverURL(m.MediaURLHTTPS) {
		cover = m.MediaURLHTTPS
	}
	return extractor.MediaItem{
		ID:                 m.IDStr,
		PostID:             t.post,
		Index:              slot,
		Type:               mediaType,
		Title:              title,
		CoverURL:           cover,
		DurationSeconds:    duration,
		SourceURL:          t.canonical,
		ProgressiveStreams: streams,
	}, nil
}

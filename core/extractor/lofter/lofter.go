package lofter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
)

const SiteID = "lofter"

var postPathRE = regexp.MustCompile(`^/post/([0-9a-fA-F]+)_([0-9a-fA-F]+)/?$`)

type LofterExtractor struct {
	credService   *auth.CredentialService
	apiURL        string
	collectionAPI string
}

func New(credService *auth.CredentialService) *LofterExtractor {
	return &LofterExtractor{
		credService:   credService,
		apiURL:        "https://api.lofter.com/oldapi/post/detail.api?product=lofter-android-7.9.10",
		collectionAPI: "https://api.lofter.com/v1.1/postCollection.api?product=lofter-android-7.6.12",
	}
}

func (e *LofterExtractor) SetAPIURL(u string) { e.apiURL = u }
func (e *LofterExtractor) SiteID() string     { return SiteID }

func (e *LofterExtractor) Match(raw string) bool {
	_, err := parseLofterIDs(raw)
	return err == nil || collectionID(raw) != ""
}

type postTarget struct {
	BlogID string
	PostID string
}

func parseLofterIDs(raw string) (postTarget, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !lofterPage(u) || u.Hostname() == "lofter.com" {
		return postTarget{}, extractor.ErrInvalidURL
	}
	m := postPathRE.FindStringSubmatch(u.Path)
	if m == nil {
		return postTarget{}, extractor.ErrInvalidURL
	}
	blog, blogErr := strconv.ParseUint(m[1], 16, 64)
	post, postErr := strconv.ParseUint(m[2], 16, 64)
	if blogErr != nil || postErr != nil || blog == 0 || post == 0 {
		return postTarget{}, extractor.ErrInvalidURL
	}
	return postTarget{strconv.FormatUint(blog, 10), strconv.FormatUint(post, 10)}, nil
}

func lofterPage(u *url.URL) bool {
	if u == nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Hostname() != u.Host {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "lofter.com" || strings.HasSuffix(host, ".lofter.com")
}

func CleanSource(raw string) string {
	if id := collectionID(raw); id != "" {
		return collectionURL(id)
	}
	if _, err := parseLofterIDs(raw); err != nil {
		return ""
	}
	u, _ := url.Parse(strings.TrimSpace(raw))
	return "https://" + strings.ToLower(u.Hostname()) + strings.TrimSuffix(u.Path, "/")
}

type blogInfo struct {
	ID   int64  `json:"blogId"`
	Name string `json:"blogName"`
	Nick string `json:"blogNickName"`
	Home string `json:"homePageUrl"`
}

type postDetails struct {
	ID           int64           `json:"id"`
	BlogID       int64           `json:"blogId"`
	Title        string          `json:"title"`
	Digest       string          `json:"digest"`
	Type         int             `json:"type"`
	PhotoLinks   json.RawMessage `json:"photoLinks"`
	Images       json.RawMessage `json:"images"`
	Content      string          `json:"content"`
	Caption      string          `json:"caption"`
	WordCount    int             `json:"wordCount"`
	PublishedAt  int64           `json:"publishTime"`
	CollectionID int64           `json:"collectionId"`
	Collection   *collectionMeta `json:"postCollection"`
	Source       string          `json:"blogPageUrl"`
	Permalink    string          `json:"permalink"`
	Blog         blogInfo        `json:"blogInfo"`
	NeedPay      bool            `json:"needPay"`
	Private      int             `json:"fansVipPrivate"`
	Published    *bool           `json:"isPublished"`
	Valid        int             `json:"valid"`
}

func (p postDetails) unavailable() bool {
	return p.NeedPay || p.Private != 0 || p.Valid != 0 || p.Published != nil && !*p.Published
}

func (p postDetails) title(id string) string {
	for _, value := range []string{p.Title, p.Digest} {
		if text := plainLabel(value); text != "" {
			const maxTitle = 100
			runes := []rune(text)
			if len(runes) > maxTitle {
				return string(runes[:maxTitle]) + "…"
			}
			return text
		}
	}
	return "LOFTER 作品 " + id
}

func (e *LofterExtractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	client, err := e.client(opt)
	if err != nil {
		return nil, err
	}
	if id := collectionID(raw); id != "" {
		return e.extractCollection(ctx, client, id, opt)
	}
	target, err := parseLofterIDs(raw)
	if err != nil {
		return nil, err
	}
	var response struct {
		Posts []json.RawMessage `json:"posts"`
	}
	if err := fetchAPI(ctx, client, e.apiURL, url.Values{
		"targetblogid": {target.BlogID}, "postid": {target.PostID},
	}, &response); err != nil {
		return nil, err
	}
	if len(response.Posts) == 0 {
		return nil, fmt.Errorf("%w: LOFTER 未返回作品", extractor.ErrAPIDenied)
	}
	var post postDetails
	if _, err := decodePost(response.Posts[0], &post); err != nil {
		return nil, fmt.Errorf("%w: LOFTER 作品结构无效", extractor.ErrAPIDenied)
	}
	if post.unavailable() || (post.ID != 0 && strconv.FormatInt(post.ID, 10) != target.PostID) ||
		(post.BlogID != 0 && strconv.FormatInt(post.BlogID, 10) != target.BlogID) {
		return nil, fmt.Errorf("%w: 当前 LOFTER 作品不可访问", extractor.ErrAPIDenied)
	}
	return post.media(target.PostID, CleanSource(raw), opt)
}

func decodePost(data json.RawMessage, post *postDetails) (bool, error) {
	var wrapper struct {
		Post         json.RawMessage `json:"post"`
		ShowFullText bool            `json:"showFullText"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return false, err
	}
	if len(wrapper.Post) > 0 {
		data = wrapper.Post
	}
	return wrapper.ShowFullText, json.Unmarshal(data, post)
}

func (e *LofterExtractor) client(opt extractor.ExtractOptions) (*http.Client, error) {
	if opt.RequireAuth && opt.AccountID == "" {
		return nil, extractor.ErrCredentialExpired
	}
	if opt.AccountID != "" {
		if e.credService == nil {
			return nil, extractor.ErrCredentialExpired
		}
		client, err := e.credService.GetClient(SiteID, opt.AccountID)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", extractor.ErrCredentialExpired, err)
		}
		return client, nil
	}
	if e.credService != nil {
		return e.credService.GetAnonymousClient(SiteID), nil
	}
	return &http.Client{Timeout: 25 * time.Second}, nil
}

func fetchAPI(ctx context.Context, client *http.Client, endpoint string, form url.Values, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("%w: 无法建立 LOFTER 请求", extractor.ErrNetworkFailed)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", extractor.ErrNetworkFailed, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err := apiStatus(resp.StatusCode)
		if errors.Is(err, ErrRateLimited) {
			retryAt, _ := http.ParseTime(resp.Header.Get("Retry-After"))
			if seconds, parseErr := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 32); parseErr == nil && seconds >= 0 {
				retryAt = time.Now().Add(time.Duration(seconds) * time.Second)
			}
			if !retryAt.IsZero() {
				return errors.Join(err, &RateLimitError{RetryAt: retryAt})
			}
		}
		return err
	}
	const limit = 8 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("%w: %w", extractor.ErrNetworkFailed, err)
	}
	var envelope struct {
		Meta struct {
			Status int `json:"status"`
		} `json:"meta"`
		Response json.RawMessage `json:"response"`
	}
	if len(body) > limit || json.Unmarshal(body, &envelope) != nil {
		return fmt.Errorf("%w: LOFTER 响应无效", extractor.ErrAPIDenied)
	}
	if envelope.Meta.Status != http.StatusOK {
		return apiStatus(envelope.Meta.Status)
	}
	if len(envelope.Response) == 0 || string(envelope.Response) == "null" || json.Unmarshal(envelope.Response, target) != nil {
		return fmt.Errorf("%w: LOFTER 数据无效", extractor.ErrAPIDenied)
	}
	return nil
}

var ErrRateLimited = errors.New("LOFTER 要求降低访问频率或稍后再试")

type RateLimitError struct{ RetryAt time.Time }

func (*RateLimitError) Error() string { return ErrRateLimited.Error() }

func apiStatus(status int) error {
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		return fmt.Errorf("%w: %w（状态 %d）", extractor.ErrNetworkFailed, ErrRateLimited, status)
	}
	cause := extractor.ErrAPIDenied
	if status >= 500 && status <= 599 {
		cause = extractor.ErrNetworkFailed
	} else if status == http.StatusGone {
		cause = extractor.ErrResourceExpired
	}
	return fmt.Errorf("%w: LOFTER 状态 %d", cause, status)
}

package bluesky

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"media-fetcher/core/extractor"
)

const SiteID = "bluesky"
const api = "https://public.api.bsky.app/xrpc/"

type Extractor struct {
	apiClient   *http.Client
	mediaClient *http.Client
}

func New() *Extractor {
	return &Extractor{
		apiClient:   clientFor(func(u *url.URL) bool { return u.Host == "public.api.bsky.app" }, 15*time.Second),
		mediaClient: clientFor(publicHTTPS, 20*time.Second),
	}
}

func (*Extractor) SiteID() string        { return SiteID }
func (*Extractor) Match(raw string) bool { _, err := parseURL(raw); return err == nil }

type moderationLabel struct {
	Val string
	Neg bool
}

type postView struct {
	URI    string
	Author struct {
		DID, Handle, DisplayName string
		Labels                   []moderationLabel
	}
	Labels []moderationLabel
	Record struct {
		Type      string          `json:"$type"`
		Text      string          `json:"text"`
		CreatedAt string          `json:"createdAt"`
		Facets    []richtextFacet `json:"facets"`
		Embed     *recordEmbed    `json:"embed"`
	}
	Embed *embedView
}

type dimensions struct{ Width, Height int }

type blob struct {
	Ref struct {
		Link string `json:"$link"`
	}
	MIMEType string
	Size     int64
}

type recordEmbed struct {
	Type          string `json:"$type"`
	Media         *recordEmbed
	Record        *recordEmbedRecord
	Images, Items []recordImage
	Video         blob
	AspectRatio   dimensions
	Presentation  string
	External      struct{ URI, Title, Description string }
}

type recordEmbedRecord struct {
	URI    string     `json:"uri"`
	CID    string     `json:"cid"`
	Record *recordRef `json:"record"`
}

type recordImage struct {
	Type        string `json:"$type"`
	Image       blob
	Alt         string
	AspectRatio dimensions
}

type viewImage struct {
	Type                       string `json:"$type"`
	Thumb, Thumbnail, Fullsize string
	Alt                        string
	AspectRatio                dimensions
}

type embedView struct {
	Type                                   string `json:"$type"`
	Media                                  *embedView
	Record                                 *viewRecordRef
	Images, Items                          []viewImage
	CID, Thumbnail, Playlist, Presentation string
	AspectRatio                            dimensions
	External                               struct{ URI, Title, Description, Thumb string }
}

var errNotFound = errors.New("Bluesky 帖子不存在或已删除")

func (e *Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	t, err := parseURL(raw)
	if err != nil {
		return nil, err
	}
	if opt.RequireAuth || opt.AccountID != "" {
		return nil, fmt.Errorf("%w：Bluesky 仅支持匿名访问", extractor.ErrAPIDenied)
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if !validDID(t.actor) {
		var identity struct{ DID string }
		err := readJSON(ctx, e.apiClient, api+"com.atproto.identity.resolveHandle?"+url.Values{"handle": {t.actor}}.Encode(), &identity)
		if errors.Is(err, errNotFound) {
			return nil, fmt.Errorf("%w：找不到此 Bluesky Handle", errNotFound)
		}
		if err != nil {
			return nil, err
		}
		if !validDID(identity.DID) {
			return nil, fmt.Errorf("%w：Bluesky 账号身份无效", extractor.ErrAPIDenied)
		}
		t.actor = identity.DID
	}
	var response struct {
		Thread struct {
			Type string `json:"$type"`
			Post postView
		}
	}
	query := url.Values{"uri": {t.uri()}, "depth": {"0"}, "parentHeight": {"0"}}
	if err := readJSON(ctx, e.apiClient, api+"app.bsky.feed.getPostThread?"+query.Encode(), &response); err != nil {
		return nil, err
	}
	if response.Thread.Type == "app.bsky.feed.defs#notFoundPost" {
		return nil, errNotFound
	}
	post := response.Thread.Post
	if response.Thread.Type != "app.bsky.feed.defs#threadViewPost" || post.URI != t.uri() || post.Author.DID != t.actor ||
		restrictsAnonymous(post.Labels) || restrictsAnonymous(post.Author.Labels) {
		return nil, fmt.Errorf("%w：帖子不可匿名访问或身份不匹配", extractor.ErrAPIDenied)
	}
	return e.extractMedia(ctx, t, post)
}

func restrictsAnonymous(labels []moderationLabel) bool {
	for _, l := range labels {
		if !l.Neg && (l.Val == "!no-unauthenticated" || l.Val == "!hide" || l.Val == "!takedown") {
			return true
		}
	}
	return false
}

func readJSON(ctx context.Context, client *http.Client, address string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return fmt.Errorf("%w：Bluesky 请求地址无效", extractor.ErrAPIDenied)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errNonPublicHost) {
			return fmt.Errorf("%w：Bluesky 服务未解析到允许的公网地址", extractor.ErrNetworkFailed)
		}
		return fmt.Errorf("%w：无法连接 Bluesky 服务", extractor.ErrNetworkFailed)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound {
			return errNotFound
		}
		if resp.StatusCode == http.StatusBadRequest {
			var body struct{ Error string }
			if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) == nil &&
				(body.Error == "InvalidRequest" && strings.Contains(address, "resolveHandle?") || body.Error == "NotFound") {
				return errNotFound
			}
		}
		return fmt.Errorf("%w：Bluesky 服务返回 HTTP %d", extractor.ErrAPIDenied, resp.StatusCode)
	}
	const maxJSON = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxJSON+1))
	if err != nil {
		return fmt.Errorf("%w：Bluesky 响应读取失败", extractor.ErrNetworkFailed)
	}
	if len(data) > maxJSON || json.Unmarshal(data, out) != nil {
		return fmt.Errorf("%w：Bluesky 响应无效", extractor.ErrAPIDenied)
	}
	return nil
}

func (e *Extractor) pdsEndpoint(ctx context.Context, did string) (string, error) {
	address := "https://plc.directory/" + did
	if host, ok := strings.CutPrefix(did, "did:web:"); ok {
		address = "https://" + host + "/.well-known/did.json"
	}
	u, err := url.Parse(address)
	if err != nil || !publicHTTPS(u) {
		return "", fmt.Errorf("%w：DID 文档地址不受支持", extractor.ErrAPIDenied)
	}
	var doc struct {
		ID      string
		Service []struct{ ID, Type, ServiceEndpoint string }
	}
	if err := readJSON(ctx, e.mediaClient, address, &doc); err != nil {
		if errors.Is(err, errNotFound) {
			return "", fmt.Errorf("%w：DID 文档不可用", extractor.ErrResourceExpired)
		}
		return "", err
	}
	if doc.ID == did {
		for _, service := range doc.Service {
			if service.Type != "AtprotoPersonalDataServer" ||
				(service.ID != "#atproto_pds" && service.ID != did+"#atproto_pds") {
				continue
			}
			u, err := url.Parse(service.ServiceEndpoint)
			if err == nil && publicHTTPS(u) && (u.Path == "" || u.Path == "/") && u.EscapedPath() == u.Path &&
				u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" {
				return "https://" + u.Host, nil
			}
		}
	}
	return "", fmt.Errorf("%w：DID 文档未提供有效 PDS", extractor.ErrAPIDenied)
}

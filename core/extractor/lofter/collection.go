package lofter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const collectionPath = "/front/blog/collection/share"
const CollectionLimit = 500
const pageSize = 15

func collectionID(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !lofterPage(u) || u.Scheme != "https" ||
		(u.Hostname() != "www.lofter.com" && u.Hostname() != "lofter.com") ||
		strings.TrimSuffix(u.Path, "/") != collectionPath {
		return ""
	}
	ids := u.Query()["collectionId"]
	if len(ids) != 1 {
		return ""
	}
	n, err := strconv.ParseInt(ids[0], 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != ids[0] {
		return ""
	}
	return ids[0]
}

func collectionURL(id string) string {
	return "https://www.lofter.com" + collectionPath + "?collectionId=" + id
}

type collectionMeta struct {
	ID          int64  `json:"id"`
	BlogID      int64  `json:"blogId"`
	Name        string `json:"name"`
	CoverURL    string `json:"coverUrl"`
	Description string `json:"description"`
	PostCount   int    `json:"postCount"`
}

func (c collectionMeta) coverURL() string {
	return httpguard.NormalizeCDN(c.CoverURL, CDNHost)
}

type collectionPage struct {
	Collection collectionMeta    `json:"collection"`
	Blog       blogInfo          `json:"blogInfo"`
	Items      []json.RawMessage `json:"items"`
}

func (e *LofterExtractor) extractCollection(ctx context.Context, client *http.Client, id string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	info := &extractor.MediaInfo{
		SiteID: SiteID, ID: id, Type: extractor.MediaTypeDocument, SourceURL: collectionURL(id),
		UsedAccountID: opt.AccountID, IsAnonymous: opt.AccountID == "",
		LofterCollection: &extractor.LofterCollection{},
	}
	result := info.LofterCollection
	seen := make(map[string]bool)
	for offset := 0; offset < CollectionLimit; offset += pageSize {
		var page collectionPage
		// 正序与官网分享页顺序一致。实际响应的 offset 固定为 -1，使用请求的条目偏移。
		err := fetchAPI(ctx, client, e.collectionAPI, url.Values{
			"method": {"getCollectionDetail"}, "offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(pageSize)}, "collectionid": {id}, "order": {"1"},
		}, &page)
		if err != nil {
			return nil, err
		}
		if strconv.FormatInt(page.Collection.ID, 10) != id || len(page.Items) > pageSize {
			return nil, fmt.Errorf("%w: 合集身份或分页异常", extractor.ErrAPIDenied)
		}
		if offset == 0 {
			info.Title, info.Author = plainLabel(page.Collection.Name), plainLabel(page.Blog.Nick)
			if info.Title == "" {
				info.Title = "LOFTER 合集 " + id
			}
			result.Description = plainLabel(page.Collection.Description)
			result.CoverURL = page.Collection.coverURL()
			result.Total = page.Collection.PostCount
			if result.Total < 0 || result.Total > CollectionLimit {
				return nil, fmt.Errorf("%w: 合集最多支持 %d 篇", extractor.ErrUnsupportedMedia, CollectionLimit)
			}
		}
		before := len(result.Works)
		for index, row := range page.Items {
			var post postDetails
			full, err := decodePost(row, &post)
			if err != nil {
				return nil, fmt.Errorf("%w: 合集作品结构无效", extractor.ErrAPIDenied)
			}
			item := collectionItem(post, page.Blog, offset+index, full)
			if seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			result.Works = append(result.Works, item)
		}
		if len(page.Items) < pageSize || offset+len(page.Items) >= result.Total {
			if len(result.Works) > result.Total {
				result.Total = len(result.Works)
			}
			return info, nil
		}
		if before == len(result.Works) {
			return nil, fmt.Errorf("%w: 合集分页没有前进", extractor.ErrAPIDenied)
		}
	}
	return nil, fmt.Errorf("%w: 合集分页超出上限", extractor.ErrUnsupportedMedia)
}

func collectionItem(post postDetails, blog blogInfo, index int, full bool) extractor.LofterCollectionItem {
	id := strconv.FormatInt(post.ID, 10)
	if post.ID <= 0 {
		id = "unavailable-" + strconv.Itoa(index+1)
	}
	source := CleanSource(post.Source)
	if source == "" && post.Permalink != "" {
		host := post.Blog.Name
		if host == "" && post.BlogID == blog.ID {
			host = blog.Name
		}
		source = CleanSource("https://" + host + ".lofter.com/post/" + post.Permalink)
	}
	target, err := parseLofterIDs(source)
	item := extractor.LofterCollectionItem{
		ID: id, Title: post.title(id), SourceURL: source, WordCount: post.WordCount,
		Unavailable: post.unavailable() || err != nil || target.PostID != id ||
			(post.BlogID > 0 && target.BlogID != strconv.FormatInt(post.BlogID, 10)),
	}
	switch post.Type {
	case 1:
		item.Kind = "article"
	case 2, 5:
		item.Kind = "image"
	default:
		item.Unavailable = true
	}
	if item.Unavailable {
		item.SourceURL = ""
	} else {
		item.ImageCount = collectionImageCount(post, full)
	}
	return item
}

// 列表只采用独立图片清单和已标明完整的正文。firstImageUrl 仅供平台展示。
func collectionImageCount(post postDetails, full bool) *int {
	urls := make(map[string]int)
	addImage := func(raw string) int {
		if normalized := ImageURL(raw); normalized != "" {
			if urls[normalized] == 0 {
				urls[normalized] = len(urls) + 1
			}
			return urls[normalized]
		}
		return 0
	}
	switch post.Type {
	case 1:
		if !full || strings.TrimSpace(post.Content) == "" {
			return nil
		}
	case 2, 5:
		raw := post.PhotoLinks
		if post.Type == 5 {
			raw = post.Images
		}
		photos, err := photoURLs(raw)
		if err != nil || len(photos) == 0 {
			return nil
		}
		for _, addr := range photos {
			addImage(addr)
		}
	}
	if full {
		body := post.Content
		if post.Type != 1 && strings.TrimSpace(body) == "" {
			body = post.Caption
		}
		if _, err := parseContent(body, addImage); err != nil {
			return nil
		}
	}
	count := len(urls)
	return &count
}

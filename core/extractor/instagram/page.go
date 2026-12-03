package instagram

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/net/html"
	"media-fetcher/core/extractor"
)

type candidate struct {
	URL           string
	Width, Height int
}

type postNode struct {
	Code      string
	PK        json.Number
	MediaType int     `json:"media_type"`
	Width     int     `json:"original_width"`
	Height    int     `json:"original_height"`
	Duration  float64 `json:"video_duration"`
	HasAudio  *bool   `json:"has_audio"`
	Caption   struct{ Text string }
	User      struct {
		Username  string
		IsPrivate bool `json:"is_private"`
	}
	Carousel   []postNode                       `json:"carousel_media"`
	Videos     []candidate                      `json:"video_versions"`
	DASH       string                           `json:"video_dash_manifest"`
	DisplayURL string                           `json:"display_uri"`
	Images     struct{ Candidates []candidate } `json:"image_versions2"`
}

func (n postNode) mediaID() string {
	if shortcode.MatchString(n.Code) {
		return n.Code
	}
	if mediaPK.MatchString(string(n.PK)) {
		return "pk:" + string(n.PK)
	}
	return ""
}

func publicPost(body []byte, code string) (*postNode, error) {
	z := html.NewTokenizer(bytes.NewReader(body))
	z.SetMaxBuf(maxPage)
	isJSON := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return nil, fmt.Errorf("%w：Instagram 页面没有目标帖子的公开媒体数据", extractor.ErrUnsupportedMedia)
		case html.StartTagToken:
			tag := z.Token()
			isJSON = false
			if tag.Data == "script" {
				for _, a := range tag.Attr {
					isJSON = isJSON || a.Key == "type" && a.Val == "application/json"
				}
			}
		case html.EndTagToken:
			isJSON = false
		case html.TextToken:
			raw := z.Raw()
			if !isJSON || !bytes.Contains(raw, []byte("xig_polaris_media")) {
				continue
			}
			isJSON = false
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			var parsed any
			if dec.Decode(&parsed) == nil {
				if node, gated := findPost(parsed, code); node != nil || gated {
					if gated || node.User.IsPrivate {
						return nil, fmt.Errorf("%w：Instagram 限制了该帖子的匿名访问", extractor.ErrAPIDenied)
					}
					return node, nil
				}
			}
		}
	}
}

func findPost(value any, code string) (*postNode, bool) {
	switch v := value.(type) {
	case map[string]any:
		if root, ok := v["xig_polaris_media"].(map[string]any); ok && root["code"] == code {
			if exposed, ok := root["if_not_gated_logged_out"]; ok {
				if exposed == nil {
					return nil, true
				}
				data, err := json.Marshal(exposed)
				var node postNode
				if err == nil && json.Unmarshal(data, &node) == nil && node.Code == code {
					return &node, false
				}
			}
		}
		for _, child := range v {
			if n, gated := findPost(child, code); n != nil || gated {
				return n, gated
			}
		}
	case []any:
		for _, child := range v {
			if n, gated := findPost(child, code); n != nil || gated {
				return n, gated
			}
		}
	}
	return nil, false
}

func postItems(post *postNode) ([]postNode, error) {
	if post.MediaType != 8 {
		return []postNode{*post}, nil
	}
	if len(post.Carousel) == 0 || len(post.Carousel) > 20 {
		return nil, fmt.Errorf("%w：Instagram 轮播数量不受支持", extractor.ErrUnsupportedMedia)
	}
	return post.Carousel, nil
}

func postTitle(n *postNode) string {
	title := strings.Join(strings.Fields(n.Caption.Text), " ")
	if r := []rune(title); len(r) > 120 {
		title = string(r[:120])
	}
	if title == "" {
		return n.Code
	}
	return title
}

func firstError(err, next error) error {
	if err == nil || errors.Is(next, extractor.ErrAPIDenied) {
		return next
	}
	return err
}

package lofter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"media-fetcher/core/extractor"
)

func plainLabel(value string) string {
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(value), root)
	if err != nil {
		return ""
	}
	var text strings.Builder
	for _, node := range nodes {
		appendText(&text, node)
	}
	return strings.Join(strings.Fields(text.String()), " ")
}

func appendText(dst *strings.Builder, n *html.Node) {
	if n.Type == html.TextNode {
		dst.WriteString(n.Data)
		return
	}
	if n.Type == html.ElementNode {
		switch n.Data {
		case "script", "style", "iframe", "form", "nav", "footer", "aside", "noscript", "template", "object", "svg":
			return
		case "br":
			dst.WriteByte('\n')
			return
		}
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		appendText(dst, child)
	}
}

func photoURLs(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, err
		}
		if strings.TrimSpace(value) == "" {
			return nil, nil
		}
		raw = []byte(value)
	}
	var data []struct {
		Original string `json:"orign"`
		Raw      string `json:"raw"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	var result []string
	for _, image := range data {
		value := image.Original
		if value == "" {
			value = image.Raw
		}
		if value != "" {
			result = append(result, value)
		}
	}
	return result, nil
}

func (p postDetails) media(id, source string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	media := &extractor.MediaInfo{
		ID: id, SiteID: SiteID, Title: p.title(id), Author: plainLabel(p.Blog.Nick), SourceURL: source,
		UsedAccountID: opt.AccountID, IsAnonymous: opt.AccountID == "",
	}
	work := &extractor.LofterWork{PublishedAt: p.PublishedAt, Paragraphs: []string{}}
	if p.CollectionID > 0 && p.Collection != nil && p.Collection.ID == p.CollectionID {
		work.CollectionURL = collectionURL(strconv.FormatInt(p.CollectionID, 10))
		work.CollectionCoverURL = p.Collection.coverURL()
	}
	media.LofterWork = work
	body := p.Content
	var photos json.RawMessage
	switch p.Type {
	case 1:
		media.Type = extractor.MediaTypeDocument
	case 2, 5:
		media.Type = extractor.MediaTypeImage
		photos = p.PhotoLinks
		if p.Type == 5 {
			photos = p.Images
		}
		if strings.TrimSpace(body) == "" {
			body = p.Caption
		}
	default:
		return nil, fmt.Errorf("%w: LOFTER 作品类型 %d", extractor.ErrUnsupportedMedia, p.Type)
	}
	imageIndices := make(map[string]int)
	addImage := func(raw string) int {
		key := strings.TrimSpace(raw)
		if normalized := ImageURL(key); normalized != "" {
			key = normalized
		}
		if i := imageIndices[key]; i != 0 {
			return i
		}
		i := len(media.Images) + 1
		media.Images = append(media.Images, imageItem(i, key))
		imageIndices[key] = i
		return i
	}
	root, err := parseContent(body, addImage)
	if err != nil {
		return nil, fmt.Errorf("%w: LOFTER 正文无效", extractor.ErrAPIDenied)
	}
	links, err := photoURLs(photos)
	if err != nil {
		return nil, fmt.Errorf("%w: LOFTER 图片列表无效", extractor.ErrAPIDenied)
	}
	for _, raw := range links {
		count := len(media.Images)
		index := addImage(raw)
		if len(media.Images) > count {
			root.AppendChild(imageNode(index, ""))
		}
	}
	paragraphs := TextParagraphs(root)
	// 向弹窗提供足够的正文前缀，实际可见行数由视口决定。
	remaining := 6000
	for _, p := range paragraphs {
		end := len(p)
		for index, ch := range p {
			if remaining > 0 {
				remaining--
			} else if end == len(p) {
				end = index
				work.Truncated = true
			}
			if !unicode.IsSpace(ch) {
				work.WordCount++
			}
		}
		if end > 0 {
			work.Paragraphs = append(work.Paragraphs, p[:end])
		}
	}
	if len(paragraphs) == 0 && len(media.Images) == 0 {
		return nil, fmt.Errorf("%w: LOFTER 作品没有正文或图片", extractor.ErrUnsupportedMedia)
	}
	for _, img := range media.Images {
		if img.URL != "" {
			media.CoverURL = img.URL
			break
		}
	}
	if media.Type == extractor.MediaTypeImage && len(media.Images) == 0 {
		media.Type = extractor.MediaTypeDocument
	}
	var out bytes.Buffer
	for n := root.FirstChild; n != nil; n = n.NextSibling {
		if err := html.Render(&out, n); err != nil {
			return nil, err
		}
	}
	work.HTML = out.String()
	return media, nil
}

func parseContent(body string, addImage func(string) int) (*html.Node, error) {
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(body), root)
	if err != nil {
		return nil, err
	}
	for _, node := range nodes {
		copyContent(root, node, addImage)
	}
	return root, nil
}

func imageNode(index int, alt string) *html.Node {
	return &html.Node{Type: html.ElementNode, Data: "img", DataAtom: atom.Img, Attr: []html.Attribute{
		{Key: "data-image", Val: strconv.Itoa(index)}, {Key: "alt", Val: alt},
	}}
}

func copyContent(parent, n *html.Node, addImage func(string) int) {
	switch n.Type {
	case html.TextNode:
		parent.AppendChild(&html.Node{Type: html.TextNode, Data: n.Data})
		return
	case html.ElementNode:
		if n.Namespace != "" {
			return
		}
	default:
		return
	}
	var target *html.Node
	switch n.Data {
	case "script", "style", "iframe", "form", "nav", "footer", "aside", "noscript", "template", "object", "embed", "svg", "video", "audio", "button", "input":
		return
	case "img":
		raw := attribute(n, "data-src")
		if raw == "" {
			raw = attribute(n, "src")
		}
		if raw != "" {
			parent.AppendChild(imageNode(addImage(raw), attribute(n, "alt")))
		}
		return
	case "p", "div", "section", "article", "br", "h1", "h2", "h3", "h4", "h5", "h6", "strong", "b", "em", "i", "u", "del", "s", "blockquote", "ul", "ol", "li", "hr", "a", "pre", "code", "figure", "figcaption":
		target = &html.Node{Type: html.ElementNode, Data: n.Data, DataAtom: n.DataAtom}
		if n.Data == "a" {
			u, err := url.Parse(strings.TrimSpace(attribute(n, "href")))
			if err == nil && u.Fragment != "" && strings.HasPrefix(u.String(), "#") {
				target.Attr = []html.Attribute{{Key: "href", Val: u.String()}}
			} else if err == nil && u.User == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" {
				target.Attr = []html.Attribute{{Key: "href", Val: u.String()}, {Key: "rel", Val: "noreferrer noopener"}}
			}
		}
		if id := attribute(n, "id"); id != "" && len(id) <= 1024 {
			target.Attr = append(target.Attr, html.Attribute{Key: "id", Val: id})
		}
		parent.AppendChild(target)
	default:
		target = parent
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		copyContent(target, child, addImage)
	}
}

func attribute(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}

// TextParagraphs 保留正文段落与显式换行，同时省略图片和 HTML 标签。
func TextParagraphs(root *html.Node) []string {
	var result []string
	var text strings.Builder
	flush := func() {
		lines := strings.Split(text.String(), "\n")
		for i, line := range lines {
			lines[i] = strings.TrimSpace(line)
		}
		if p := strings.TrimSpace(strings.Join(lines, "\n")); p != "" {
			result = append(result, p)
		}
		text.Reset()
	}
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.TextNode {
			text.WriteString(n.Data)
			return
		}
		block := false
		switch n.Data {
		case "img":
			return
		case "br":
			text.WriteByte('\n')
			return
		case "p", "div", "section", "article", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "li", "hr", "pre", "figure", "figcaption":
			block = true
		}
		if block {
			flush()
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
		if block {
			flush()
		}
	}
	visit(root)
	flush()
	return result
}

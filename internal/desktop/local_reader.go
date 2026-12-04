package desktop

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"media-fetcher/core/ebook"
)

const maxReaderText = 8 << 20

type ReaderSection struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Level int    `json:"level"`
}

type LocalDocument struct {
	HTML     string          `json:"html"`
	Sections []ReaderSection `json:"sections"`
}

func supportedDocument(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".txt", ".md", ".markdown", ".html", ".htm", ".docx", ".epub":
		return true
	}
	return false
}

func (s *DesktopService) ReadLocalDocument(token string) (LocalDocument, error) {
	s.viewerMu.Lock()
	session := s.localSessionLocked(token)
	if session == nil || session.record.Kind != "document" {
		s.viewerMu.Unlock()
		return LocalDocument{}, errors.New("阅读权限已失效，请重新打开作品")
	}
	record, primary := session.record, session.assets[0]
	s.viewerMu.Unlock()
	file, err := s.openSessionAsset(session, primary)
	if err != nil {
		return LocalDocument{}, err
	}
	defer s.closeSessionAsset(session, file)

	assets := []localAsset{primary}
	imageURLs := make(map[string]string)
	var source string
	ext := strings.ToLower(filepath.Ext(record.FinalPath))
	if ext == ".docx" {
		info, err := file.Stat()
		if err != nil {
			return LocalDocument{}, errors.New("无法读取 DOCX 文件")
		}
		var images map[string]localAsset
		source, images, err = readWordArchive(file, info.Size())
		if err != nil {
			return LocalDocument{}, err
		}
		for _, name := range slices.Sorted(maps.Keys(images)) {
			img := images[name]
			img.recordID = record.ID
			imageURLs[name] = viewerURL(token, len(assets))
			assets = append(assets, img)
		}
	} else {
		raw, err := io.ReadAll(io.LimitReader(file, maxReaderText+1))
		if err != nil || len(raw) > maxReaderText {
			return LocalDocument{}, errors.New("文档无法读取或超过 8 MiB")
		}
		raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
		if !utf8.Valid(raw) {
			return LocalDocument{}, errors.New("文档不是有效的 UTF-8 文本")
		}
		switch ext {
		case ".txt":
			source = textDocument(string(raw))
		case ".md", ".markdown":
			var out bytes.Buffer
			if err := goldmark.Convert(raw, &out); err != nil {
				return LocalDocument{}, errors.New("Markdown 文档无法解析")
			}
			source = out.String()
		case ".html", ".htm":
			source = string(raw)
		default:
			return LocalDocument{}, errors.New("此格式暂不支持应用内阅读")
		}
		for _, name := range slices.Sorted(maps.Keys(record.BundleResources)) {
			if img, ok := bundleImage(record, name); ok {
				imageURLs[name] = viewerURL(token, len(assets))
				assets = append(assets, img)
			}
		}
	}
	document, err := cleanReaderDocument(source, imageURLs)
	if err != nil {
		return LocalDocument{}, err
	}
	s.viewerMu.Lock()
	defer s.viewerMu.Unlock()
	if s.viewerSessions[token] != session || session.ctx.Err() != nil {
		return LocalDocument{}, errors.New("阅读权限已失效，请重新打开作品")
	}
	session.assets = assets
	return document, nil
}

func textDocument(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var out strings.Builder
	var paragraph []string
	flush := func() {
		if len(paragraph) != 0 {
			out.WriteString("<p>" + strings.Join(paragraph, "<br>") + "</p>")
			paragraph = paragraph[:0]
		}
	}
	for line := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(line) == "" {
			flush()
		} else {
			paragraph = append(paragraph, html.EscapeString(line))
		}
	}
	flush()
	return out.String()
}

func validReaderLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Opaque == "" && u.User == nil && u.Hostname() != "" &&
		(u.Scheme == "https" || u.Scheme == "http") && !strings.ContainsAny(raw, "\r\n\\")
}

func cleanReaderDocument(source string, imageURLs map[string]string) (LocalDocument, error) {
	return renderLocalDocument(source, func(raw string) string {
		rel, err := url.PathUnescape(strings.TrimPrefix(raw, "./"))
		if err != nil {
			return ""
		}
		return imageURLs[rel]
	}, nil)
}

func renderLocalDocument(source string, imageURL func(string) string, bookLink func(string) []html.Attribute) (LocalDocument, error) {
	if len(source) > maxReaderText*2 {
		return LocalDocument{}, errors.New("正文内容过大，请使用系统程序打开")
	}
	parsed, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return LocalDocument{}, errors.New("正文无法解析")
	}
	out := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	result := LocalDocument{Sections: []ReaderSection{}}
	anchors := make(map[string]bool)
	var copyNode func(*html.Node, *html.Node, int)
	copyNode = func(parent, node *html.Node, depth int) {
		if bookLink != nil && depth > 128 {
			return
		}
		if node.Type == html.TextNode {
			parent.AppendChild(&html.Node{Type: html.TextNode, Data: node.Data})
			return
		}
		if node.Type != html.DocumentNode && (node.Type != html.ElementNode || node.Namespace != "") {
			return
		}
		next := parent
		switch node.Data {
		case "head", "script", "style", "iframe", "frame", "form", "input", "button", "object", "embed", "template", "noscript", "audio", "video", "svg", "canvas", "nav":
			return
		case "p", "section", "article", "div", "h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "li", "strong", "em", "b", "i", "s", "del", "blockquote", "br", "hr", "code", "pre", "figure", "figcaption", "table", "thead", "tbody", "tr", "th", "td", "a", "img":
			next = &html.Node{Type: html.ElementNode, Data: node.Data, DataAtom: node.DataAtom}
			switch node.Data {
			case "img":
				src := imageURL(readerAttribute(node, "src"))
				if src == "" {
					parent.AppendChild(&html.Node{Type: html.TextNode, Data: "[图片不可用]"})
					return
				}
				next.Attr = []html.Attribute{{Key: "src", Val: src}, {Key: "alt", Val: readerAttribute(node, "alt")}, {Key: "loading", Val: "lazy"}}
				if bookLink != nil {
					width, _ := strconv.Atoi(readerAttribute(node, "width"))
					height, _ := strconv.Atoi(readerAttribute(node, "height"))
					if width > 0 && height > 0 && width <= ebook.MaxImageDimension && height <= ebook.MaxImageDimension && height <= ebook.MaxImagePixels/width {
						next.Attr = append(next.Attr, html.Attribute{Key: "width", Val: strconv.Itoa(width)}, html.Attribute{Key: "height", Val: strconv.Itoa(height)})
					}
				}
			case "a":
				href := readerAttribute(node, "href")
				if bookLink != nil && href != "" {
					next.Attr = bookLink(href)
				}
				if len(next.Attr) == 0 && validReaderLink(href) {
					next.Attr = []html.Attribute{{Key: "href", Val: "#"}, {Key: "data-reader-link", Val: href}}
				}
			}
			parent.AppendChild(next)
		}
		if bookLink != nil {
			if id := readerAttribute(node, "id"); id != "" && len(id) <= 1024 && !anchors[id] {
				anchors[id] = true
				anchor := html.Attribute{Key: "id", Val: bookAnchor(id)}
				if next == parent {
					marker := &html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span, Attr: []html.Attribute{anchor}}
					parent.AppendChild(marker)
				} else {
					next.Attr = append(next.Attr, anchor)
				}
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			copyNode(next, child, depth+1)
		}
		if bookLink == nil && next != parent && len(next.Data) == 2 && next.Data[0] == 'h' && next.Data[1] >= '1' && next.Data[1] <= '6' {
			var label strings.Builder
			var addText func(*html.Node)
			addText = func(n *html.Node) {
				if n.Type == html.TextNode {
					label.WriteString(n.Data)
				}
				for child := n.FirstChild; child != nil; child = child.NextSibling {
					addText(child)
				}
			}
			addText(next)
			if title := strings.TrimSpace(label.String()); title != "" {
				id := "chapter-" + strconv.Itoa(len(result.Sections)+1)
				next.Attr = append(next.Attr, html.Attribute{Key: "id", Val: id})
				result.Sections = append(result.Sections, ReaderSection{ID: id, Title: title, Level: int(next.Data[1] - '0')})
			}
		}
	}
	copyNode(out, parsed, 0)
	var body strings.Builder
	if err := html.Render(&body, out); err != nil {
		return LocalDocument{}, err
	}
	result.HTML = body.String()
	return result, nil
}

func readerAttribute(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Key == key && attr.Namespace == "" {
			return attr.Val
		}
	}
	return ""
}

package booksource

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var selectorPart = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9-]*)?(?:[.#][a-zA-Z_][a-zA-Z0-9_-]*)*$`)

func validSelector(raw string) bool {
	parts := strings.Fields(raw)
	if len(raw) > 128 || len(parts) == 0 || len(parts) > 4 {
		return false
	}
	for _, part := range parts {
		if !selectorPart.MatchString(part) {
			return false
		}
	}
	return true
}

func attribute(n *html.Node, key string) string {
	if n != nil {
		for _, a := range n.Attr {
			if a.Key == key && a.Namespace == "" {
				return a.Val
			}
		}
	}
	return ""
}

func simpleMatch(n *html.Node, part string) bool {
	if n == nil || n.Type != html.ElementNode || n.Namespace != "" {
		return false
	}
	end := strings.IndexAny(part, ".#")
	if end < 0 {
		return strings.EqualFold(n.Data, part)
	}
	if end > 0 && !strings.EqualFold(n.Data, part[:end]) {
		return false
	}
	classes := " " + strings.Join(strings.Fields(attribute(n, "class")), " ") + " "
	for part = part[end:]; part != ""; {
		end = strings.IndexAny(part[1:], ".#")
		if end < 0 {
			end = len(part) - 1
		}
		value := part[1 : end+1]
		if part[0] == '#' && attribute(n, "id") != value || part[0] == '.' && !strings.Contains(classes, " "+value+" ") {
			return false
		}
		part = part[end+1:]
	}
	return true
}

func matches(n *html.Node, raw string) bool {
	parts := strings.Fields(raw)
	if len(parts) == 0 || !simpleMatch(n, parts[len(parts)-1]) {
		return false
	}
	for i := len(parts) - 2; i >= 0; i-- {
		n = n.Parent
		for n != nil && !simpleMatch(n, parts[i]) {
			n = n.Parent
		}
		if n == nil {
			return false
		}
	}
	return true
}

func first(root *html.Node, rule string) *html.Node {
	if rule == "" {
		return nil
	}
	if matches(root, rule) {
		return root
	}
	for n := range root.Descendants() {
		if matches(n, rule) {
			return n
		}
	}
	return nil
}

func label(root *html.Node, limit int) string {
	if root == nil {
		return ""
	}
	var text strings.Builder
	for n := range root.Descendants() {
		if n.Type != html.TextNode {
			continue
		}
		text.WriteString(n.Data[:min(len(n.Data), limit-text.Len())])
		if text.Len() >= limit {
			break
		}
	}
	value := text.String()
	for !utf8.ValidString(value) && len(value) > 0 {
		value = value[:len(value)-1]
	}
	return strings.Join(strings.Fields(value), " ")
}

func excluded(n *html.Node, rules []string) bool {
	for _, rule := range rules {
		if matches(n, rule) {
			return true
		}
	}
	return false
}

func copyText(dst, n *html.Node, depth int, exclude []string) int {
	if depth > 96 {
		return 0
	}
	if n.Type == html.TextNode {
		dst.AppendChild(&html.Node{Type: html.TextNode, Data: n.Data})
		if strings.TrimSpace(n.Data) != "" {
			return len(n.Data)
		}
		return 0
	}
	if n.Type != html.ElementNode || n.Namespace != "" {
		return 0
	}
	if excluded(n, exclude) {
		return 0
	}
	switch n.Data {
	case "script", "style", "iframe", "form", "input", "button", "object", "embed", "nav", "audio", "video", "template", "noscript":
		return 0
	case "dl":
		node := &html.Node{Type: html.ElementNode, Data: "blockquote", DataAtom: atom.Blockquote}
		dst.AppendChild(node)
		dst = node
	case "dt", "dd":
		node := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
		dst.AppendChild(node)
		dst = node
	case "p", "section", "article", "div", "h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "li", "strong", "em", "b", "i", "s", "del", "blockquote", "br", "hr", "code", "pre", "table", "thead", "tbody", "tr", "td", "th", "ruby", "rt", "rp", "sub", "sup":
		node := &html.Node{Type: html.ElementNode, Data: n.Data, DataAtom: n.DataAtom}
		dst.AppendChild(node)
		dst = node
	}
	size := 0
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		size += copyText(dst, child, depth+1, exclude)
	}
	return size
}

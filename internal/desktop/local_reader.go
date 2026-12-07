package desktop

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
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
		decoded, err := decodeReaderText(raw)
		if err != nil {
			return LocalDocument{}, err
		}
		switch ext {
		case ".txt":
			source = textDocument(string(decoded))
		case ".md", ".markdown":
			var out bytes.Buffer
			if err := goldmark.Convert(decoded, &out); err != nil {
				return LocalDocument{}, errors.New("Markdown 文档无法解析")
			}
			source = out.String()
		case ".html", ".htm":
			source = string(decoded)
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

// decodeReaderText 自动识别并解码 UTF-8（含 BOM）、UTF-16 LE/BE（含 BOM）及中文常见的 GB18030/GBK 文本，
// 同时拒绝包含空字节的伪装二进制文件。
func decodeReaderText(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	// 1. 显式 UTF-8 BOM
	if bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		trimmed := raw[3:]
		if bytes.IndexByte(trimmed, 0) < 0 && utf8.Valid(trimmed) {
			return trimmed, nil
		}
		raw = trimmed
	}
	// 2. 显式 UTF-16 LE / BE BOM
	if bytes.HasPrefix(raw, []byte{0xff, 0xfe}) {
		decoded, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(raw)
		if err != nil || !utf8.Valid(decoded) || bytes.IndexByte(decoded, 0) >= 0 {
			return nil, errors.New("UTF-16 文档无法解码，请使用系统程序打开")
		}
		return decoded, nil
	}
	if bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
		decoded, err := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewDecoder().Bytes(raw)
		if err != nil || !utf8.Valid(decoded) || bytes.IndexByte(decoded, 0) >= 0 {
			return nil, errors.New("UTF-16 文档无法解码，请使用系统程序打开")
		}
		return decoded, nil
	}
	// 3. 无 BOM 合法 UTF-8（不含 NUL 字节）
	if bytes.IndexByte(raw, 0) < 0 && utf8.Valid(raw) {
		return raw, nil
	}
	// 4. 拒绝明显二进制文件（无 UTF-16 BOM 却包含 NUL 字节）
	if bytes.IndexByte(raw, 0) >= 0 {
		return nil, errors.New("文档包含非文本内容，暂不支持应用内阅读")
	}
	// 5. 中文常见 GB18030（兼容 GBK / GB2312）自动解码
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	if err != nil || !utf8.Valid(decoded) || bytes.IndexByte(decoded, 0) >= 0 {
		return nil, errors.New("文档编码无法识别，请使用系统程序打开")
	}
	// 核对替换字符比例，避免把无法识别的乱码或损坏文件强行渲染成乱码
	totalRunes := 0
	badRunes := 0
	for _, r := range string(decoded) {
		totalRunes++
		if r == utf8.RuneError {
			badRunes++
		}
	}
	if totalRunes > 0 && badRunes*20 > totalRunes {
		return nil, errors.New("文档编码无法识别，请使用系统程序打开")
	}
	return decoded, nil
}

var (
	txtVolumeHeadingRe  = regexp.MustCompile(`^(?:第[0-9０-９一二三四五六七八九十百千万零〇两]+[卷部篇册]|卷[0-9０-９一二三四五六七八九十百千万零〇两]+)(?:[\s　:：.、\-—·【\[(（].*)?$`)
	txtChapterHeadingRe = regexp.MustCompile(`^(?:(?:第[0-9０-９一二三四五六七八九十百千万零〇两]+[章节回集幕折话])|(?:序章?|楔子|引子|前言|后记|尾声|终章|完本感言|番外(?:[\s　]*[0-9０-９一二三四五六七八九十百]+)?)|(?i:(?:Chapter|Prologue|Epilogue|Part)\s+[0-9IVXivx]+))(?:[\s　:：.、\-—·【\[(（].*)?$`)
)

func classifyTXTHeading(line string) string {
	trimmed := strings.TrimSpace(line)
	runes := []rune(trimmed)
	if len(runes) < 2 || len(runes) > 64 {
		return ""
	}
	// 排除典型对白与正文叙述句，避免误把正文句子当作章节目录
	switch runes[0] {
	case '“', '”', '‘', '「', '『', '"', '\'':
		return ""
	}
	switch runes[len(runes)-1] {
	case '。', '，', '、', '；', '”', '」', '』', '"', ',':
		return ""
	}
	if strings.HasSuffix(trimmed, "——") || strings.HasSuffix(trimmed, "……") {
		return ""
	}
	if txtVolumeHeadingRe.MatchString(trimmed) {
		return "h1"
	}
	if txtChapterHeadingRe.MatchString(trimmed) {
		return "h2"
	}
	return ""
}

func textDocument(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")

	// 仅当整篇识别到至少 2 个规范章节/分卷标题时才启用自动目录，避免污染普通短文本
	headingCount := 0
	for _, line := range lines {
		if classifyTXTHeading(line) != "" {
			headingCount++
			if headingCount >= 2 {
				break
			}
		}
	}
	detectHeadings := headingCount >= 2

	var out strings.Builder
	var paragraph []string
	flush := func() {
		if len(paragraph) != 0 {
			out.WriteString("<p>" + strings.Join(paragraph, "<br>") + "</p>")
			paragraph = paragraph[:0]
		}
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		if detectHeadings {
			if tag := classifyTXTHeading(trimmed); tag != "" {
				flush()
				out.WriteString("<" + tag + ">" + html.EscapeString(trimmed) + "</" + tag + ">")
				continue
			}
		}
		paragraph = append(paragraph, html.EscapeString(line))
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
	if len(source) > maxReaderText*3 {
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

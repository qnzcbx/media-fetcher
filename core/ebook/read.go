package ebook

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"net/url"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"
)

const maxEntries = 8192
const maxArchive = 512 << 20
const maxExpanded = 1 << 30
const maxChapter = 4 << 20
const MaxImageBytes = 32 << 20
const MaxImagePixels = 32 << 20
const MaxImageDimension = 32768
const maxXML = 2 << 20

var invalidBook = errors.New("EPUB 文件损坏或超出安全限制")
var unsupportedBook = errors.New("此 EPUB 格式暂不支持应用内阅读")

type Target struct {
	Chapter int    `json:"chapter"`
	Anchor  string `json:"anchor"`
}
type OutlineItem struct {
	Target
	Title string `json:"title"`
	Level int    `json:"level"`
}

type Book struct {
	Fingerprint                                 string
	ReadingOrder                                []int
	Title, Author, Language, Description, Cover string
	Chapters                                    []string
	Outline                                     []OutlineItem
	files                                       map[string]*zip.File
	mime                                        map[string]string
	indexes                                     map[string]int
}

type packageFile struct {
	XMLName     xml.Name `xml:"http://www.idpf.org/2007/opf package"`
	Title       string   `xml:"metadata>title"`
	Authors     []string `xml:"metadata>creator"`
	Language    string   `xml:"metadata>language"`
	Description string   `xml:"metadata>description"`
	Meta        []struct {
		Name     string `xml:"name,attr"`
		Content  string `xml:"content,attr"`
		Property string `xml:"property,attr"`
		Value    string `xml:",chardata"`
	} `xml:"metadata>meta"`
	Items []struct {
		ID         string `xml:"id,attr"`
		Href       string `xml:"href,attr"`
		Type       string `xml:"media-type,attr"`
		Properties string `xml:"properties,attr"`
	} `xml:"manifest>item"`
	Spine struct {
		TOC   string `xml:"toc,attr"`
		Items []struct {
			ID         string `xml:"idref,attr"`
			Linear     string `xml:"linear,attr"`
			Properties string `xml:"properties,attr"`
		} `xml:"itemref"`
	} `xml:"spine"`
}

func Open(src io.ReaderAt, size int64) (*Book, error) {
	fingerprint, err := checkDirectory(src, size)
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(src, size)
	if err != nil || len(z.File) > maxEntries {
		return nil, invalidBook
	}
	b := &Book{Fingerprint: fingerprint, files: make(map[string]*zip.File), mime: make(map[string]string), indexes: make(map[string]int), Outline: []OutlineItem{}}
	var total uint64
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		mode := f.Mode() & fs.ModeType
		if !validName(name) || b.files[name] != nil || mode != 0 && mode != fs.ModeDir || mode == fs.ModeDir && f.UncompressedSize64 != 0 {
			return nil, invalidBook
		}
		if f.UncompressedSize64 > MaxImageBytes || f.CompressedSize64 > uint64(size) ||
			f.UncompressedSize64 > 1<<20 && f.UncompressedSize64 > 300*f.CompressedSize64 ||
			f.Flags&1 != 0 {
			return nil, invalidBook
		}
		total += f.UncompressedSize64
		if total > maxExpanded {
			return nil, invalidBook
		}
		b.files[name] = f
	}
	mime, err := b.read("mimetype", 32)
	if err != nil || string(mime) != "application/epub+zip" {
		return nil, invalidBook
	}
	if b.files["META-INF/encryption.xml"] != nil {
		return nil, unsupportedBook
	}
	var container struct {
		XMLName xml.Name `xml:"urn:oasis:names:tc:opendocument:xmlns:container container"`
		Roots   []struct {
			Path string `xml:"full-path,attr"`
			Type string `xml:"media-type,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err = b.readXML("META-INF/container.xml", &container); err != nil {
		return nil, err
	}
	var root string
	for _, r := range container.Roots {
		if r.Type == "application/oebps-package+xml" {
			root = r.Path
			break
		}
	}
	if !validName(root) {
		return nil, invalidBook
	}
	var opf packageFile
	if err = b.readXML(root, &opf); err != nil {
		return nil, err
	}
	b.Title, b.Author, b.Language, b.Description = opf.Title, strings.Join(opf.Authors, "、"), opf.Language, opf.Description
	paths := map[string]string{}
	var nav, coverID string
	for _, meta := range opf.Meta {
		if meta.Name == "cover" {
			coverID = meta.Content
		}
		if meta.Property == "rendition:layout" && strings.TrimSpace(meta.Value) == "pre-paginated" {
			return nil, unsupportedBook
		}
	}
	for _, item := range opf.Items {
		name, _, ok := reference(root, item.Href)
		if !ok {
			continue
		}
		_, duplicated := b.mime[name]
		if item.ID == "" || paths[item.ID] != "" || duplicated {
			return nil, invalidBook
		}
		paths[item.ID], b.mime[name] = name, item.Type
		properties := " " + strings.Join(strings.Fields(item.Properties), " ") + " "
		if strings.Contains(properties, " nav ") {
			nav = name
		}
		if isImage(item.Type) && (strings.Contains(properties, " cover-image ") || item.ID == coverID) && b.files[name] != nil {
			b.Cover = name
		}
	}
	for _, ref := range opf.Spine.Items {
		name := paths[ref.ID]
		if b.mime[name] != "application/xhtml+xml" || b.files[name] == nil {
			return nil, unsupportedBook
		}
		if _, exists := b.indexes[name]; exists {
			return nil, invalidBook
		}
		b.indexes[name] = len(b.Chapters)
		if ref.Linear != "no" {
			b.ReadingOrder = append(b.ReadingOrder, len(b.Chapters))
		}
		b.Chapters = append(b.Chapters, name)
	}
	if len(b.ReadingOrder) == 0 {
		return nil, invalidBook
	}
	if nav != "" {
		b.readNav(nav)
	}
	if len(b.Outline) == 0 {
		ncx := paths[opf.Spine.TOC]
		if b.mime[ncx] == "application/x-dtbncx+xml" {
			b.readNCX(ncx)
		}
	}
	if len(b.Outline) == 0 {
		for i, chapter := range b.ReadingOrder {
			b.Outline = append(b.Outline, OutlineItem{Target: Target{Chapter: chapter}, Title: fmt.Sprintf("第 %d 节", i+1), Level: 1})
		}
	}
	return b, nil
}

func validName(name string) bool {
	return name != "." && fs.ValidPath(name) && !strings.ContainsAny(name, `\:`) &&
		strings.IndexFunc(name, unicode.IsControl) < 0
}

func reference(base, raw string) (string, string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery ||
		strings.HasPrefix(raw, "//") || strings.HasPrefix(u.Path, "/") || strings.ContainsAny(u.Path, `\:`) {
		return "", "", false
	}
	name := base
	if u.Path != "" {
		name = path.Join(path.Dir(base), u.Path)
	}
	return name, u.Fragment, validName(name)
}

func (b *Book) read(name string, limit int) ([]byte, error) {
	f := b.files[name]
	if f == nil || f.FileInfo().IsDir() || f.UncompressedSize64 > uint64(limit) {
		return nil, invalidBook
	}
	r, err := f.Open()
	if err != nil {
		return nil, invalidBook
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, invalidBook
	}
	return data, nil
}

func (b *Book) readXML(name string, out any) error {
	raw, err := b.read(name, maxXML)
	if err != nil {
		return err
	}
	// encoding/xml 不加载外部实体。先限制深度和 token 数，再解码所需结构。
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	depth := 0
	for i := 0; ; i++ {
		t, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil || i > 180000 {
			return invalidBook
		}
		switch t.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
		if depth > 128 {
			return invalidBook
		}
	}
	if err = xml.Unmarshal(raw, out); err != nil {
		return invalidBook
	}
	return nil
}

func (b *Book) Chapter(index int) (string, error) {
	if index < 0 || index >= len(b.Chapters) {
		return "", invalidBook
	}
	raw, err := b.read(b.Chapters[index], maxChapter)
	if err != nil || !boundedMarkup(raw) {
		return "", invalidBook
	}
	return string(raw), nil
}

// boundedMarkup 限制进入 HTML DOM 的 token 数，避免短标签堆积。
func boundedMarkup(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	tokenizer := html.NewTokenizer(bytes.NewReader(raw))
	for range 64000 {
		if tokenizer.Next() == html.ErrorToken {
			return tokenizer.Err() == io.EOF
		}
	}
	return false
}

func (b *Book) target(base, raw string) (Target, bool) {
	name, anchor, ok := reference(base, raw)
	index, exists := b.indexes[name]
	return Target{Chapter: index, Anchor: anchor}, ok && exists && len(anchor) <= 1024 && strings.IndexFunc(anchor, unicode.IsControl) < 0
}
func (b *Book) Link(index int, raw string) (Target, bool) {
	if index < 0 || index >= len(b.Chapters) {
		return Target{}, false
	}
	return b.target(b.Chapters[index], raw)
}
func (b *Book) ImageReference(index int, raw string) (string, string, bool) {
	if index < 0 || index >= len(b.Chapters) {
		return "", "", false
	}
	name, anchor, ok := reference(b.Chapters[index], raw)
	mime := b.mime[name]
	return name, mime, ok && anchor == "" && isImage(mime) && b.files[name] != nil
}

func isImage(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

func (b *Book) Image(name string) ([]byte, string, error) {
	mime := b.mime[name]
	if !isImage(mime) {
		return nil, "", unsupportedBook
	}
	raw, err := b.read(name, MaxImageBytes)
	if err != nil {
		return nil, "", err
	}
	config, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || mime != "image/"+kind || !validImageSize(config) {
		return nil, "", invalidBook
	}
	if kind == "gif" {
		// 静态首帧限制浏览器在同时展示大量动画时的解码开销。
		frame, err := gif.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, "", invalidBook
		}
		var pngData bytes.Buffer
		if err = png.Encode(&pngData, frame); err != nil || pngData.Len() > MaxImageBytes {
			return nil, "", invalidBook
		}
		return pngData.Bytes(), "image/png", nil
	}
	if _, _, err = image.Decode(bytes.NewReader(raw)); err != nil {
		return nil, "", invalidBook
	}
	return raw, mime, nil
}

func (b *Book) addOutline(base, href, title string, level int) {
	if len(b.Outline) >= maxEntries {
		return
	}
	if target, ok := b.target(base, href); ok && strings.TrimSpace(title) != "" {
		b.Outline = append(b.Outline, OutlineItem{Target: target, Title: strings.TrimSpace(title), Level: min(level, 6)})
	}
}

func (b *Book) readNav(name string) {
	raw, err := b.read(name, maxXML)
	if err != nil || !boundedMarkup(raw) {
		return
	}
	tree, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return
	}
	var find func(*html.Node) *html.Node
	find = func(n *html.Node) *html.Node {
		if n.Type == html.ElementNode && n.Data == "nav" {
			for _, kind := range strings.Fields(attr(n, "epub:type")) {
				if kind == "toc" {
					return n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if nav := find(c); nav != nil {
				return nav
			}
		}
		return nil
	}
	var walk func(*html.Node, int)
	walk = func(n *html.Node, level int) {
		if n.Data == "ol" {
			level++
		}
		if n.Data == "a" && level > 0 {
			var label strings.Builder
			for c := range n.Descendants() {
				if c.Type == html.TextNode {
					label.WriteString(c.Data)
				}
			}
			b.addOutline(name, attr(n, "href"), label.String(), level)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, level)
		}
	}
	if nav := find(tree); nav != nil {
		walk(nav, 0)
	}
}

type navPoint struct {
	Label   string `xml:"navLabel>text"`
	Content struct {
		Href string `xml:"src,attr"`
	} `xml:"content"`
	Children []navPoint `xml:"navPoint"`
}

func (b *Book) readNCX(name string) {
	var ncx struct {
		Points []navPoint `xml:"navMap>navPoint"`
	}
	if b.readXML(name, &ncx) != nil {
		return
	}
	var visit func([]navPoint, int)
	visit = func(points []navPoint, level int) {
		for _, p := range points {
			b.addOutline(name, p.Content.Href, p.Label, level)
			visit(p.Children, level+1)
		}
	}
	visit(ncx.Points, 1)
}

// ValidImageConfig 校验图片宽高及总像素数是否在电子书安全边界内。
func ValidImageConfig(config image.Config) bool {
	return config.Width > 0 && config.Height > 0 && config.Width <= MaxImageDimension &&
		config.Height <= MaxImageDimension && config.Height <= MaxImagePixels/config.Width
}

// ValidImageBytes 校验图片字节是否满足电子书体积、MIME、宽高与总像素上限。
func ValidImageBytes(data []byte, mimeType string) bool {
	if len(data) == 0 || len(data) > MaxImageBytes {
		return false
	}
	switch mimeType {
	case "image/jpeg", "image/png", "image/gif":
	default:
		return false
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || mimeType != "image/"+kind || !ValidImageConfig(cfg) {
		return false
	}
	return true
}

func validImageSize(config image.Config) bool {
	return ValidImageConfig(config)
}

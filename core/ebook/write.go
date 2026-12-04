// Package ebook 处理独立于作品来源的 EPUB 归档。
package ebook

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"io"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Work 接收已清理的作品正文及已下载的本地资源。
type Work struct {
	Scope, Status                                              string
	ID, Title, Author, Language, Platform, Source, Description string
	Chapters                                                   []Chapter
	Images                                                     []Image
	Cover                                                      *Image
}

type Chapter struct {
	ID, Title, Volume, Revision string
	Unavailable                 bool
	Body                        *html.Node
}

type Image struct {
	Reference, File, MIME string
}

const xhtmlStart = `<?xml version="1.0" encoding="utf-8"?><html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"`
const bookCSS = `body{line-height:1.65} img{max-width:100%;height:auto} blockquote{padding-inline-start:1em} table{border-collapse:collapse} th,td{border:1px solid;padding:.3em}`

func escape(value string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}

func chapterFile(index int) string { return fmt.Sprintf("chapter-%04d.xhtml", index+1) }

func Write(ctx context.Context, file string, work Work) (err error) {
	if len(work.Chapters) == 0 || work.Title == "" || work.ID == "" {
		return errors.New("电子书缺少题名、标识或章节")
	}
	if len(work.Chapters)+len(work.Images)+7 > maxEntries {
		return invalidBook
	}
	if work.Language == "" {
		work.Language = "und"
	}
	out, err := os.Create(file)
	if err != nil {
		return err
	}
	z := zip.NewWriter(out)
	defer func() { err = errors.Join(err, z.Close(), out.Close()) }()
	add := func(name, value string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(value) > maxChapter {
			return invalidBook
		}
		method := uint16(zip.Deflate)
		if len(value) > 1<<20 {
			method = zip.Store
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, value)
		return err
	}
	mime := []byte("application/epub+zip")
	// CreateRaw 避免 mimetype 使用 ZIP 数据描述符或扩展字段。
	w, err := z.CreateRaw(&zip.FileHeader{Name: "mimetype", Method: zip.Store, CRC32: crc32.ChecksumIEEE(mime), CompressedSize64: uint64(len(mime)), UncompressedSize64: uint64(len(mime))})
	if err != nil {
		return err
	}
	if _, err = w.Write(mime); err != nil {
		return err
	}
	if err = add("META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="EPUB/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`); err != nil {
		return err
	}
	if err = add("EPUB/book.css", bookCSS); err != nil {
		return err
	}

	var manifest, spine, nav strings.Builder
	manifest.WriteString(`<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="css" href="book.css" media-type="text/css"/>`)
	assets := make(map[string]string)
	geometry := make(map[string][2]int)
	var imageBytes int64
	addImage := func(img Image, index int, cover bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		ext := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif"}[img.MIME]
		if ext == "" {
			return errors.New("电子书图片格式不受支持")
		}
		id := "image-" + strconv.Itoa(index)
		name := path.Join("images", id+ext)
		properties := ""
		if cover {
			properties = ` properties="cover-image"`
		}
		fmt.Fprintf(&manifest, `<item id="%s" href="%s" media-type="%s"%s/>`, id, name, img.MIME, properties)
		f, err := os.Open(img.File)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		imageBytes += info.Size()
		if info.Size() > MaxImageBytes || imageBytes > maxArchive/2 {
			return invalidBook
		}
		cfg, kind, err := image.DecodeConfig(f)
		if err != nil || img.MIME != "image/"+kind || !validImageSize(cfg) {
			return invalidBook
		}
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		dst, err := z.CreateHeader(&zip.FileHeader{Name: "EPUB/" + name, Method: zip.Store})
		if err != nil {
			return err
		}
		if _, err = io.Copy(dst, contextReader{ctx: ctx, source: f}); err != nil {
			return err
		}
		assets[img.Reference] = name
		geometry[img.Reference] = [2]int{cfg.Width, cfg.Height}
		if cover {
			manifest.WriteString(`<item id="cover" href="cover.xhtml" media-type="application/xhtml+xml"/>`)
			spine.WriteString(`<itemref idref="cover" linear="no"/>`)
			return add("EPUB/cover.xhtml", xhtmlPage(work.Language, work.Title, `<img alt="`+escape(work.Title)+`" src="`+name+`"/>`))
		}
		return nil
	}
	if work.Cover != nil {
		if err = addImage(*work.Cover, 0, true); err != nil {
			return err
		}
	}
	for i, img := range work.Images {
		if err = addImage(img, i+1, false); err != nil {
			return err
		}
	}
	chapterAnchors := make(map[string]map[string]anchorEntry)
	for i, chapter := range work.Chapters {
		ids := make(map[string]anchorEntry)
		if chapter.Body != nil {
			recordAnchor := func(n *html.Node) {
				if n.Type != html.ElementNode || !xhtmlTag(n.Data) || len(ids) >= 8192 {
					return
				}
				id := attr(n, "id")
				if id == "" || len(id) > 1024 || ids[id].name != "" {
					return
				}
				ids[id] = anchorEntry{node: n, name: "a-" + strconv.Itoa(len(ids)+1)}
			}
			recordAnchor(chapter.Body)
			for n := range chapter.Body.Descendants() {
				recordAnchor(n)
			}
		}
		chapterAnchors[chapterFile(i)] = ids
	}
	activeVolume := ""
	for i, chapter := range work.Chapters {
		name := chapterFile(i)
		if chapter.Volume != activeVolume {
			if activeVolume != "" {
				nav.WriteString("</ol></li>")
			}
			activeVolume = chapter.Volume
			if activeVolume != "" {
				fmt.Fprintf(&nav, `<li><a href="%s">%s</a><ol>`, name, escape(activeVolume))
			}
		}
		id := "c" + strconv.Itoa(i+1)
		fmt.Fprintf(&manifest, `<item id="%s" href="%s" media-type="application/xhtml+xml"/>`, id, name)
		fmt.Fprintf(&spine, `<itemref idref="%s"/>`, id)
		fmt.Fprintf(&nav, `<li><a href="%s">%s</a></li>`, name, escape(chapter.Title))
		var body strings.Builder
		output := chapterWriter{file: name, images: assets, geometry: geometry, anchors: chapterAnchors}
		if i == 0 && work.Scope != "" {
			body.WriteString("<p>" + escape(work.Scope) + "</p>")
		}
		output.writeNode(&body, chapter.Body)
		if err = add("EPUB/"+name, xhtmlPage(work.Language, chapter.Title, body.String())); err != nil {
			return err
		}
	}
	if activeVolume != "" {
		nav.WriteString("</ol></li>")
	}
	landmarks := ""
	if work.Cover != nil {
		landmarks = `<nav epub:type="landmarks" hidden=""><ol><li><a epub:type="cover" href="cover.xhtml">` + escape(work.Title) + `</a></li></ol></nav>`
	}
	if err = add("EPUB/nav.xhtml", xhtmlPage(work.Language, work.Title, `<nav epub:type="toc"><h1>`+escape(work.Title)+`</h1><ol>`+nav.String()+`</ol></nav>`+landmarks)); err != nil {
		return err
	}
	var description []string
	for _, value := range []string{work.Scope, work.Status, work.Description} {
		if value != "" {
			description = append(description, value)
		}
	}
	var meta strings.Builder
	fmt.Fprintf(&meta, `<dc:identifier id="work">%s</dc:identifier><dc:title>%s</dc:title><dc:language>%s</dc:language><meta property="dcterms:modified">%s</meta>`,
		escape(work.ID), escape(work.Title), escape(work.Language), time.Now().UTC().Format("2006-01-02T15:04:05Z"))
	for _, p := range []struct{ tag, value string }{{"creator", work.Author}, {"source", work.Source}, {"description", strings.Join(description, "\n")}} {
		if p.value != "" {
			fmt.Fprintf(&meta, "<dc:%s>%s</dc:%s>", p.tag, escape(p.value), p.tag)
		}
	}
	return add("EPUB/content.opf", `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="work"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">`+meta.String()+"</metadata><manifest>"+manifest.String()+"</manifest><spine>"+spine.String()+"</spine></package>")
}

func xhtmlPage(lang, title, body string) string {
	return xhtmlStart + ` lang="` + escape(lang) + `" xml:lang="` + escape(lang) + `"><head><title>` + escape(title) + `</title><link rel="stylesheet" href="book.css"/></head><body>` + body + `</body></html>`
}

type contextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r contextReader) Read(dst []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(dst)
}

type anchorEntry struct {
	node *html.Node
	name string
}

type chapterWriter struct {
	file     string
	images   map[string]string
	geometry map[string][2]int
	anchors  map[string]map[string]anchorEntry
}

func xhtmlTag(tag string) bool {
	switch tag {
	case "body", "article", "section", "div", "p", "span", "h1", "h2", "h3", "h4", "h5", "h6", "a", "img", "br", "hr", "ul", "ol", "li", "blockquote", "strong", "em", "b", "i", "u", "s", "del", "code", "pre", "figure", "figcaption", "table", "thead", "tbody", "tfoot", "tr", "td", "th", "sup", "sub", "ruby", "rt", "rp":
		return true
	}
	return false
}

func (c chapterWriter) localLink(raw string) string {
	name, anchor, ok := reference(c.file, raw)
	ids, exists := c.anchors[name]
	if !ok || !exists || raw == "" {
		return ""
	}
	if anchor != "" {
		id := ids[anchor].name
		if id == "" {
			return ""
		}
		if name == c.file {
			return "#" + id
		}
		return name + "#" + id
	}
	return name
}

func (c chapterWriter) writeNode(out *strings.Builder, n *html.Node) {
	if n == nil {
		return
	}
	if n.Type == html.TextNode {
		out.WriteString(escape(n.Data))
		return
	}
	tag := n.Data
	if n.Type == html.ElementNode {
		switch tag {
		case "head", "script", "style", "iframe", "form", "object", "embed", "template", "svg", "audio", "video":
			return
		}
		if xhtmlTag(tag) {
			if tag == "body" {
				tag = "div"
			}
			if tag == "img" && c.images[attr(n, "src")] == "" {
				return
			}
			out.WriteString("<" + tag)
			if tag == "img" {
				size := c.geometry[attr(n, "src")]
				fmt.Fprintf(out, ` width="%d" height="%d"`, size[0], size[1])
			}
			for _, a := range n.Attr {
				if a.Namespace != "" {
					continue
				}
				value := a.Val
				switch a.Key {
				case "alt", "title", "colspan", "rowspan":
				case "id":
					id := c.anchors[c.file][value]
					if id.node != n {
						continue
					}
					value = id.name
				case "href":
					if tag != "a" {
						continue
					}
					u, err := url.Parse(value)
					if err != nil {
						continue
					}
					if !((u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil) {
						value = c.localLink(value)
						if value == "" {
							continue
						}
					}
				case "src":
					if tag != "img" {
						continue
					}
					value = c.images[value]
				default:
					continue
				}
				out.WriteString(" " + a.Key + `="` + escape(value) + `"`)
			}
			if tag == "img" || tag == "br" || tag == "hr" {
				out.WriteString("/>")
				return
			}
			out.WriteString(">")
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				c.writeNode(out, child)
			}
			out.WriteString("</" + tag + ">")
			return
		}
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		c.writeNode(out, child)
	}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}

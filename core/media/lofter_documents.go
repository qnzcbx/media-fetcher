package media

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	md "github.com/JohannesKaufmann/html-to-markdown/v2"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
)

type lofterDocument struct {
	epubChapters     []ebook.Chapter
	selection        bool
	skipCoverNetwork bool
	referencePrefix  string
	epubImages       []ebook.Image
	root             *html.Node
	work             string
	format           string
	images           []string
	partial          bool
	coverUnavailable bool
	coverFile        string
}

func newLofterDocument(work, format, title string) *lofterDocument {
	doc := &lofterDocument{root: makeNode("div", atom.Div, ""), work: work, format: format}
	if title != "" {
		doc.root.AppendChild(makeNode("h1", atom.H1, title))
	}
	return doc
}

func (d *lofterDocument) add(ctx context.Context, number int, work *extractor.MediaInfo, fetch LofterImageDownload) error {
	if work.LofterWork == nil {
		return extractor.ErrUnsupportedMedia
	}
	body, err := html.ParseFragment(strings.NewReader(work.LofterWork.HTML), d.root)
	if err != nil {
		return err
	}
	section := makeNode("article", atom.Article, "")
	section.AppendChild(makeNode("h2", atom.H2, work.Title))
	meta := work.Author
	if work.LofterWork.PublishedAt > 0 {
		date := time.UnixMilli(work.LofterWork.PublishedAt).Format("2006-01-02")
		if meta != "" {
			meta += " · "
		}
		meta += date
	}
	if meta != "" {
		section.AppendChild(makeNode("p", atom.P, meta))
	}
	paths := make(map[int]string)
	var assets []string
	var pictures []ebook.Image
	if d.format != "txt" {
		for _, item := range work.Images {
			if err := ctx.Err(); err != nil {
				return err
			}
			dir, err := downloader.WorkSubdirectory(d.work, "assets")
			if err != nil {
				return err
			}
			part, err := fetch(ctx, fmt.Sprintf("%03d", number), item, downloader.DownloadOptions{OutputDir: dir})
			if err != nil {
				return fmt.Errorf("图片 %d：%w", item.Index, err)
			}
			rel := "assets/" + filepath.Base(part)
			if d.format == "epub" {
				rel = "assets/" + d.referencePrefix + filepath.Base(part)
				picture, err := epubImage(part, rel)
				if err != nil {
					return fmt.Errorf("图片 %d：%w", item.Index, err)
				}
				pictures = append(pictures, picture)
			}
			paths[item.Index] = rel
			assets = append(assets, rel)
		}
	}
	var applyImages func(*html.Node)
	applyImages = func(n *html.Node) {
		if n.Data == "img" && n.Type == html.ElementNode {
			index := 0
			var alt string
			for _, a := range n.Attr {
				if a.Key == "data-image" {
					index, _ = strconv.Atoi(a.Val)
				}
				if a.Key == "alt" {
					alt = a.Val
				}
			}
			if path := paths[index]; path != "" {
				n.Attr = []html.Attribute{{Key: "src", Val: path}, {Key: "alt", Val: alt}}
			}
		}
		for p := n.FirstChild; p != nil; p = p.NextSibling {
			applyImages(p)
		}
	}
	for _, node := range body {
		applyImages(node)
		section.AppendChild(node)
	}
	d.root.AppendChild(section)
	d.images = append(d.images, assets...)
	if d.format == "epub" {
		d.epubChapters = append(d.epubChapters, ebook.Chapter{ID: work.ID, Title: work.Title, Body: section})
	}
	d.epubImages = append(d.epubImages, pictures...)
	return nil
}

func (d *lofterDocument) missing(title, reason string) {
	section := makeNode("article", atom.Article, "")
	section.AppendChild(makeNode("h2", atom.H2, title))
	section.AppendChild(makeNode("p", atom.P, "此篇未能导出："+reason))
	if d.format == "epub" {
		d.epubChapters = append(d.epubChapters, ebook.Chapter{Title: title, Unavailable: true, Body: section})
	}
	d.root.AppendChild(section)
}

func makeNode(tag string, a atom.Atom, text string) *html.Node {
	n := &html.Node{Type: html.ElementNode, Data: tag, DataAtom: a}
	if text != "" {
		n.AppendChild(&html.Node{Type: html.TextNode, Data: text})
	}
	return n
}

func (d *lofterDocument) write(ctx context.Context, name string, work *extractor.MediaInfo, fetch LofterImageDownload) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	file := filepath.Join(d.work, name+"."+d.format)
	if d.format == "epub" {
		return file, d.writeEPUB(ctx, file, work, fetch)
	}
	return file, writeTextDocument(ctx, file, d.format, d.work, d.root)
}

func writeTextDocument(ctx context.Context, file, format, work string, root *html.Node) error {
	switch format {
	case "txt":
		return os.WriteFile(file, []byte(strings.Join(lofter.TextParagraphs(root), "\n\n")+"\n"), 0600)
	case "md":
		contents, err := md.ConvertNode(root)
		if err != nil {
			return err
		}
		return os.WriteFile(file, contents, 0600)
	case "docx":
		return writeDOCX(ctx, file, work, root)
	default:
		return extractor.ErrUnsupportedMedia
	}
}

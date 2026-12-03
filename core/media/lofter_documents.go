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
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
)

type lofterDocument struct {
	root   *html.Node
	work   string
	format string
	images []string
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
	if d.format != "txt" {
		for _, item := range work.Images {
			if err := ctx.Err(); err != nil {
				return err
			}
			dir := filepath.Join(d.work, "assets")
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
			part, err := fetch(ctx, fmt.Sprintf("%03d", number), item, downloader.DownloadOptions{OutputDir: dir})
			if err != nil {
				return fmt.Errorf("图片 %d：%w", item.Index, err)
			}
			rel := "assets/" + filepath.Base(part)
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
	return nil
}

func (d *lofterDocument) missing(title, reason string) {
	section := makeNode("article", atom.Article, "")
	section.AppendChild(makeNode("h2", atom.H2, title))
	section.AppendChild(makeNode("p", atom.P, "此篇未能导出："+reason))
	d.root.AppendChild(section)
}

func makeNode(tag string, a atom.Atom, text string) *html.Node {
	n := &html.Node{Type: html.ElementNode, Data: tag, DataAtom: a}
	if text != "" {
		n.AppendChild(&html.Node{Type: html.TextNode, Data: text})
	}
	return n
}

func (d *lofterDocument) write(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	file := filepath.Join(d.work, name+"."+d.format)
	switch d.format {
	case "txt":
		return file, os.WriteFile(file, []byte(strings.Join(lofter.TextParagraphs(d.root), "\n\n")+"\n"), 0600)
	case "md":
		contents, err := md.ConvertNode(d.root)
		if err != nil {
			return "", err
		}
		return file, os.WriteFile(file, contents, 0600)
	case "html":
		out, err := os.Create(file)
		if err != nil {
			return "", err
		}
		const header = `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src 'self' file:"><title>LOFTER 作品归档</title><style>body{max-width:46rem;margin:2rem auto;padding:0 1rem;font:16px/1.8 system-ui,sans-serif} img{max-width:100%;height:auto} article+article{border-top:1px solid #aaa;margin-top:2rem;padding-top:1rem} blockquote{border-inline-start:3px solid #aaa;padding-inline-start:1rem}</style><body>`
		_, err = out.WriteString(header)
		if err == nil {
			err = html.Render(out, d.root)
		}
		if err == nil {
			_, err = out.WriteString("</body></html>")
		}
		closeErr := out.Close()
		if err != nil {
			return "", err
		}
		return file, closeErr
	case "docx":
		return file, d.writeDOCX(ctx, file)
	default:
		return "", extractor.ErrUnsupportedMedia
	}
}

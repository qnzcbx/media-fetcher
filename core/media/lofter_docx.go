package media

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"

	docxgo "github.com/mmonterroca/docxgo/v2"
	"github.com/mmonterroca/docxgo/v2/domain"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/ebook"
)

type wordWriter struct {
	doc domain.Document
	dir string
	p   domain.Paragraph
}

type wordStyle struct {
	bold, italic bool
}

func writeDOCX(ctx context.Context, path, dir string, root *html.Node) error {
	writer := wordWriter{doc: docxgo.NewDocument(), dir: dir}
	if err := writer.doc.SetLanguage(&domain.Language{Val: "zh-CN", EastAsia: "zh-CN"}); err != nil {
		return err
	}
	for node := root.FirstChild; node != nil; node = node.NextSibling {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writer.write(node, wordStyle{}); err != nil {
			return err
		}
	}
	return writer.doc.SaveAs(path)
}

func writeBookDOCX(ctx context.Context, path, dir, title, author string, count int, load func(int) (ebook.Chapter, error)) error {
	writer := wordWriter{doc: docxgo.NewDocument(), dir: dir}
	if err := writer.doc.SetLanguage(&domain.Language{Val: "zh-CN", EastAsia: "zh-CN"}); err != nil {
		return err
	}
	if err := writer.write(makeNode("h1", atom.H1, title), wordStyle{}); err != nil {
		return err
	}
	if author != "" {
		if err := writer.write(makeNode("p", atom.P, author), wordStyle{}); err != nil {
			return err
		}
	}
	for i := 0; i < count; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		ch, err := load(i)
		if err != nil {
			return err
		}
		for node := ch.Body.FirstChild; node != nil; node = node.NextSibling {
			if err := writer.write(node, wordStyle{}); err != nil {
				return err
			}
		}
	}
	return writer.doc.SaveAs(path)
}

func (w *wordWriter) paragraph(style string) error {
	p, err := w.doc.AddParagraph()
	if err != nil {
		return err
	}
	w.p = p
	if style != "" {
		return p.SetStyle(style)
	}
	return p.SetSpacingAfter(120)
}

func (w *wordWriter) writeText(text string, style wordStyle) error {
	if w.p == nil {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		if err := w.paragraph(""); err != nil {
			return err
		}
	}
	run, err := w.p.AddRun()
	if err != nil {
		return err
	}
	if style.bold {
		if err = run.SetBold(true); err != nil {
			return err
		}
	}
	if style.italic {
		if err = run.SetItalic(true); err != nil {
			return err
		}
	}
	return run.SetText(text)
}

func (w *wordWriter) write(n *html.Node, style wordStyle) error {
	if n.Type == html.TextNode {
		return w.writeText(n.Data, style)
	}
	block := false
	switch n.Data {
	case "img":
		for _, attr := range n.Attr {
			if attr.Key != "src" {
				continue
			}
			file, width, height, err := docxImage(filepath.Join(w.dir, filepath.FromSlash(attr.Val)))
			if err != nil {
				return err
			}
			if w.p == nil {
				if err = w.paragraph(""); err != nil {
					return err
				}
			}
			const maxWidth, maxHeight = 576, 672
			scale := min(1, float64(maxWidth)/float64(width), float64(maxHeight)/float64(height))
			_, err = w.p.AddImageWithSize(file, domain.NewImageSize(max(1, int(float64(width)*scale)), max(1, int(float64(height)*scale))))
			return err
		}
		return nil
	case "br":
		if w.p == nil {
			if err := w.paragraph(""); err != nil {
				return err
			}
		}
		run, err := w.p.AddRun()
		if err != nil {
			return err
		}
		return run.AddBreak(domain.BreakTypeLine)
	case "a":
		if n.FirstChild != nil && n.FirstChild == n.LastChild && n.FirstChild.Type == html.TextNode {
			for _, a := range n.Attr {
				if a.Key != "href" {
					continue
				}
				if w.p == nil {
					if err := w.paragraph(""); err != nil {
						return err
					}
				}
				_, err := w.p.AddHyperlink(a.Val, n.FirstChild.Data)
				return err
			}
		}
	case "strong", "b":
		style.bold = true
	case "em", "i":
		style.italic = true
	case "h1", "h2", "h3", "h4", "h5", "h6":
		block = true
		if err := w.paragraph("Heading" + n.Data[1:]); err != nil {
			return err
		}
	case "p", "div", "article", "section", "li", "blockquote", "pre", "figure", "figcaption":
		w.p = nil
		block = true
		if n.Data == "li" {
			prefix := "• "
			if n.Parent != nil && n.Parent.Data == "ol" {
				num := 1
				for sib := n.PrevSibling; sib != nil; sib = sib.PrevSibling {
					if sib.Data == "li" {
						num++
					}
				}
				prefix = strconv.Itoa(num) + ". "
			}
			if err := w.writeText(prefix, style); err != nil {
				return err
			}
		}
	case "hr":
		if err := w.paragraph(""); err != nil {
			return err
		}
		err := w.writeText("────────", style)
		w.p = nil
		return err
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if err := w.write(child, style); err != nil {
			return err
		}
	}
	if block {
		w.p = nil
	}
	return nil
}

package threads

import (
	"fmt"
	stdhtml "html"
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
)

// buildArticleWork 从 Threads 公开帖子构建可复用的公共 ArticleWork（普通帖子正文 + Text Attachment 长文本附件）。
func buildArticleWork(post *postNode, canonical string, items []extractor.MediaItem) *extractor.ArticleWork {
	if post == nil {
		return nil
	}

	authorName := strings.TrimSpace(post.User.FullName)
	authorHandle := strings.TrimSpace(post.User.Username)
	if authorName == "" {
		authorName = authorHandle
	}

	// 1. 提取主帖正文（优先结构化 text_fragments，缺失时回退 caption.text）。
	mainHTML := ""
	if post.TextPostInfo != nil && post.TextPostInfo.TextFragments != nil && len(post.TextPostInfo.TextFragments.Fragments) > 0 {
		mainHTML = renderFragmentsHTML(post.TextPostInfo.TextFragments.Fragments)
	}
	if strings.TrimSpace(mainHTML) == "" && post.Caption != nil && strings.TrimSpace(post.Caption.Text) != "" {
		mainHTML = renderPlainParagraphsHTML(post.Caption.Text)
	}

	// 2. 提取 Threads Text Attachment 长文本附件（snippet_attachment_info）。
	var (
		hasSnippet     bool
		snippetTitle   string
		snippetHTML    string
		snippetLinkRow string
	)
	if post.TextPostInfo != nil && post.TextPostInfo.SnippetAttachmentInfo != nil {
		sn := post.TextPostInfo.SnippetAttachmentInfo
		snippetTitle = strings.TrimSpace(sn.Title)
		if sn.TextFragments != nil && len(sn.TextFragments.Fragments) > 0 {
			snippetHTML = renderFragmentsHTML(sn.TextFragments.Fragments)
		}
		if sn.LinkPreviewAttachment != nil {
			if u := safeExternalURL(sn.LinkPreviewAttachment.URL); u != "" {
				label := strings.TrimSpace(sn.LinkPreviewAttachment.Title)
				if label == "" {
					label = strings.TrimSpace(sn.LinkPreviewAttachment.DisplayURL)
				}
				if label == "" {
					label = u
				}
				snippetLinkRow = fmt.Sprintf(`<p>参考链接：<a href="%s">%s</a></p>`, stdhtml.EscapeString(u), stdhtml.EscapeString(label))
			}
		}
		if strings.TrimSpace(snippetHTML) != "" {
			hasSnippet = true
		}
	}

	// 若主帖无文字且无长文附件，则不构造空文章对象（纯媒体帖直接走媒体选择器）。
	if strings.TrimSpace(mainHTML) == "" && !hasSnippet {
		return nil
	}

	var body strings.Builder
	if strings.TrimSpace(mainHTML) != "" {
		body.WriteString(mainHTML)
	}

	if hasSnippet {
		if strings.TrimSpace(mainHTML) != "" {
			body.WriteString("\n<hr>\n")
		}
		if snippetTitle != "" {
			fmt.Fprintf(&body, "<h2>%s</h2>\n", stdhtml.EscapeString(snippetTitle))
		}
		body.WriteString(snippetHTML)
		if snippetLinkRow != "" {
			body.WriteString("\n" + snippetLinkRow + "\n")
		}
	}

	// 主帖附带的外链预览（避免与长文附件重复）。
	if !hasSnippet && post.TextPostInfo != nil && post.TextPostInfo.LinkPreviewAttachment != nil {
		if u := safeExternalURL(post.TextPostInfo.LinkPreviewAttachment.URL); u != "" {
			if !strings.Contains(body.String(), u) {
				label := strings.TrimSpace(post.TextPostInfo.LinkPreviewAttachment.Title)
				if label == "" {
					label = strings.TrimSpace(post.TextPostInfo.LinkPreviewAttachment.DisplayURL)
				}
				if label == "" {
					label = u
				}
				fmt.Fprintf(&body, "\n<p>附加链接：<a href=\"%s\">%s</a></p>\n", stdhtml.EscapeString(u), stdhtml.EscapeString(label))
			}
		}
	}

	// 若帖子引用了其他 Threads 帖子，仅保留引用来源说明与链接，不将引用作者正文并入当前作者原文。
	if post.TextPostInfo != nil && post.TextPostInfo.ShareInfo != nil && post.TextPostInfo.ShareInfo.QuotedPost != nil {
		qp := post.TextPostInfo.ShareInfo.QuotedPost
		if shortcodeRe.MatchString(qp.Code) {
			qLink := "https://www.threads.com/t/" + qp.Code
			qAuthor := strings.TrimSpace(qp.User.Username)
			if qAuthor != "" {
				qLink = "https://www.threads.com/@" + qAuthor + "/post/" + qp.Code
				fmt.Fprintf(&body, "\n<blockquote><p>引用帖子（@%s）：<a href=\"%s\">%s</a></p></blockquote>\n",
					stdhtml.EscapeString(qAuthor), stdhtml.EscapeString(qLink), stdhtml.EscapeString(qLink))
			} else {
				fmt.Fprintf(&body, "\n<blockquote><p>引用帖子：<a href=\"%s\">%s</a></p></blockquote>\n",
					stdhtml.EscapeString(qLink), stdhtml.EscapeString(qLink))
			}
		}
	}

	// 正文关联图片（保持上游媒体顺序）及视频引用说明（不强行将 MP4 嵌入 EPUB）。
	var images []extractor.ImageItem
	for _, item := range items {
		switch item.Type {
		case extractor.MediaTypeImage:
			if len(item.ProgressiveStreams) == 0 {
				continue
			}
			best := item.ProgressiveStreams[0]
			u := best.URL
			if u == "" {
				if plan, ok := item.DownloadPlans[best.StreamKey]; ok {
					u = plan.Main.URL
				}
			}
			if !IsMediaURL(u) {
				continue
			}
			ext := best.Container
			if ext == "" {
				ext = "jpg"
			}
			idx := len(images) + 1
			images = append(images, extractor.ImageItem{
				Index:    idx,
				URL:      u,
				Filename: fmt.Sprintf("threads-%02d.%s", idx, ext),
			})
			fmt.Fprintf(&body, "\n<figure><img data-image=\"%d\" alt=\"\"></figure>\n", idx)
		case extractor.MediaTypeVideo, extractor.MediaTypeAnimated:
			kindLabel := "视频附件"
			if item.Type == extractor.MediaTypeAnimated {
				kindLabel = "动图附件"
			}
			fmt.Fprintf(&body, "\n<p>[%s #%d：<a href=\"%s\">%s</a>]</p>\n",
				kindLabel, item.Index, stdhtml.EscapeString(canonical), stdhtml.EscapeString(canonical))
		}
	}

	fullHTML := strings.TrimSpace(body.String())
	if fullHTML == "" {
		return nil
	}

	paragraphs := extractPreviewParagraphs(fullHTML)
	wordCount := countTextWords(paragraphs)
	preview, truncated := trimPreviewParagraphs(paragraphs, 8, 500)

	kind := "post"
	defaultFormat := "md"
	if hasSnippet || wordCount >= 300 {
		kind = "long_post"
		if hasSnippet && wordCount >= 400 {
			defaultFormat = "epub"
		}
	}

	title := snippetTitle
	if title == "" {
		title = derivePostTitle(authorName, authorHandle, paragraphs, post.Code)
	}

	var publishedAt int64
	if post.TakenAt > 0 {
		publishedAt = post.TakenAt * 1000
	}

	return &extractor.ArticleWork{
		ID:            post.Code,
		Kind:          kind,
		Title:         title,
		Author:        authorName,
		AuthorHandle:  authorHandle,
		SourceURL:     canonical,
		PublishedAt:   publishedAt,
		WordCount:     wordCount,
		Paragraphs:    preview,
		Truncated:     truncated,
		Complete:      true,
		DefaultFormat: defaultFormat,
		HTML:          fullHTML,
		Images:        images,
	}
}

func renderFragmentsHTML(fragments []textFragment) string {
	var raw strings.Builder
	for _, f := range fragments {
		text := f.Plaintext
		if text == "" && f.LinkFragment != nil {
			text = f.LinkFragment.DisplayText
			if text == "" {
				text = f.LinkFragment.URI
			}
		}
		if text == "" {
			continue
		}
		seg := stdhtml.EscapeString(text)

		// 应用 Threads 富文本样式（bold/italic/strikethrough/underline/highlight）。
		for _, st := range f.StylingInfo {
			switch strings.ToLower(strings.TrimSpace(st)) {
			case "bold":
				seg = "<strong>" + seg + "</strong>"
			case "italic":
				seg = "<em>" + seg + "</em>"
			case "strikethrough":
				seg = "<s>" + seg + "</s>"
			case "underline":
				seg = "<u>" + seg + "</u>"
			case "highlight":
				seg = "<mark>" + seg + "</mark>"
			}
		}

		// 处理超链接与 @提及。
		var href string
		switch strings.ToLower(strings.TrimSpace(f.FragmentType)) {
		case "link":
			if f.LinkFragment != nil {
				href = safeExternalURL(f.LinkFragment.URI)
			}
			if href == "" {
				href = safeExternalURL(f.LinkifiedWebURL)
			}
		case "mention":
			if f.MentionFragment != nil && f.MentionFragment.MentionedUser.Username != "" {
				href = "https://www.threads.com/@" + f.MentionFragment.MentionedUser.Username
			}
		default:
			if f.LinkFragment != nil {
				href = safeExternalURL(f.LinkFragment.URI)
			} else if f.LinkifiedWebURL != "" {
				href = safeExternalURL(f.LinkifiedWebURL)
			}
		}
		if href != "" {
			seg = fmt.Sprintf(`<a href="%s">%s</a>`, stdhtml.EscapeString(href), seg)
		}
		raw.WriteString(seg)
	}
	return splitHTMLParagraphs(raw.String())
}

func renderPlainParagraphsHTML(text string) string {
	return splitHTMLParagraphs(stdhtml.EscapeString(text))
}

func splitHTMLParagraphs(escaped string) string {
	normalized := strings.ReplaceAll(escaped, "\r\n", "\n")
	parts := strings.Split(normalized, "\n\n")
	var out strings.Builder
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p = strings.ReplaceAll(p, "\n", "<br>")
		out.WriteString("<p>" + p + "</p>\n")
	}
	return out.String()
}

func safeExternalURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil {
		return ""
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return u.String()
}

func extractPreviewParagraphs(fragmentHTML string) []string {
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(fragmentHTML), root)
	if err != nil {
		return nil
	}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	return lofter.TextParagraphs(root)
}

func trimPreviewParagraphs(paragraphs []string, maxParas, maxRunes int) ([]string, bool) {
	var preview []string
	total := 0
	truncated := false
	for _, p := range paragraphs {
		if len(preview) >= maxParas {
			truncated = true
			break
		}
		runes := []rune(p)
		if total+len(runes) > maxRunes {
			remain := maxRunes - total
			if remain > 20 {
				preview = append(preview, strings.TrimSpace(string(runes[:remain])))
			}
			truncated = true
			break
		}
		preview = append(preview, p)
		total += len(runes)
	}
	return preview, truncated
}

func countTextWords(paragraphs []string) int {
	total := 0
	inWord := false
	for _, p := range paragraphs {
		for _, r := range p {
			switch {
			case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r):
				total++
				inWord = false
			case unicode.IsLetter(r) || unicode.IsDigit(r):
				if !inWord {
					total++
					inWord = true
				}
			default:
				inWord = false
			}
		}
		inWord = false
	}
	return total
}

func derivePostTitle(authorName, authorHandle string, paragraphs []string, code string) string {
	first := ""
	if len(paragraphs) > 0 {
		first = strings.Join(strings.Fields(paragraphs[0]), " ")
	}
	if runes := []rune(first); len(runes) > 64 {
		first = strings.TrimSpace(string(runes[:64])) + "…"
	}
	author := strings.TrimSpace(authorName)
	if author == "" {
		author = strings.TrimSpace(authorHandle)
	}
	switch {
	case author != "" && first != "":
		return author + " - " + first
	case first != "":
		return first
	case author != "":
		return author + " - Threads " + code
	default:
		return "Threads " + code
	}
}

package twitter

import (
	"fmt"
	stdhtml "html"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
)

// buildArticleWork 从原生 GraphQL 帖子对象提取完整的文章或帖子正文（X Article / 长推文 / 普通帖）。
func buildArticleWork(postID, canonical string, tweet *gqlTweet, authorName, authorHandle string, attachments []gqlMedia) *extractor.ArticleWork {
	if tweet == nil {
		return nil
	}
	publishedAt := parseTwitterTime(tweet.Legacy.CreatedAt)

	// 1. 优先处理 X Articles（富文本长文，要求存在真实 content_state.blocks）。
	if art := tweet.articleResult(); art != nil && art.ContentState != nil && len(art.ContentState.Blocks) > 0 {
		return buildXArticleWork(postID, canonical, art, authorName, authorHandle, publishedAt)
	}

	// 2. 长推文（note_tweet）或普通帖子正文。
	isLong := false
	rawText := ""
	var urlEntities []gqlURLEntity
	var rtTags []gqlRichTextTag

	if nt := tweet.noteTweetResult(); nt != nil && strings.TrimSpace(nt.Text) != "" {
		isLong = true
		rawText = nt.Text
		if nt.EntitySet != nil {
			urlEntities = nt.EntitySet.URLs
		}
		if nt.RichText != nil {
			rtTags = nt.RichText.RichTextTags
		}
	} else {
		rawText = stdhtml.UnescapeString(tweet.Legacy.FullText)
		if tweet.Legacy.Entities != nil {
			urlEntities = tweet.Legacy.Entities.URLs
		}
	}

	// 收集本帖自带媒体对应的 t.co 短链占位符，避免重复写入正文。
	mediaShortURLs := map[string]bool{}
	for _, m := range attachments {
		if u := strings.TrimSpace(m.URL); u != "" {
			mediaShortURLs[u] = true
		}
	}
	// 若正文只剩指向自身 Article 的短链且未取得正文（例如未公开全文），不把裸短链冒充为完整正文。
	if tweet.articleResult() != nil {
		return nil
	}

	cleanedText := stripMediaShortURLs(rawText, mediaShortURLs)
	if strings.TrimSpace(cleanedText) == "" {
		return nil
	}

	htmlBody := renderTweetTextHTML(cleanedText, urlEntities, rtTags)
	var images []extractor.ImageItem
	var extraHTML strings.Builder
	for i, m := range attachments {
		switch m.Type {
		case "photo":
			origURL, ext := pbsImageURL(m.MediaURLHTTPS, "orig")
			if origURL == "" {
				continue
			}
			idx := len(images) + 1
			images = append(images, extractor.ImageItem{
				Index:    idx,
				URL:      origURL,
				Filename: fmt.Sprintf("image-%02d.%s", idx, ext),
			})
			alt := strings.TrimSpace(m.ExtAltText)
			fmt.Fprintf(&extraHTML, `<figure><img data-image="%d" alt="%s">`, idx, stdhtml.EscapeString(alt))
			if alt != "" {
				fmt.Fprintf(&extraHTML, `<figcaption>%s</figcaption>`, stdhtml.EscapeString(alt))
			}
			extraHTML.WriteString(`</figure>`)
		case "video", "animated_gif":
			kindLabel := "视频附件"
			if m.Type == "animated_gif" {
				kindLabel = "GIF 动图附件"
			}
			link := canonical
			if m.Type == "video" {
				link = fmt.Sprintf("https://x.com/i/web/status/%s/video/%d", postID, i+1)
			}
			fmt.Fprintf(&extraHTML, `<p>[%s #%d：<a href="%s">%s</a>]</p>`, kindLabel, i+1, stdhtml.EscapeString(link), stdhtml.EscapeString(link))
		}
	}
	fullHTML := htmlBody + extraHTML.String()

	paragraphs := extractPreviewParagraphs(fullHTML)
	wordCount := countTextWords(paragraphs)
	preview, truncated := trimPreviewParagraphs(paragraphs, 6, 420)

	kind := "post"
	defaultFormat := "md"
	if isLong || wordCount >= 300 {
		kind = "long_post"
	}
	title := derivePostTitle(authorName, authorHandle, paragraphs, postID)

	return &extractor.ArticleWork{
		ID:            postID,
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

func buildXArticleWork(postID, canonical string, art *gqlArticle, authorName, authorHandle string, fallbackPublishedAt int64) *extractor.ArticleWork {
	publishedAt := fallbackPublishedAt
	if art.Metadata != nil && art.Metadata.FirstPublishedAtSecs > 0 {
		publishedAt = art.Metadata.FirstPublishedAtSecs * 1000
	}
	var updatedAt int64
	if art.LifecycleState != nil && art.LifecycleState.ModifiedAtSecs > 0 {
		updatedAt = art.LifecycleState.ModifiedAtSecs * 1000
	}

	coverURL := ""
	if art.CoverMedia != nil && art.CoverMedia.MediaInfo != nil {
		if u, _ := pbsImageURL(art.CoverMedia.MediaInfo.OriginalImgURL, "orig"); u != "" {
			coverURL = u
		}
	}

	mediaByID := make(map[string]gqlArticleMediaInfo, len(art.MediaEntities))
	for _, me := range art.MediaEntities {
		if me.MediaID != "" && me.MediaInfo != nil {
			mediaByID[me.MediaID] = *me.MediaInfo
		}
	}

	entityByKey := make(map[string]gqlArticleEntityValue)
	for _, entry := range art.ContentState.EntityMap {
		entityByKey[entry.Key] = entry.Value
	}

	var (
		htmlBuf strings.Builder
		images  []extractor.ImageItem
		seenImg = map[string]int{}
	)
	addArticleImage := func(mediaID string, fallbackInfo *gqlArticleMediaInfo) int {
		info, ok := mediaByID[mediaID]
		if !ok && fallbackInfo != nil {
			info = *fallbackInfo
			ok = true
		}
		if !ok || info.OriginalImgURL == "" {
			return 0
		}
		origURL, ext := pbsImageURL(info.OriginalImgURL, "orig")
		if origURL == "" {
			return 0
		}
		if prev, exists := seenImg[origURL]; exists {
			return prev
		}
		idx := len(images) + 1
		seenImg[origURL] = idx
		images = append(images, extractor.ImageItem{
			Index:    idx,
			URL:      origURL,
			Filename: fmt.Sprintf("article-%02d.%s", idx, ext),
		})
		return idx
	}

	blocks := art.ContentState.Blocks
	for i := 0; i < len(blocks); i++ {
		blk := blocks[i]
		switch blk.Type {
		case "header-one":
			if inner := renderDraftInline(blk, entityByKey); inner != "" {
				htmlBuf.WriteString("<h2>" + inner + "</h2>\n")
			}
		case "header-two":
			if inner := renderDraftInline(blk, entityByKey); inner != "" {
				htmlBuf.WriteString("<h3>" + inner + "</h3>\n")
			}
		case "header-three", "header-four", "header-five", "header-six":
			if inner := renderDraftInline(blk, entityByKey); inner != "" {
				htmlBuf.WriteString("<h4>" + inner + "</h4>\n")
			}
		case "blockquote":
			if inner := renderDraftInline(blk, entityByKey); inner != "" {
				htmlBuf.WriteString("<blockquote><p>" + inner + "</p></blockquote>\n")
			}
		case "code-block":
			if strings.TrimSpace(blk.Text) != "" {
				htmlBuf.WriteString("<pre><code>" + stdhtml.EscapeString(blk.Text) + "</code></pre>\n")
			}
		case "unordered-list-item", "ordered-list-item":
			tag := "ul"
			if blk.Type == "ordered-list-item" {
				tag = "ol"
			}
			htmlBuf.WriteString("<" + tag + ">\n")
			for {
				if inner := renderDraftInline(blocks[i], entityByKey); inner != "" {
					htmlBuf.WriteString("<li>" + inner + "</li>\n")
				}
				if i+1 < len(blocks) && blocks[i+1].Type == blk.Type {
					i++
					continue
				}
				break
			}
			htmlBuf.WriteString("</" + tag + ">\n")
		case "atomic":
			rendered := false
			for _, er := range blk.EntityRanges {
				ent, ok := entityByKey[strconv.Itoa(er.Key)]
				if !ok {
					continue
				}
				if renderAtomicEntity(&htmlBuf, blk.Text, ent, addArticleImage) {
					rendered = true
				}
			}
			if !rendered && strings.TrimSpace(blk.Text) != "" {
				htmlBuf.WriteString("<p>" + stdhtml.EscapeString(strings.TrimSpace(blk.Text)) + "</p>\n")
			}
		case "unstyled":
			// 部分 unstyled 块可能附带实体引用（例如图片或分隔线）。
			for _, er := range blk.EntityRanges {
				ent, ok := entityByKey[strconv.Itoa(er.Key)]
				if !ok {
					continue
				}
				switch strings.ToUpper(ent.Type) {
				case "MEDIA", "DIVIDER":
					renderAtomicEntity(&htmlBuf, blk.Text, ent, addArticleImage)
				}
			}
			if inner := renderDraftInline(blk, entityByKey); inner != "" {
				htmlBuf.WriteString("<p>" + inner + "</p>\n")
			}
		default:
			// 未知富文本块保守保留可读文本，避免静默丢正文。
			if inner := renderDraftInline(blk, entityByKey); inner != "" {
				htmlBuf.WriteString("<p>" + inner + "</p>\n")
			}
		}
	}

	fullHTML := strings.TrimSpace(htmlBuf.String())
	if fullHTML == "" {
		return nil
	}

	paragraphs := extractPreviewParagraphs(fullHTML)
	wordCount := countTextWords(paragraphs)
	preview, truncated := trimPreviewParagraphs(paragraphs, 8, 520)

	title := strings.TrimSpace(art.Title)
	if title == "" {
		title = derivePostTitle(authorName, authorHandle, paragraphs, postID)
	}
	artID := strings.TrimSpace(art.RestID)
	if artID == "" {
		artID = postID
	}

	defaultFormat := "epub"
	if wordCount < 400 && len(images) == 0 {
		defaultFormat = "md"
	}

	return &extractor.ArticleWork{
		ID:            artID,
		Kind:          "article",
		Title:         title,
		Author:        authorName,
		AuthorHandle:  authorHandle,
		SourceURL:     canonical,
		CoverURL:      coverURL,
		PublishedAt:   publishedAt,
		UpdatedAt:     updatedAt,
		WordCount:     wordCount,
		Paragraphs:    preview,
		Truncated:     truncated,
		Complete:      true,
		DefaultFormat: defaultFormat,
		HTML:          fullHTML,
		Images:        images,
	}
}

func renderAtomicEntity(buf *strings.Builder, blockText string, ent gqlArticleEntityValue, addImage func(string, *gqlArticleMediaInfo) int) bool {
	switch strings.ToUpper(strings.TrimSpace(ent.Type)) {
	case "MEDIA":
		var imgIDs []int
		for _, item := range ent.Data.MediaItems {
			if idx := addImage(item.MediaID, nil); idx > 0 {
				imgIDs = append(imgIDs, idx)
			}
		}
		if len(imgIDs) == 0 {
			return false
		}
		caption := strings.TrimSpace(ent.Data.Caption)
		buf.WriteString("<figure>")
		for _, idx := range imgIDs {
			fmt.Fprintf(buf, `<img data-image="%d" alt="%s">`, idx, stdhtml.EscapeString(caption))
		}
		if caption != "" {
			fmt.Fprintf(buf, `<figcaption>%s</figcaption>`, stdhtml.EscapeString(caption))
		}
		buf.WriteString("</figure>\n")
		return true

	case "DIVIDER":
		buf.WriteString("<hr>\n")
		return true

	case "LATEX":
		expr := strings.TrimSpace(ent.Data.Markdown)
		if expr == "" {
			expr = strings.TrimSpace(blockText)
		}
		if expr == "" {
			return false
		}
		buf.WriteString("<pre><code>" + stdhtml.EscapeString(expr) + "</code></pre>\n")
		return true

	case "MARKDOWN":
		code := strings.TrimSpace(ent.Data.Markdown)
		if code == "" {
			code = strings.TrimSpace(blockText)
		}
		if code == "" {
			return false
		}
		// 去除围栏标记以免代码块内重复嵌套。
		if strings.HasPrefix(code, "```") && strings.HasSuffix(code, "```") {
			if nl := strings.IndexByte(code, '\n'); nl >= 0 && len(code) > nl+4 {
				code = strings.TrimSuffix(code[nl+1:], "```")
				code = strings.TrimRight(code, "\r\n")
			}
		}
		buf.WriteString("<pre><code>" + stdhtml.EscapeString(code) + "</code></pre>\n")
		return true

	case "TWEET":
		tid := strings.TrimSpace(ent.Data.TweetID)
		if mediaIDPattern.MatchString(tid) {
			link := "https://x.com/i/web/status/" + tid
			fmt.Fprintf(buf, `<blockquote><p>引用帖子：<a href="%s">%s</a></p></blockquote>`+"\n", link, link)
			return true
		}
		return false

	case "LINK":
		if u := safeExternalURL(ent.Data.URL); u != "" {
			label := strings.TrimSpace(blockText)
			if label == "" {
				label = u
			}
			fmt.Fprintf(buf, `<p><a href="%s">%s</a></p>`+"\n", stdhtml.EscapeString(u), stdhtml.EscapeString(label))
			return true
		}
		return false

	default:
		return false
	}
}

type inlineSpan struct {
	start int // UTF-16 code unit offset
	end   int
	bold  bool
	ital  bool
	code  bool
	href  string
}

// renderDraftInline 按 UTF-16 偏移准确应用 Draft.js 行内样式与链接，不执行任何上游 HTML。
func renderDraftInline(blk gqlArticleBlock, entities map[string]gqlArticleEntityValue) string {
	text := blk.Text
	if strings.TrimSpace(text) == "" {
		return ""
	}
	u16 := utf16.Encode([]rune(text))
	n := len(u16)
	if n == 0 {
		return ""
	}

	bold := make([]bool, n)
	ital := make([]bool, n)
	code := make([]bool, n)
	href := make([]string, n)

	applyRange := func(start, end int, fn func(idx int)) {
		if start < 0 {
			start = 0
		}
		if end > n {
			end = n
		}
		for i := start; i < end; i++ {
			fn(i)
		}
	}

	for _, sr := range blk.InlineStyleRanges {
		s := sr.Offset
		e := sr.Offset + sr.Length
		switch strings.ToUpper(strings.TrimSpace(sr.Style)) {
		case "BOLD":
			applyRange(s, e, func(i int) { bold[i] = true })
		case "ITALIC":
			applyRange(s, e, func(i int) { ital[i] = true })
		case "CODE":
			applyRange(s, e, func(i int) { code[i] = true })
		}
	}

	for _, er := range blk.EntityRanges {
		ent, ok := entities[strconv.Itoa(er.Key)]
		if !ok {
			continue
		}
		if strings.ToUpper(strings.TrimSpace(ent.Type)) == "LINK" {
			if u := safeExternalURL(ent.Data.URL); u != "" {
				applyRange(er.Offset, er.Offset+er.Length, func(i int) { href[i] = u })
			}
		}
	}

	if blk.Data != nil {
		for _, m := range blk.Data.Mentions {
			handle := strings.TrimLeft(strings.TrimSpace(m.Text), "@")
			if handle != "" {
				u := "https://x.com/" + handle
				applyRange(m.FromIndex, m.ToIndex, func(i int) {
					if href[i] == "" {
						href[i] = u
					}
				})
			}
		}
		for _, item := range blk.Data.URLs {
			if u := safeExternalURL(item.Text); u != "" {
				applyRange(item.FromIndex, item.ToIndex, func(i int) {
					if href[i] == "" {
						href[i] = u
					}
				})
			}
		}
	}

	var out strings.Builder
	i := 0
	for i < n {
		j := i + 1
		for j < n && bold[j] == bold[i] && ital[j] == ital[i] && code[j] == code[i] && href[j] == href[i] {
			j++
		}
		segment := string(utf16.Decode(u16[i:j]))
		escaped := escapeWithBreaks(segment)
		if code[i] {
			escaped = "<code>" + escaped + "</code>"
		}
		if ital[i] {
			escaped = "<em>" + escaped + "</em>"
		}
		if bold[i] {
			escaped = "<strong>" + escaped + "</strong>"
		}
		if href[i] != "" {
			escaped = fmt.Sprintf(`<a href="%s">%s</a>`, stdhtml.EscapeString(href[i]), escaped)
		}
		out.WriteString(escaped)
		i = j
	}
	return strings.TrimSpace(out.String())
}

func renderTweetTextHTML(text string, urlEntities []gqlURLEntity, rtTags []gqlRichTextTag) string {
	// 按 URL 实体替换为可读链接并保留自然段落。
	u16 := utf16.Encode([]rune(text))
	n := len(u16)
	bold := make([]bool, n)
	ital := make([]bool, n)
	for _, tag := range rtTags {
		start := max(0, tag.FromIndex)
		end := min(n, tag.ToIndex)
		for _, typ := range tag.RichTextTypes {
			switch strings.ToLower(strings.TrimSpace(typ)) {
			case "bold":
				for i := start; i < end; i++ {
					bold[i] = true
				}
			case "italic":
				for i := start; i < end; i++ {
					ital[i] = true
				}
			}
		}
	}

	// 建立短链替换映射（按原文匹配替换，兼容未附带精确 indices 的长推文）。
	replacements := make([]gqlURLEntity, 0, len(urlEntities))
	for _, ue := range urlEntities {
		if ue.URL != "" && safeExternalURL(ue.ExpandedURL) != "" {
			replacements = append(replacements, ue)
		}
	}
	sort.SliceStable(replacements, func(i, j int) bool {
		return len(replacements[i].URL) > len(replacements[j].URL)
	})

	// 先渲染含行内样式的安全 HTML 字符串。
	var styled strings.Builder
	for i := 0; i < n; {
		j := i + 1
		for j < n && bold[j] == bold[i] && ital[j] == ital[i] {
			j++
		}
		seg := stdhtml.EscapeString(string(utf16.Decode(u16[i:j])))
		if ital[i] {
			seg = "<em>" + seg + "</em>"
		}
		if bold[i] {
			seg = "<strong>" + seg + "</strong>"
		}
		styled.WriteString(seg)
		i = j
	}
	rendered := styled.String()
	for _, ue := range replacements {
		targetURL := safeExternalURL(ue.ExpandedURL)
		display := strings.TrimSpace(ue.DisplayURL)
		if display == "" {
			display = targetURL
		}
		shortEsc := stdhtml.EscapeString(ue.URL)
		anchor := fmt.Sprintf(`<a href="%s">%s</a>`, stdhtml.EscapeString(targetURL), stdhtml.EscapeString(display))
		rendered = strings.ReplaceAll(rendered, shortEsc, anchor)
	}

	rendered = strings.ReplaceAll(rendered, "\r\n", "\n")
	rawParas := strings.Split(rendered, "\n\n")
	var out strings.Builder
	for _, p := range rawParas {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p = strings.ReplaceAll(p, "\n", "<br>")
		out.WriteString("<p>" + p + "</p>\n")
	}
	return out.String()
}

func stripMediaShortURLs(text string, mediaURLs map[string]bool) string {
	out := text
	for u := range mediaURLs {
		out = strings.ReplaceAll(out, u, "")
	}
	// 清理因删除末尾媒体短链遗留的多余空格，保留段落换行。
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func escapeWithBreaks(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(stdhtml.EscapeString(s), "\n", "<br>")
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

func parseTwitterTime(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if t, err := time.Parse(time.RubyDate, raw); err == nil {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UnixMilli()
	}
	return 0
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
	totalRunes := 0
	truncated := false
	for _, p := range paragraphs {
		if len(preview) >= maxParas {
			truncated = true
			break
		}
		runes := []rune(p)
		if totalRunes+len(runes) > maxRunes {
			remain := maxRunes - totalRunes
			if remain > 20 {
				preview = append(preview, strings.TrimSpace(string(runes[:remain])))
			}
			truncated = true
			break
		}
		preview = append(preview, p)
		totalRunes += len(runes)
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

func derivePostTitle(authorName, authorHandle string, paragraphs []string, postID string) string {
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
		return author + " - X " + postID
	default:
		return "X " + postID
	}
}

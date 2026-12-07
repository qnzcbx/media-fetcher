package xiaohongshu

import (
	"fmt"
	stdhtml "html"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"media-fetcher/core/extractor"
)

var (
	topicTagRe     = regexp.MustCompile(`#([^#\r\n\[]{1,80})\[话题\]#`)
	inlineURLRe    = regexp.MustCompile(`https?://[^\s<>"'，。！？；【】（）]+`)
	maxFallbackLen = 40
)

type articleImageSpec struct {
	photoIndex int
	url        string
	backupURLs []string
	ext        string
	isLive     bool
}

// buildArticleWork 从小红书笔记构建公共 ArticleWork，复用 TXT/Markdown/DOCX/EPUB 归档链路。
// 严格仅包含作者本人标题、正文、话题、提及、时间戳与有序静态图片/媒体引用，不混入评论或推荐笔记。
func buildArticleWork(note *xhsNote, canonical string, imgSpecs []articleImageSpec, unavailableImages int) *extractor.ArticleWork {
	if note == nil {
		return nil
	}
	rawTitle := strings.TrimSpace(note.Title)
	cleanedDesc := cleanNoteDesc(note.Desc)
	if rawTitle == "" && cleanedDesc == "" {
		return nil
	}

	authorName := noteAuthorName(note.User)
	authorHandle := strings.TrimSpace(note.User.UserID)

	title := rawTitle
	if title == "" {
		title = deriveFallbackTitle(cleanedDesc, authorName, note.NoteID)
	}

	var body strings.Builder
	var paragraphs []string

	if cleanedDesc != "" {
		lines := splitNaturalParagraphs(cleanedDesc)
		for _, p := range lines {
			paragraphs = append(paragraphs, p)
			fmt.Fprintf(&body, "<p>%s</p>\n", renderParagraphHTML(p))
		}
	}

	// 若存在结构化 atUserList 且正文中未显式包含，补充提及信息
	var extraMentions []string
	for _, at := range note.AtUserList {
		name := strings.TrimSpace(at.NickName)
		if name == "" {
			name = strings.TrimSpace(at.Name)
		}
		if name != "" && !strings.Contains(cleanedDesc, "@"+name) {
			extraMentions = append(extraMentions, "@"+name)
		}
	}
	if len(extraMentions) > 0 {
		line := "提及用户：" + strings.Join(extraMentions, " ")
		paragraphs = append(paragraphs, line)
		fmt.Fprintf(&body, "<p>%s</p>\n", stdhtml.EscapeString(line))
	}

	// 若结构化 tagList 中存在正文未出现的话题标签，补充至末尾
	var extraTags []string
	for _, tg := range note.TagList {
		name := strings.TrimSpace(tg.Name)
		if name != "" && !strings.Contains(cleanedDesc, "#"+name) {
			extraTags = append(extraTags, "#"+name)
		}
	}
	if len(extraTags) > 0 {
		line := "话题标签：" + strings.Join(extraTags, " ")
		paragraphs = append(paragraphs, line)
		fmt.Fprintf(&body, "<p>%s</p>\n", stdhtml.EscapeString(line))
	}

	// 按原帖顺序挂载静态图片；实况与视频保留静态封面/静态图及关联说明，不强行嵌入 MP4
	var images []extractor.ImageItem
	for _, sp := range imgSpecs {
		if !IsCoverURL(sp.url) {
			continue
		}
		ext := sp.ext
		if ext == "" || ext == "heic" {
			ext = "jpg"
		}
		idx := len(images) + 1
		images = append(images, extractor.ImageItem{
			Index:      idx,
			URL:        sp.url,
			BackupURLs: sp.backupURLs,
			Filename:   fmt.Sprintf("xiaohongshu-%02d.%s", sp.photoIndex, ext),
		})
		alt := fmt.Sprintf("图 %02d", sp.photoIndex)
		if sp.isLive {
			alt = fmt.Sprintf("图 %02d（实况静态图）", sp.photoIndex)
		}
		fmt.Fprintf(&body, "\n<figure><img data-image=\"%d\" alt=\"%s\"></figure>\n", idx, stdhtml.EscapeString(alt))
		if sp.isLive {
			fmt.Fprintf(&body, "<p>[实况动态片段 #%02d：可于媒体资源模式单独下载原始 MP4]</p>\n", sp.photoIndex)
		}
	}

	if note.Type == "video" && note.Video != nil {
		fmt.Fprintf(&body, "\n<p>[视频附件：原始视频可于媒体资源模式下载，来源：<a href=\"%s\">%s</a>]</p>\n",
			stdhtml.EscapeString(canonical), stdhtml.EscapeString(canonical))
	}

	if unavailableImages > 0 {
		warn := fmt.Sprintf("注：本笔记有 %d 张图片暂不可用，当前图文归档不包含缺失图片。", unavailableImages)
		paragraphs = append(paragraphs, warn)
		fmt.Fprintf(&body, "\n<p>%s</p>\n", stdhtml.EscapeString(warn))
	}

	// 预览段落（无正文但有标题时至少保留标题行）
	if len(paragraphs) == 0 && rawTitle != "" {
		paragraphs = []string{rawTitle}
		fmt.Fprintf(&body, "<p>%s</p>\n", stdhtml.EscapeString(rawTitle))
	}

	coverURL := ""
	if len(note.ImageList) > 0 {
		coverURL = pickPreviewCover(note.ImageList[0])
	}

	wordCount := countVisibleRunes(cleanedDesc)
	if wordCount == 0 {
		wordCount = countVisibleRunes(rawTitle)
	}

	kind := "post"
	if wordCount >= 500 {
		kind = "long_post"
	}

	// 严格区分：部分图片不可用时不伪装为完整图文归档（仍允许基于完整正文阅读/归档，但标明 Truncated=true）
	previewParagraphs, previewTruncated := clipPreviewParagraphs(paragraphs, 6, 420)
	isTruncated := previewTruncated || unavailableImages > 0

	return &extractor.ArticleWork{
		ID:            note.NoteID,
		Kind:          kind,
		Title:         title,
		Author:        authorName,
		AuthorHandle:  authorHandle,
		SourceURL:     canonical,
		CoverURL:      coverURL,
		PublishedAt:   int64(note.Time),
		UpdatedAt:     int64(note.LastUpdateTime),
		WordCount:     wordCount,
		Paragraphs:    previewParagraphs,
		Truncated:     isTruncated,
		Complete:      true,
		DefaultFormat: "md",
		HTML:          strings.TrimSpace(body.String()),
		Images:        images,
	}
}

func noteAuthorName(u xhsUser) string {
	if s := strings.TrimSpace(u.NickName); s != "" {
		return s
	}
	return strings.TrimSpace(u.Nickname)
}

// cleanNoteDesc 清理小红书特有的 [话题] 后缀并规范换行，保留原始 Emoji、标点与自然段落。
func cleanNoteDesc(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = topicTagRe.ReplaceAllString(s, "#$1")
	return strings.TrimSpace(s)
}

func splitNaturalParagraphs(text string) []string {
	rawLines := strings.Split(text, "\n")
	var out []string
	var buf []string
	flush := func() {
		if len(buf) == 0 {
			return
		}
		out = append(out, strings.Join(buf, "\n"))
		buf = nil
	}
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		buf = append(buf, trimmed)
	}
	flush()
	return out
}

func renderParagraphHTML(p string) string {
	lines := strings.Split(p, "\n")
	for i, line := range lines {
		lines[i] = linkifyEscapedText(line)
	}
	return strings.Join(lines, "<br>")
}

func linkifyEscapedText(s string) string {
	locs := inlineURLRe.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return stdhtml.EscapeString(s)
	}
	var b strings.Builder
	pos := 0
	for _, loc := range locs {
		b.WriteString(stdhtml.EscapeString(s[pos:loc[0]]))
		raw := s[loc[0]:loc[1]]
		clean := strings.TrimRight(raw, `,.)]）》】`)
		trailing := raw[len(clean):]
		if u, err := url.Parse(clean); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil {
			esc := stdhtml.EscapeString(clean)
			fmt.Fprintf(&b, `<a href="%s">%s</a>`, esc, esc)
		} else {
			b.WriteString(stdhtml.EscapeString(clean))
		}
		b.WriteString(stdhtml.EscapeString(trailing))
		pos = loc[1]
	}
	b.WriteString(stdhtml.EscapeString(s[pos:]))
	return b.String()
}

// deriveFallbackTitle 为无原生标题的笔记从正文首个非空自然段提取简洁标题，避免阅读器标题占多行。
func deriveFallbackTitle(cleanedDesc, author, noteID string) string {
	for _, p := range splitNaturalParagraphs(cleanedDesc) {
		firstLine := strings.TrimSpace(strings.Split(p, "\n")[0])
		if firstLine == "" {
			continue
		}
		compact := strings.Join(strings.Fields(firstLine), " ")
		if r := []rune(compact); len(r) > maxFallbackLen {
			return strings.TrimSpace(string(r[:maxFallbackLen])) + "…"
		}
		return compact
	}
	if author != "" {
		return author + " 的小红书笔记"
	}
	return "小红书笔记 " + noteID
}

func countVisibleRunes(s string) int {
	n := 0
	for _, r := range s {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n
}

func clipPreviewParagraphs(paragraphs []string, maxParas, maxRunes int) ([]string, bool) {
	if len(paragraphs) == 0 {
		return nil, false
	}
	var out []string
	total := 0
	for i, p := range paragraphs {
		if i >= maxParas {
			return out, true
		}
		r := []rune(p)
		if total+len(r) > maxRunes {
			remain := maxRunes - total
			if remain > 12 {
				out = append(out, strings.TrimSpace(string(r[:remain])))
			}
			return out, true
		}
		out = append(out, p)
		total += len(r)
	}
	return out, false
}

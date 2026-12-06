package bluesky

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	stdhtml "html"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
)

type facetByteSlice struct {
	ByteStart int `json:"byteStart"`
	ByteEnd   int `json:"byteEnd"`
}

// richtextFacet 对应 AT Protocol app.bsky.richtext.facet（偏移量以 UTF-8 字节计）。
type richtextFacet struct {
	Index    facetByteSlice `json:"index"`
	Features []facetFeature `json:"features"`
}

type facetFeature struct {
	Type string `json:"$type"`
	URI  string `json:"uri"`
	DID  string `json:"did"`
	Tag  string `json:"tag"`
}

type recordRef struct {
	URI string `json:"uri"`
	CID string `json:"cid"`
}

type viewRecordRef struct {
	Type   string `json:"$type"`
	URI    string `json:"uri"`
	Author struct {
		DID, Handle, DisplayName string
	} `json:"author"`
	Record *viewRecordRef `json:"record"`
}

type mediaOutcome struct {
	expectedImages int
	resolvedImages int
	expectedVideos int
	resolvedVideos int
	alts           []string
	imageItems     []extractor.MediaItem
	videoItems     []extractor.MediaItem
}

func buildArticleWork(t target, post postView, outcome mediaOutcome) *extractor.ArticleWork {
	rawText := strings.TrimSpace(post.Record.Text)
	extLink := extractExternalCard(post.Record.Embed, post.Embed)
	quotedLink := extractQuotedPostLink(post.Record.Embed, post.Embed)

	// 纯无字无外链无引用的纯媒体帖，不构造空文章对象（保持纯媒体选择器体验）。
	if rawText == "" && extLink == nil && quotedLink == "" {
		return nil
	}

	authorName := strings.TrimSpace(post.Author.DisplayName)
	authorHandle := strings.TrimSpace(post.Author.Handle)
	if authorName == "" {
		authorName = authorHandle
	}
	if authorName == "" {
		authorName = post.Author.DID
	}

	var body strings.Builder
	if rawText != "" {
		body.WriteString(renderRichTextHTML(post.Record.Text, post.Record.Facets))
	}

	// 外链卡片：仅保留标题、简介与安全链接，不抓取目标网页，也不把外链缩略图当成帖子原图。
	if extLink != nil {
		label := extLink.title
		if label == "" {
			label = extLink.uri
		}
		if !strings.Contains(body.String(), stdhtml.EscapeString(extLink.uri)) {
			fmt.Fprintf(&body, "\n<p>附加链接：<a href=\"%s\">%s</a></p>\n",
				stdhtml.EscapeString(extLink.uri), stdhtml.EscapeString(label))
		}
		if extLink.description != "" {
			fmt.Fprintf(&body, "<blockquote><p>%s</p></blockquote>\n", stdhtml.EscapeString(extLink.description))
		}
	}

	// 关联图片：复用已验证过的 PDS Blob / CDN 全尺寸地址，并按帖子原序嵌入 alt 文本。
	var images []extractor.ImageItem
	for _, item := range outcome.imageItems {
		if len(item.ProgressiveStreams) == 0 {
			continue
		}
		stream := item.ProgressiveStreams[0]
		if stream.URL == "" {
			continue
		}
		idx := len(images) + 1
		ext := stream.Container
		if ext == "" {
			ext = "jpg"
		}
		alt := ""
		if item.Index >= 1 && item.Index <= len(outcome.alts) {
			alt = strings.TrimSpace(outcome.alts[item.Index-1])
		}
		img := extractor.ImageItem{
			Index:    idx,
			URL:      stream.URL,
			Filename: fmt.Sprintf("bluesky-%02d.%s", idx, ext),
			Size:     stream.Size,
		}
		// 若主地址为 PDS Blob 且存在已验证的 cdn.bsky.app 全尺寸备选地址，保留作为回退。
		if strings.HasSuffix(stream.StreamKey, ":blob") {
			if backup := fullsizeFallbackForItem(post.Record.Embed, post.Embed, t.actor, item.Index); backup != "" {
				img.BackupURLs = []string{backup}
			}
		}
		images = append(images, img)
		if alt != "" {
			fmt.Fprintf(&body, "\n<figure><img data-image=\"%d\" alt=\"%s\"><figcaption>%s</figcaption></figure>\n",
				idx, stdhtml.EscapeString(alt), stdhtml.EscapeString(alt))
		} else {
			fmt.Fprintf(&body, "\n<figure><img data-image=\"%d\" alt=\"\"></figure>\n", idx)
		}
	}

	if outcome.expectedImages > outcome.resolvedImages {
		missing := outcome.expectedImages - outcome.resolvedImages
		if outcome.resolvedImages == 0 {
			fmt.Fprintf(&body, "\n<p><em>注：原帖包含 %d 张图片，当前解析不可用，本归档仅保存文字正文。</em></p>\n", missing)
		} else {
			fmt.Fprintf(&body, "\n<p><em>注：原帖另有 %d 张图片当前不可用，已略过。</em></p>\n", missing)
		}
	}

	// 视频附件保留合理引用说明，不强制嵌入电子书。
	if outcome.expectedVideos > 0 {
		if outcome.resolvedVideos > 0 {
			fmt.Fprintf(&body, "\n<p>附件视频：<a href=\"%s\">见 Bluesky 原帖</a></p>\n", stdhtml.EscapeString(t.link()))
		} else {
			fmt.Fprintf(&body, "\n<p>附件视频：<a href=\"%s\">见 Bluesky 原帖</a>（当前视频 Blob 不可用）</p>\n", stdhtml.EscapeString(t.link()))
		}
	}

	// 引用帖仅保留引用关系与对应原帖链接，绝不将引用作者正文并入当前作者正文。
	if quotedLink != "" {
		fmt.Fprintf(&body, "\n<p>引用帖子：<a href=\"%s\">%s</a></p>\n",
			stdhtml.EscapeString(quotedLink), stdhtml.EscapeString(quotedLink))
	}

	// 保留 DID 身份信息以便归档可追溯。
	if validDID(post.Author.DID) {
		fmt.Fprintf(&body, "\n<p>作者标识：%s</p>\n", stdhtml.EscapeString(post.Author.DID))
	}

	bodyHTML := strings.TrimSpace(body.String())
	if bodyHTML == "" {
		return nil
	}

	var publishedAt int64
	if ts := strings.TrimSpace(post.Record.CreatedAt); ts != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			publishedAt = parsed.UnixMilli()
		} else if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
			publishedAt = parsed.UnixMilli()
		}
	}

	paragraphs, truncated := previewParagraphs(bodyHTML, 24, 1800)
	title := postTitle(post, t.key)

	return &extractor.ArticleWork{
		ID:            t.uri(),
		Kind:          "post",
		Title:         title,
		Author:        authorName,
		AuthorHandle:  authorHandle,
		SourceURL:     t.link(),
		PublishedAt:   publishedAt,
		WordCount:     countArticleWords(rawText),
		Paragraphs:    paragraphs,
		Truncated:     truncated,
		Complete:      true,
		DefaultFormat: "md",
		HTML:          bodyHTML,
		Images:        images,
	}
}

type externalCard struct {
	uri         string
	title       string
	description string
}

func extractExternalCard(record *recordEmbed, view *embedView) *externalCard {
	if record != nil && record.Type == "app.bsky.embed.recordWithMedia" {
		record = record.Media
		if view != nil && view.Type == "app.bsky.embed.recordWithMedia#view" {
			view = view.Media
		}
	}
	if record == nil || record.Type != "app.bsky.embed.external" {
		return nil
	}
	// 已作为直连 GIF 媒体识别的外链不重复作为外链卡片输出。
	if u, err := url.Parse(record.External.URI); err == nil && isDirectGIF(u) {
		return nil
	}
	rawURI := safeHTTPURL(record.External.URI)
	if rawURI == "" && view != nil && view.Type == "app.bsky.embed.external#view" {
		rawURI = safeHTTPURL(view.External.URI)
	}
	if rawURI == "" {
		return nil
	}
	title := strings.TrimSpace(record.External.Title)
	desc := strings.TrimSpace(record.External.Description)
	if view != nil && view.Type == "app.bsky.embed.external#view" {
		if title == "" {
			title = strings.TrimSpace(view.External.Title)
		}
		if desc == "" {
			desc = strings.TrimSpace(view.External.Description)
		}
	}
	return &externalCard{uri: rawURI, title: title, description: desc}
}

func extractQuotedPostLink(record *recordEmbed, view *embedView) string {
	var quotedURI string
	var handle string

	if record != nil {
		switch record.Type {
		case "app.bsky.embed.record":
			if record.Record != nil {
				quotedURI = record.Record.URI
			}
		case "app.bsky.embed.recordWithMedia":
			if record.Record != nil && record.Record.Record != nil {
				quotedURI = record.Record.Record.URI
			} else if record.Record != nil {
				quotedURI = record.Record.URI
			}
		}
	}
	if view != nil && view.Record != nil {
		ref := view.Record
		if ref.Record != nil && ref.URI == "" {
			ref = ref.Record
		}
		if quotedURI == "" && ref.URI != "" {
			quotedURI = ref.URI
		}
		if ref.Author.Handle != "" && validDomain(strings.ToLower(ref.Author.Handle)) {
			handle = strings.ToLower(ref.Author.Handle)
		}
	}
	if quotedURI == "" {
		return ""
	}
	qt, err := parseURL(quotedURI)
	if err != nil {
		return ""
	}
	if handle != "" {
		return "https://bsky.app/profile/" + handle + "/post/" + qt.key
	}
	return qt.link()
}

func fullsizeFallbackForItem(record *recordEmbed, view *embedView, did string, index int) string {
	if record != nil && view != nil && record.Type == "app.bsky.embed.recordWithMedia" && view.Type == record.Type+"#view" {
		record, view = record.Media, view.Media
	}
	if record == nil || view == nil || index < 1 {
		return ""
	}
	switch record.Type {
	case "app.bsky.embed.images":
		if index <= len(record.Images) && index <= len(view.Images) {
			cid := record.Images[index-1].Image.Ref.Link
			raw := view.Images[index-1].Fullsize
			if fullsizeImage(raw, did, cid) {
				return raw
			}
		}
	case "app.bsky.embed.gallery":
		if index <= len(record.Items) && index <= len(view.Items) {
			cid := record.Items[index-1].Image.Ref.Link
			raw := view.Items[index-1].Fullsize
			if fullsizeImage(raw, did, cid) {
				return raw
			}
		}
	}
	return ""
}

// --- UTF-8 字节偏移量 Rich Text Facets 安全渲染 ---

type validatedFacet struct {
	start int
	end   int
	href  string
}

func isUTF8Boundary(s string, pos int) bool {
	if pos < 0 || pos > len(s) {
		return false
	}
	return pos == 0 || pos == len(s) || utf8.RuneStart(s[pos])
}

func resolveFacetHref(features []facetFeature) string {
	for _, f := range features {
		switch f.Type {
		case "app.bsky.richtext.facet#link":
			if u := safeHTTPURL(f.URI); u != "" {
				return u
			}
		case "app.bsky.richtext.facet#mention":
			did := strings.TrimSpace(f.DID)
			if validDID(did) {
				return "https://bsky.app/profile/" + did
			}
		case "app.bsky.richtext.facet#tag":
			tag := strings.TrimSpace(f.Tag)
			if tag != "" && len(tag) <= 128 && !strings.ContainsAny(tag, "/?#\r\n") {
				return "https://bsky.app/hashtag/" + url.PathEscape(tag)
			}
		}
	}
	return ""
}

func normalizeFacets(text string, facets []richtextFacet) []validatedFacet {
	if len(facets) == 0 || text == "" {
		return nil
	}
	valid := make([]validatedFacet, 0, len(facets))
	for _, f := range facets {
		s, e := f.Index.ByteStart, f.Index.ByteEnd
		if s < 0 || e <= s || e > len(text) {
			continue
		}
		if !isUTF8Boundary(text, s) || !isUTF8Boundary(text, e) {
			continue
		}
		href := resolveFacetHref(f.Features)
		if href == "" {
			continue
		}
		valid = append(valid, validatedFacet{start: s, end: e, href: href})
	}
	sort.SliceStable(valid, func(i, j int) bool {
		if valid[i].start != valid[j].start {
			return valid[i].start < valid[j].start
		}
		return valid[i].end > valid[j].end
	})
	// 丢弃与前一个有效区间重叠的异常 facet，避免正文重复或截断。
	nonOverlapping := valid[:0]
	cursor := 0
	for _, f := range valid {
		if f.start < cursor {
			continue
		}
		nonOverlapping = append(nonOverlapping, f)
		cursor = f.end
	}
	return nonOverlapping
}

// renderRichTextHTML 按 UTF-8 字节偏移渲染 Bluesky 正文与 facets，并安全切分为自然段落。
func renderRichTextHTML(raw string, facets []richtextFacet) string {
	// 仅在不破坏字节偏移的前提下对原始文本按字节定位段落（CRLF 需保留原始字节索引，不先做全量 ReplaceAll）。
	valid := normalizeFacets(raw, facets)

	type paraSpan struct{ start, end int }
	var spans []paraSpan
	n := len(raw)
	pStart := 0
	i := 0
	for i < n {
		// 识别空行分隔：\n\n 或 \r\n\r\n 或 \n\r\n。
		sepLen := blankLineLenAt(raw, i)
		if sepLen > 0 {
			spans = append(spans, paraSpan{pStart, i})
			i += sepLen
			pStart = i
			continue
		}
		i++
	}
	if pStart <= n {
		spans = append(spans, paraSpan{pStart, n})
	}

	var out strings.Builder
	fIdx := 0
	for _, sp := range spans {
		trimmed := strings.TrimSpace(raw[sp.start:sp.end])
		if trimmed == "" {
			for fIdx < len(valid) && valid[fIdx].end <= sp.end {
				fIdx++
			}
			continue
		}
		// 跳过起始前已结束的 facet。
		for fIdx < len(valid) && valid[fIdx].end <= sp.start {
			fIdx++
		}
		var para strings.Builder
		cursor := sp.start
		for fIdx < len(valid) && valid[fIdx].start < sp.end {
			f := valid[fIdx]
			// 跨段落边界的异常 facet 按当前段落安全截断渲染，不破坏 HTML 嵌套。
			fs := max(f.start, sp.start)
			fe := min(f.end, sp.end)
			if fs > cursor {
				writeEscapedLines(&para, raw[cursor:fs])
			}
			if fe > fs {
				fmt.Fprintf(&para, `<a href="%s">`, stdhtml.EscapeString(f.href))
				writeEscapedLines(&para, raw[fs:fe])
				para.WriteString("</a>")
				cursor = fe
			}
			if f.end <= sp.end {
				fIdx++
			} else {
				break
			}
		}
		if cursor < sp.end {
			writeEscapedLines(&para, raw[cursor:sp.end])
		}
		content := strings.TrimSpace(para.String())
		if content != "" {
			out.WriteString("<p>")
			out.WriteString(content)
			out.WriteString("</p>\n")
		}
	}
	return strings.TrimSpace(out.String())
}

func blankLineLenAt(s string, i int) int {
	// 匹配一个换行符后紧跟可选空白行再加一个换行符。
	first := newlineLenAt(s, i)
	if first == 0 {
		return 0
	}
	j := i + first
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	second := newlineLenAt(s, j)
	if second == 0 {
		return 0
	}
	end := j + second
	// 合并连续更多空行。
	for end < len(s) {
		k := end
		for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
			k++
		}
		more := newlineLenAt(s, k)
		if more == 0 {
			break
		}
		end = k + more
	}
	return end - i
}

func newlineLenAt(s string, i int) int {
	if i >= len(s) {
		return 0
	}
	if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
		return 2
	}
	if s[i] == '\n' || s[i] == '\r' {
		return 1
	}
	return 0
}

func writeEscapedLines(b *strings.Builder, s string) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	parts := strings.Split(s, "\n")
	for idx, p := range parts {
		if idx > 0 {
			b.WriteString("<br>")
		}
		b.WriteString(stdhtml.EscapeString(p))
	}
}

func safeHTTPURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	return u.String()
}

func previewParagraphs(bodyHTML string, maxParas, maxRunes int) ([]string, bool) {
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(bodyHTML), root)
	if err != nil {
		return nil, false
	}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	paragraphs := lofter.TextParagraphs(root)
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

func countArticleWords(text string) int {
	total := 0
	inWord := false
	for _, r := range text {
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
	return total
}

// --- Bluesky 文章插图安全客户端与完整性校验（复用现有 PDS/CDN 安全边界） ---

func parseBlobQuery(raw string) (string, string, bool) {
	u, err := url.Parse(raw)
	if err != nil || !publicHTTPS(u) || u.Path != "/xrpc/com.atproto.sync.getBlob" || u.Fragment != "" {
		return "", "", false
	}
	q := u.Query()
	if len(q) != 2 {
		return "", "", false
	}
	did := q.Get("did")
	cid := q.Get("cid")
	if !validDID(did) || !blobPattern.MatchString(cid) {
		return "", "", false
	}
	return did, cid, true
}

func isFullsizeCDNImage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || !publicHTTPS(u) || u.Host != "cdn.bsky.app" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	rest, ok := strings.CutPrefix(u.Path, "/img/feed_fullsize/plain/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || !validDID(parts[0]) {
		return false
	}
	cid := strings.TrimSuffix(parts[1], "@jpeg")
	return blobPattern.MatchString(cid)
}

// ArticleImageClient 为公共文章归档器返回受控的 Bluesky 插图下载客户端，
// 保持原有自托管 PDS 公网 IP、DID/CID 格式、CDN 路径与直连 GIF 边界。
func ArticleImageClient(raw string) (*http.Client, error) {
	if isFullsizeCDNImage(raw) || IsCoverURL(raw) {
		return PreviewClient(), nil
	}
	if _, _, ok := parseBlobQuery(raw); ok {
		return MediaClient(), nil
	}
	if u, err := url.Parse(raw); err == nil && isDirectGIF(u) {
		return clientFor(isDirectGIF, 30*time.Second), nil
	}
	return nil, fmt.Errorf("%w：Bluesky 文章图片地址超出受信任来源边界", extractor.ErrAPIDenied)
}

// VerifyArticleImage 对通过 PDS getBlob 下载的文章插图强制执行 CIDv1 SHA-256 完整性校验。
func VerifyArticleImage(ctx context.Context, raw, path string) error {
	_, cid, isBlob := parseBlobQuery(raw)
	if !isBlob {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	hash := sha256.New()
	buf := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(buf)
		if n > 0 {
			hash.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	gotCID := "b" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).
		EncodeToString(hash.Sum([]byte{1, 0x55, 0x12, 0x20})))
	if gotCID != cid {
		return errors.New("Bluesky 文章插图内容与帖子 Blob 哈希不一致")
	}
	return nil
}

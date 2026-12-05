package booksource

import (
	"context"
	"errors"
	"mime"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/extractor"
)

const maxSearchResults = 12

// SearchRule 定义单个已配置书源的可选站内搜索能力，仅用于发现候选作品。
type SearchRule struct {
	URL         string `json:"url"`
	Format      string `json:"format,omitempty"` // "html"（默认）或 "json"
	Results     string `json:"results"`
	Title       string `json:"title"`
	Author      string `json:"author,omitempty"`
	Link        string `json:"link,omitempty"`
	URLTemplate string `json:"urlTemplate,omitempty"`
	ID          string `json:"id,omitempty"`
	Edition     string `json:"edition,omitempty"`
}

// SearchCandidate 表示书源站内搜索返回的一条结构化候选作品。
type SearchCandidate struct {
	SourceID   string
	SourceName string
	Revision   string
	Title      string
	Author     string
	Edition    string
	BookURL    string
}

func (s *Source) HasSearch() bool {
	return s != nil && s.rule.Search != nil
}

func (s *Source) usesJSONBook() bool {
	return strings.EqualFold(s.rule.DataFormat, "json") ||
		s.rule.BookAPI != "" ||
		s.rule.EmbedScript != "" ||
		s.rule.EmbedVar != ""
}

func (s *Source) usesJSONChapter() bool {
	return strings.EqualFold(s.rule.DataFormat, "json") ||
		s.rule.ChapterAPI != "" ||
		s.rule.EmbedScript != "" ||
		s.rule.EmbedVar != ""
}

func (s *Source) jsonPage(ctx context.Context, target *url.URL) (any, *url.URL, error) {
	data, contentType, final, err := s.get(ctx, target, "application/json,text/plain;q=0.5", maxJSONBytes)
	if err != nil {
		return nil, nil, err
	}
	if contentType != "" {
		format, _, err := mime.ParseMediaType(contentType)
		if err != nil || (format != "application/json" && format != "text/json" && format != "text/plain" && !strings.HasSuffix(format, "+json")) {
			return nil, nil, errors.New("书源接口响应不是 JSON")
		}
	}
	root, err := decodeBoundedJSON(data)
	if err != nil {
		return nil, nil, err
	}
	if s.rule.Blocked != "" && jsonBool(root, s.rule.Blocked) {
		return nil, nil, extractor.ErrAPIDenied
	}
	return root, final, nil
}

func (s *Source) embeddedJSONPage(ctx context.Context, target *url.URL) (any, *url.URL, error) {
	doc, raw, final, err := s.pageWithRaw(ctx, target)
	if err != nil {
		return nil, nil, err
	}
	root, err := extractEmbeddedJSON(doc, raw, s.rule.EmbedScript, s.rule.EmbedVar)
	if err != nil {
		return nil, nil, err
	}
	if s.rule.Blocked != "" && validJSONPath(s.rule.Blocked) && jsonBool(root, s.rule.Blocked) {
		return nil, nil, extractor.ErrAPIDenied
	}
	return root, final, nil
}

func (s *Source) resolveWithFragment(from *url.URL, raw string) (*url.URL, error) {
	ref, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil, errors.New("无效的书源链接")
	}
	if ref.Scheme == "http" && ref.User == nil && strings.EqualFold(ref.Host, s.base.Host) {
		ref.Scheme = "https"
	}
	u := from.ResolveReference(ref)
	if s.fragmentPattern == nil {
		u.Fragment, u.RawFragment = "", ""
	}
	if !s.allowed(u) {
		return nil, errors.New("书源链接超出站点范围")
	}
	return u, nil
}

func (s *Source) captureBookVars(u *url.URL) map[string]string {
	vars := map[string]string{}
	for k, v := range extractNamedCaptures(s.pattern, u.Path) {
		vars[k] = v
	}
	for k, v := range extractNamedCaptures(s.fragmentPattern, u.Fragment) {
		vars[k] = v
	}
	if id, ok := vars["id"]; ok {
		if _, has := vars["bookId"]; !has {
			vars["bookId"] = id
		}
	}
	return vars
}

func (s *Source) inspectStructured(ctx context.Context, canonical *url.URL) (Book, error) {
	vars := s.captureBookVars(canonical)

	var (
		root any
		from *url.URL
		err  error
	)
	switch {
	case s.rule.BookAPI != "":
		rendered, rerr := renderTemplate(s.rule.BookAPI, vars, "")
		if rerr != nil {
			return Book{}, rerr
		}
		apiURL, rerr := s.resolve(s.base, rendered)
		if rerr != nil {
			return Book{}, rerr
		}
		root, from, err = s.jsonPage(ctx, apiURL)
	case s.rule.EmbedScript != "" || s.rule.EmbedVar != "":
		fetchTarget := *canonical
		fetchTarget.Fragment, fetchTarget.RawFragment = "", ""
		root, from, err = s.embeddedJSONPage(ctx, &fetchTarget)
	default:
		fetchTarget := *canonical
		fetchTarget.Fragment, fetchTarget.RawFragment = "", ""
		root, from, err = s.jsonPage(ctx, &fetchTarget)
	}
	if err != nil {
		return Book{}, err
	}

	b := Book{
		ID:               digest(s.rule.ID + "\x00" + canonical.String()),
		Title:            jsonLabel(root, s.rule.Title, 512),
		Author:           jsonLabel(root, s.rule.Author, 512),
		Description:      jsonString(root, s.rule.Description, 8192),
		Status:           jsonLabel(root, s.rule.Status, 64),
		Language:         s.rule.Language,
		Edition:          s.rule.Edition,
		SourceID:         s.rule.ID,
		SourceName:       s.rule.Name,
		SourceURL:        canonical.String(),
		Revision:         s.revision,
		ActiveSourceKind: "original",
	}
	if b.Title == "" {
		return Book{}, errors.New("书源未返回作品标题")
	}
	if rawCover := jsonString(root, s.rule.Cover, 2048); rawCover != "" {
		if imgURL, cerr := s.resolve(from, rawCover); cerr == nil {
			b.Cover = imgURL.String()
		}
	}

	// 读取目录 JSON（可选独立 tocApi 或直接从作品 JSON 提取）。
	tocRoot := root
	tocFrom := from
	if s.rule.TOCAPI != "" {
		rendered, rerr := renderTemplate(s.rule.TOCAPI, vars, "")
		if rerr != nil {
			return Book{}, rerr
		}
		tocURL, rerr := s.resolve(s.base, rendered)
		if rerr != nil {
			return Book{}, rerr
		}
		tocRoot, tocFrom, err = s.jsonPage(ctx, tocURL)
		if err != nil {
			return Book{}, err
		}
	}

	visited, seenChapters := map[string]bool{}, map[string]bool{}
	titleField := s.rule.ChapterTitle
	if titleField == "" {
		titleField = "title"
	}
	for page := 0; page < maxPages; page++ {
		if visited[tocFrom.String()] {
			return Book{}, errors.New("书源目录分页循环")
		}
		visited[tocFrom.String()] = true
		for _, item := range jsonSlice(tocRoot, s.rule.Entries) {
			title := jsonLabel(item, titleField, 512)
			locked := s.rule.Locked != "" && jsonBool(item, s.rule.Locked)
			if title == "" {
				continue
			}
			access := extractor.ChapterAccessAvailable
			if locked {
				access = extractor.ChapterAccessLocked
			}
			ch := Chapter{
				Title:        title,
				Volume:       jsonLabel(item, s.rule.Volume, 512),
				Order:        len(b.Chapters) + 1,
				Locked:       locked,
				AccessStatus: access,
			}
			var rawURL string
			if s.rule.ChapterAPI != "" {
				chVars := map[string]string{}
				for k, v := range vars {
					chVars[k] = v
				}
				cid := jsonString(item, s.rule.ChapterID, 128)
				if cid != "" {
					chVars["chapterId"] = cid
					chVars["id"] = cid
				}
				if rendered, rerr := renderTemplate(s.rule.ChapterAPI, chVars, ""); rerr == nil {
					rawURL = rendered
				}
			} else if s.rule.ChapterLink != "" {
				rawURL = jsonString(item, s.rule.ChapterLink, 2048)
			}
			if rawURL != "" {
				if s.chapterPath != nil {
					ref, perr := url.Parse(strings.TrimSpace(rawURL))
					if perr != nil || !s.chapterPath.MatchString(tocFrom.ResolveReference(ref).Path) {
						continue
					}
				}
				href, rerr := s.resolve(tocFrom, rawURL)
				if rerr != nil {
					return Book{}, rerr
				}
				ch.URL = href.String()
				ch.ID = digest(ch.URL)
				if seenChapters[ch.ID] {
					continue
				}
				seenChapters[ch.ID] = true
			} else if !locked {
				continue
			}
			b.Chapters = append(b.Chapters, ch)
			if len(b.Chapters) > maxChapters {
				return Book{}, errors.New("书源目录超过章节上限")
			}
		}
		if s.rule.TOCNext == "" {
			break
		}
		nextRaw := jsonString(tocRoot, s.rule.TOCNext, 2048)
		if nextRaw == "" {
			break
		}
		nextURL, rerr := s.resolve(tocFrom, nextRaw)
		if rerr != nil {
			return Book{}, rerr
		}
		if visited[nextURL.String()] {
			return Book{}, errors.New("书源目录分页循环")
		}
		tocRoot, tocFrom, err = s.jsonPage(ctx, nextURL)
		if err != nil {
			return Book{}, err
		}
		if page == maxPages-1 {
			return Book{}, errors.New("书源目录超过分页上限")
		}
	}
	if len(b.Chapters) == 0 {
		return Book{}, errors.New("书源未返回章节目录")
	}
	b.ChapterCount = len(b.Chapters)
	b.Origin = &extractor.BookWorkOrigin{
		SiteID: "booksource", WorkID: b.ID, Title: b.Title, Author: b.Author,
		SourceURL: b.SourceURL, SourceName: b.SourceName, ChapterCount: b.ChapterCount,
	}
	return b, nil
}

func (s *Source) bodyStructured(ctx context.Context, chapter Chapter, catalog map[string]bool) (*html.Node, error) {
	target, err := s.resolve(s.base, chapter.URL)
	if err != nil || chapter.ID != digest(target.String()) {
		return nil, errors.New("章节身份无效")
	}
	root := &html.Node{Type: html.DocumentNode}
	seen := map[string]bool{}
	size := 0
	belongsToAnotherChapter := func(u *url.URL) bool { return u.String() != chapter.URL && catalog[u.String()] }
	for page := 0; page < maxPages; page++ {
		if belongsToAnotherChapter(target) {
			return nil, errors.New("正文分页指向另一章节")
		}
		if seen[target.String()] {
			return nil, errors.New("书源正文分页循环")
		}
		var (
			payload any
			from    *url.URL
		)
		if s.rule.ChapterAPI == "" && (s.rule.EmbedScript != "" || s.rule.EmbedVar != "") {
			payload, from, err = s.embeddedJSONPage(ctx, target)
		} else {
			payload, from, err = s.jsonPage(ctx, target)
		}
		if err != nil {
			return nil, err
		}
		if belongsToAnotherChapter(from) {
			return nil, errors.New("正文分页重定向到另一章节")
		}
		if seen[from.String()] {
			return nil, errors.New("书源正文分页循环")
		}
		seen[target.String()], seen[from.String()] = true, true

		before := size
		if paras, ok := jsonStringSlice(payload, s.rule.Body); ok {
			for _, line := range paras {
				text := strings.TrimSpace(line)
				if text == "" {
					continue
				}
				p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
				p.AppendChild(&html.Node{Type: html.TextNode, Data: text})
				root.AppendChild(p)
				size += len(text)
			}
		} else if rawBody := jsonString(payload, s.rule.Body, maxPage); rawBody != "" {
			if strings.Contains(rawBody, "<p") || strings.Contains(rawBody, "<br") || strings.Contains(rawBody, "<div") {
				frag, perr := html.Parse(strings.NewReader("<html><body>" + rawBody + "</body></html>"))
				if perr != nil {
					return nil, errors.New("书源正文 HTML 片段解析失败")
				}
				bodyNode := first(frag, "body")
				if bodyNode != nil {
					for child := bodyNode.FirstChild; child != nil; child = child.NextSibling {
						size += copyText(root, child, 0, s.rule.Exclude)
					}
				}
			} else {
				for _, line := range strings.Split(strings.ReplaceAll(rawBody, "\r\n", "\n"), "\n") {
					text := strings.TrimSpace(line)
					if text == "" {
						continue
					}
					p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
					p.AppendChild(&html.Node{Type: html.TextNode, Data: text})
					root.AppendChild(p)
					size += len(text)
				}
			}
		}
		if size == before || size > maxPage {
			return nil, errors.New("书源正文为空或超过大小限制")
		}
		if s.rule.ChapterNext == "" {
			return root, nil
		}
		nextRaw := jsonString(payload, s.rule.ChapterNext, 2048)
		if nextRaw == "" {
			return root, nil
		}
		target, err = s.resolve(from, nextRaw)
		if err != nil {
			return nil, err
		}
	}
	return nil, errors.New("书源正文超过分页上限")
}

// Search 按书源声明的有限搜索规则查询候选作品，严格校验返回链接与域名边界。
func (s *Source) Search(ctx context.Context, query string) ([]SearchCandidate, error) {
	if s.rule.Search == nil {
		return nil, errors.New("当前书源未配置搜索规则")
	}
	q := strings.TrimSpace(query)
	if r := []rune(q); len(r) == 0 || len(r) > 120 {
		return nil, errors.New("搜索关键词为空或过长")
	}
	sr := s.rule.Search
	rendered, err := renderTemplate(sr.URL, nil, q)
	if err != nil {
		return nil, err
	}
	target, err := s.resolve(s.base, rendered)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []SearchCandidate

	addCandidate := func(title, author, edition, rawLink string) {
		if len(out) >= maxSearchResults || title == "" || rawLink == "" {
			return
		}
		u, rerr := s.resolveWithFragment(target, rawLink)
		if rerr != nil {
			return
		}
		bookURL := u.String()
		if !s.Matches(bookURL) || seen[bookURL] {
			return
		}
		seen[bookURL] = true
		out = append(out, SearchCandidate{
			SourceID:   s.rule.ID,
			SourceName: s.rule.Name,
			Revision:   s.revision,
			Title:      title,
			Author:     author,
			Edition:    firstNonEmptyStr(edition, s.rule.Edition),
			BookURL:    bookURL,
		})
	}

	if strings.EqualFold(sr.Format, "json") {
		root, _, err := s.jsonPage(ctx, target)
		if err != nil {
			return nil, err
		}
		for _, item := range jsonSlice(root, sr.Results) {
			title := jsonLabel(item, sr.Title, 512)
			author := jsonLabel(item, sr.Author, 256)
			edition := jsonLabel(item, sr.Edition, 80)
			rawLink := ""
			if sr.URLTemplate != "" {
				vars := map[string]string{
					"title": title,
					"id":    jsonString(item, sr.ID, 128),
				}
				if rendered, rerr := renderTemplate(sr.URLTemplate, vars, ""); rerr == nil {
					rawLink = rendered
				}
			} else if sr.Link != "" {
				rawLink = jsonString(item, sr.Link, 2048)
			}
			addCandidate(title, author, edition, rawLink)
		}
		return out, nil
	}

	doc, from, err := s.page(ctx, target)
	if err != nil {
		return nil, err
	}
	target = from
	for node := range doc.Descendants() {
		if !matches(node, sr.Results) {
			continue
		}
		title := label(first(node, sr.Title), 512)
		author := label(first(node, sr.Author), 256)
		edition := label(first(node, sr.Edition), 80)
		rawLink := ""
		if sr.Link != "" {
			rawLink = attribute(first(node, sr.Link), "href")
		} else if sr.URLTemplate != "" {
			vars := map[string]string{
				"title": title,
				"id":    label(first(node, sr.ID), 128),
			}
			if rendered, rerr := renderTemplate(sr.URLTemplate, vars, ""); rerr == nil {
				rawLink = rendered
			}
		}
		addCandidate(title, author, edition, rawLink)
		if len(out) >= maxSearchResults {
			break
		}
	}
	return out, nil
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

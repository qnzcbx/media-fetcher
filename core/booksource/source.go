// Package booksource 读取显式选择的匿名文学书源。
package booksource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const maxConfig = 32 << 10
const maxPage = 3 << 20
const maxChapters = 3000
const maxPages = 24

// WorkBinding 显式声明某部原始作品在本书源对应的作品地址与版本说明，不按书名猜测匹配。
type WorkBinding struct {
	OriginSite string `json:"originSite,omitempty"`
	OriginID   string `json:"originId,omitempty"`
	OriginURL  string `json:"originUrl,omitempty"`
	BookURL    string `json:"bookUrl"`
	Edition    string `json:"edition,omitempty"`
}

// Options 控制自定义书源的网络兼容策略。默认严格拒绝 TUN Fake IP。
type Options struct {
	AllowTunFakeIP     bool
	AllowTunFakeIPFunc func() bool
	// Transport 仅供离线可控测试夹具注入，生产路径始终留空以走 httpguard 校验。
	Transport http.RoundTripper
}

type Rule struct {
	ChapterPath  string        `json:"chapterPath"`
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Edition      string        `json:"edition,omitempty"`
	Base         string        `json:"base"`
	BookPath     string        `json:"bookPath"`
	BookFragment string        `json:"bookFragment,omitempty"`
	DataFormat   string        `json:"dataFormat,omitempty"`
	BookAPI      string        `json:"bookApi,omitempty"`
	TOCAPI       string        `json:"tocApi,omitempty"`
	ChapterAPI   string        `json:"chapterApi,omitempty"`
	EmbedScript  string        `json:"embedScript,omitempty"`
	EmbedVar     string        `json:"embedVar,omitempty"`
	Language     string        `json:"language"`
	Encoding     string        `json:"encoding"`
	Title        string        `json:"title"`
	Author       string        `json:"author"`
	Description  string        `json:"description"`
	Status       string        `json:"status,omitempty"`
	Cover        string        `json:"cover"`
	TOC          string        `json:"toc"`
	Entries      string        `json:"entries"`
	ChapterLink  string        `json:"chapterLink"`
	ChapterID    string        `json:"chapterId,omitempty"`
	ChapterTitle string        `json:"chapterTitle,omitempty"`
	Volume       string        `json:"volume"`
	Locked       string        `json:"locked"`
	TOCNext      string        `json:"tocNext"`
	Body         string        `json:"body"`
	Exclude      []string      `json:"exclude,omitempty"`
	ChapterNext  string        `json:"chapterNext"`
	Blocked      string        `json:"blocked"`
	Search       *SearchRule   `json:"search,omitempty"`
	Alternates   []WorkBinding `json:"alternates,omitempty"`
}

type Book = extractor.BookSourceWork
type Chapter = extractor.BookSourceChapter

type Source struct {
	chapterPath     *regexp.Regexp
	fragmentPattern *regexp.Regexp
	rule            Rule
	base            *url.URL
	client          *http.Client
	pattern         *regexp.Regexp
	revision        string
	gate            chan struct{}
	next            time.Time
}

var ruleID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
var language = regexp.MustCompile(`^[a-zA-Z]{2,8}(-[a-zA-Z0-9]{1,8})*$`)

func Load(r io.Reader) (*Source, error) {
	return LoadWithOptions(r, Options{})
}

func LoadWithOptions(r io.Reader, opts Options) (*Source, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxConfig+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxConfig {
		return nil, errors.New("书源配置过大")
	}
	var rule Rule
	decode := json.NewDecoder(bytes.NewReader(data))
	decode.DisallowUnknownFields()
	if err := decode.Decode(&rule); err != nil {
		return nil, fmt.Errorf("书源配置无效: %w", err)
	}
	if decode.Decode(new(any)) != io.EOF {
		return nil, errors.New("书源配置只接受一个 JSON 对象")
	}
	base, err := url.Parse(rule.Base)
	if err != nil || base.Scheme != "https" || base.User != nil || base.Port() != "" || base.Path != "" && base.Path != "/" ||
		base.RawQuery != "" || base.Fragment != "" || base.ForceQuery || !strings.Contains(base.Hostname(), ".") ||
		net.ParseIP(base.Hostname()) != nil || strings.HasSuffix(base.Hostname(), ".") || httpguard.IsLocalHostname(base.Hostname()) {
		return nil, errors.New("书源需要公网 HTTPS 基础地址，且不接受本地地址、IP 或端口")
	}
	if !ruleID.MatchString(rule.ID) || strings.TrimSpace(rule.Name) == "" || len(rule.Name) > 100 || len(rule.Edition) > 80 ||
		len(rule.BookPath) == 0 || len(rule.BookPath) > 256 || rule.Language != "" && !language.MatchString(rule.Language) {
		return nil, errors.New("书源身份、网址规则或语言无效")
	}
	base.Path = ""
	pattern, err := regexp.Compile("^(?:" + rule.BookPath + ")$")
	if err != nil {
		return nil, errors.New("书源作品路径正则无效")
	}
	var chapterPath *regexp.Regexp
	if rule.ChapterPath != "" {
		if len(rule.ChapterPath) > 256 {
			return nil, errors.New("章节路径正则过长")
		}
		chapterPath, err = regexp.Compile("^(?:" + rule.ChapterPath + ")$")
		if err != nil {
			return nil, errors.New("章节路径正则无效")
		}
	}
	var fragmentPattern *regexp.Regexp
	if rule.BookFragment != "" {
		if len(rule.BookFragment) > 256 {
			return nil, errors.New("书源 Fragment 路径正则过长")
		}
		fragmentPattern, err = regexp.Compile("^(?:" + rule.BookFragment + ")$")
		if err != nil {
			return nil, errors.New("书源 Fragment 路径正则无效")
		}
	}
	if rule.DataFormat != "" && !strings.EqualFold(rule.DataFormat, "html") && !strings.EqualFold(rule.DataFormat, "json") {
		return nil, errors.New("书源数据格式仅支持 html 或 json")
	}
	if rule.EmbedScript != "" && !validSelector(rule.EmbedScript) {
		return nil, fmt.Errorf("不支持的内嵌脚本选择器 %q", rule.EmbedScript)
	}
	if rule.EmbedVar != "" && !embedVarRe.MatchString(rule.EmbedVar) {
		return nil, fmt.Errorf("不支持的内嵌变量标识 %q", rule.EmbedVar)
	}
	for _, tpl := range []string{rule.BookAPI, rule.TOCAPI, rule.ChapterAPI} {
		if tpl != "" && !validTemplate(tpl) {
			return nil, errors.New("书源接口模板无效")
		}
	}
	if rule.Encoding != "" {
		switch strings.ToLower(rule.Encoding) {
		case "utf-8", "gbk", "gb18030":
		default:
			return nil, errors.New("书源编码不受支持")
		}
	}
	if len(rule.Exclude) > 16 {
		return nil, errors.New("书源正文排除规则过多")
	}
	for _, q := range rule.Exclude {
		if q != "" && !validSelector(q) {
			return nil, fmt.Errorf("不支持的选择器 %q", q)
		}
	}
	jsonBookMode := strings.EqualFold(rule.DataFormat, "json") || rule.BookAPI != "" || rule.EmbedScript != "" || rule.EmbedVar != ""
	jsonChapterMode := strings.EqualFold(rule.DataFormat, "json") || rule.ChapterAPI != "" || rule.EmbedScript != "" || rule.EmbedVar != ""
	if jsonBookMode {
		for _, p := range []string{rule.Title, rule.Author, rule.Cover, rule.Description, rule.Status, rule.Entries, rule.ChapterLink, rule.ChapterID, rule.ChapterTitle, rule.Volume, rule.Locked, rule.TOCNext} {
			if p != "" && !validJSONPath(p) {
				return nil, fmt.Errorf("不支持的 JSON 字段路径 %q", p)
			}
		}
		if rule.Title == "" || rule.Entries == "" || (rule.ChapterLink == "" && (rule.ChapterAPI == "" || rule.ChapterID == "")) {
			return nil, errors.New("结构化书源缺少标题、目录或章节地址规则")
		}
	} else {
		for _, q := range []string{rule.Title, rule.Author, rule.Cover, rule.Description, rule.Status, rule.TOC, rule.Entries, rule.ChapterLink, rule.Volume, rule.Locked, rule.TOCNext, rule.Blocked} {
			if q != "" && !validSelector(q) {
				return nil, fmt.Errorf("不支持的选择器 %q", q)
			}
		}
		if rule.Title == "" || rule.Entries == "" || rule.ChapterLink == "" {
			return nil, errors.New("书源缺少作品或目录规则")
		}
	}
	if jsonChapterMode {
		for _, p := range []string{rule.Body, rule.ChapterNext} {
			if p != "" && !validJSONPath(p) {
				return nil, fmt.Errorf("不支持的正文 JSON 字段路径 %q", p)
			}
		}
		if rule.Blocked != "" && !validJSONPath(rule.Blocked) && !validSelector(rule.Blocked) {
			return nil, fmt.Errorf("不支持的拦截检测规则 %q", rule.Blocked)
		}
		if rule.Body == "" {
			return nil, errors.New("书源缺少正文规则")
		}
	} else {
		for _, q := range []string{rule.Body, rule.ChapterNext} {
			if q != "" && !validSelector(q) {
				return nil, fmt.Errorf("不支持的选择器 %q", q)
			}
		}
		if rule.Body == "" {
			return nil, errors.New("书源缺少正文规则")
		}
	}
	if rule.Search != nil {
		sr := rule.Search
		if sr.Format != "" && !strings.EqualFold(sr.Format, "html") && !strings.EqualFold(sr.Format, "json") {
			return nil, errors.New("搜索规则格式仅支持 html 或 json")
		}
		if !validTemplate(sr.URL) || !strings.Contains(sr.URL, "{query}") {
			return nil, errors.New("搜索规则缺少包含 {query} 的同域地址模板")
		}
		if sr.URLTemplate != "" && !validTemplate(sr.URLTemplate) {
			return nil, errors.New("搜索结果链接模板无效")
		}
		if sr.Link == "" && sr.URLTemplate == "" {
			return nil, errors.New("搜索规则缺少结果链接或链接模板")
		}
		if strings.EqualFold(sr.Format, "json") {
			for _, p := range []string{sr.Results, sr.Title, sr.Author, sr.Link, sr.ID, sr.Edition} {
				if p != "" && !validJSONPath(p) {
					return nil, fmt.Errorf("不支持的搜索 JSON 字段路径 %q", p)
				}
			}
			if sr.Results == "" || sr.Title == "" {
				return nil, errors.New("JSON 搜索规则缺少结果列表或标题路径")
			}
		} else {
			for _, q := range []string{sr.Results, sr.Title, sr.Author, sr.Link, sr.ID, sr.Edition} {
				if q != "" && !validSelector(q) {
					return nil, fmt.Errorf("不支持的搜索选择器 %q", q)
				}
			}
			if sr.Results == "" || sr.Title == "" {
				return nil, errors.New("HTML 搜索规则缺少结果列表或标题选择器")
			}
		}
	}
	if len(rule.Alternates) > 64 {
		return nil, errors.New("书源备选绑定数量过多")
	}
	canonical, _ := json.Marshal(rule)
	source := &Source{chapterPath: chapterPath, fragmentPattern: fragmentPattern, rule: rule, base: base, pattern: pattern, revision: digest(string(canonical)), gate: make(chan struct{}, 1)}
	for i := range source.rule.Alternates {
		b := &source.rule.Alternates[i]
		b.OriginSite = strings.TrimSpace(strings.ToLower(b.OriginSite))
		b.OriginID = strings.TrimSpace(b.OriginID)
		b.OriginURL = strings.TrimSpace(b.OriginURL)
		b.BookURL = strings.TrimSpace(b.BookURL)
		b.Edition = strings.TrimSpace(b.Edition)
		if (b.OriginURL == "" && (b.OriginSite == "" || b.OriginID == "")) || len(b.Edition) > 80 {
			return nil, errors.New("书源备选作品绑定缺少原始作品标识")
		}
		target, err := source.resolveWithFragment(source.base, b.BookURL)
		if err != nil || !source.Matches(target.String()) {
			return nil, errors.New("书源备选绑定中的目标作品链接无效")
		}
		b.BookURL = target.String()
	}
	allowFakeIP := func(host string) bool {
		enabled := opts.AllowTunFakeIP
		if opts.AllowTunFakeIPFunc != nil {
			enabled = opts.AllowTunFakeIPFunc()
		}
		return enabled && !httpguard.IsLocalHostname(host) && strings.EqualFold(host, base.Hostname())
	}
	transport := opts.Transport
	if transport == nil {
		direct := httpguard.NewTransport(allowFakeIP)
		proxyBase := httpguard.NewProxyBaseTransport()
		transport = httpguard.WithProxy(direct, proxyBase)
	}
	source.client = &http.Client{Transport: transport, Timeout: 22 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 || !source.allowed(req.URL) {
				return errors.New("书源重定向超出站点范围")
			}
			return nil
		}}
	return source, nil
}

func (s *Source) Revision() string { return s.revision }

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (s *Source) allowed(u *url.URL) bool {
	return u.Scheme == "https" && u.Opaque == "" && u.User == nil && u.Port() == "" && strings.EqualFold(u.Host, s.base.Host) &&
		!strings.ContainsAny(u.Path, "\\\x00\r\n") && len(u.String()) <= 2048
}

func (s *Source) resolve(from *url.URL, raw string) (*url.URL, error) {
	ref, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil, errors.New("无效的书源链接")
	}
	if ref.Scheme == "http" && ref.User == nil && strings.EqualFold(ref.Host, s.base.Host) {
		ref.Scheme = "https"
	}
	u := from.ResolveReference(ref)
	u.Fragment, u.RawFragment = "", ""
	if !s.allowed(u) {
		return nil, errors.New("书源链接超出站点范围")
	}
	return u, nil
}

func (s *Source) get(ctx context.Context, target *url.URL, accept string, limit int64) ([]byte, string, *url.URL, error) {
	if !s.allowed(target) {
		return nil, "", nil, extractor.ErrAPIDenied
	}
	if err := ctx.Err(); err != nil {
		return nil, "", nil, err
	}
	select {
	case s.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, "", nil, ctx.Err()
	}
	defer func() { <-s.gate }()
	if err := ctx.Err(); err != nil {
		return nil, "", nil, err
	}
	if delay := time.Until(s.next); delay > 0 {
		// 短暂退避（<=10s）在上下文内可取消等待；更长退避交回调用方保留检查点暂停。
		if delay > 10*time.Second {
			return nil, "", nil, fmt.Errorf("%w: 书源要求稍后重试", extractor.ErrNetworkFailed)
		}
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, "", nil, ctx.Err()
		}
	}
	defer func() {
		if time.Until(s.next) < 250*time.Millisecond {
			s.next = time.Now().Add(250 * time.Millisecond)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, "", nil, err
	}
	req.Header.Set("User-Agent", "MediaFetcher/1.0 (+https://github.com/qnzcbx/media-fetcher)")
	req.Header.Set("Accept", accept)
	res, err := downloader.Do(s.client, req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", nil, ctx.Err()
		}
		if errors.Is(err, httpguard.ErrTunFakeIP) {
			return nil, "", nil, fmt.Errorf("%w: 书源主机解析到 TUN Fake IP（198.18.0.0/15），请在设置或命令行显式启用书源 TUN 兼容，或配置代理", extractor.ErrNetworkFailed)
		}
		if errors.Is(err, httpguard.ErrNonPublicHost) {
			return nil, "", nil, fmt.Errorf("%w: 书源主机未解析到可用公网地址", extractor.ErrNetworkFailed)
		}
		return nil, "", nil, fmt.Errorf("%w: 无法读取书源页面", extractor.ErrNetworkFailed)
	}
	defer res.Body.Close()
	if res.StatusCode == 429 || res.StatusCode == 503 {
		s.next = time.Now().Add(30 * time.Second)
		if at, err := http.ParseTime(res.Header.Get("Retry-After")); err == nil && at.After(s.next) {
			s.next = at
		}
		// 秒数上限由 duration 的有效表示范围决定。
		if sec, err := time.ParseDuration(res.Header.Get("Retry-After") + "s"); err == nil && sec > 30*time.Second {
			s.next = time.Now().Add(sec)
		}
		return nil, "", nil, fmt.Errorf("%w: 书源暂缓响应（HTTP %d）", extractor.ErrNetworkFailed, res.StatusCode)
	}
	if res.StatusCode >= 500 {
		return nil, "", nil, fmt.Errorf("%w: HTTP %d", extractor.ErrNetworkFailed, res.StatusCode)
	}
	if res.StatusCode != 200 {
		return nil, "", nil, fmt.Errorf("%w: 书源拒绝访问（HTTP %d）", extractor.ErrAPIDenied, res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, "", nil, fmt.Errorf("%w: 读取书源响应失败", extractor.ErrNetworkFailed)
	}
	if int64(len(raw)) > limit {
		return nil, "", nil, errors.New("书源响应超过大小限制")
	}
	return raw, res.Header.Get("Content-Type"), res.Request.URL, nil
}

func (s *Source) page(ctx context.Context, target *url.URL) (*html.Node, *url.URL, error) {
	doc, _, final, err := s.pageWithRaw(ctx, target)
	return doc, final, err
}

func (s *Source) pageWithRaw(ctx context.Context, target *url.URL) (*html.Node, []byte, *url.URL, error) {
	data, contentType, final, err := s.get(ctx, target, "text/html,application/xhtml+xml", maxPage)
	if err != nil {
		return nil, nil, nil, err
	}
	format, _, err := mime.ParseMediaType(contentType)
	if err != nil || format != "text/html" && format != "application/xhtml+xml" {
		return nil, nil, nil, errors.New("书源响应不是 HTML")
	}

	var input io.Reader = bytes.NewReader(data)
	enc, _, explicit := charset.DetermineEncoding(data, contentType)
	if s.rule.Encoding != "" {
		enc, _ = charset.Lookup(s.rule.Encoding)
		explicit = true
	}
	if explicit || !utf8.Valid(data) {
		input = enc.NewDecoder().Reader(input)
	}
	decoded, err := io.ReadAll(io.LimitReader(input, maxPage+1))
	if err != nil || len(decoded) > maxPage || !utf8.Valid(decoded) {
		return nil, nil, nil, errors.New("书源字符编码无效")
	}
	tok := html.NewTokenizer(bytes.NewReader(decoded))
	for i := 0; ; i++ {
		if i == 50000 {
			return nil, nil, nil, errors.New("书源页面节点过多")
		}
		if tok.Next() == html.ErrorToken {
			if tok.Err() != io.EOF {
				return nil, nil, nil, tok.Err()
			}
			break
		}
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return nil, nil, nil, err
	}
	if s.rule.Blocked != "" && validSelector(s.rule.Blocked) && first(doc, s.rule.Blocked) != nil {
		return nil, nil, nil, extractor.ErrAPIDenied
	}
	return doc, decoded, final, nil
}

func (s *Source) Inspect(ctx context.Context, raw string) (Book, error) {
	target, err := s.resolveWithFragment(s.base, raw)
	if err != nil || !s.Matches(target.String()) {
		return Book{}, errors.New("作品链接不匹配所选书源")
	}
	if s.usesJSONBook() {
		return s.inspectStructured(ctx, target)
	}
	doc, from, err := s.page(ctx, target)
	if err != nil {
		return Book{}, err
	}
	if from.RawQuery != "" || from.ForceQuery || !s.pattern.MatchString(from.Path) {
		return Book{}, errors.New("重定向后不是作品页面")
	}
	b := Book{
		ID: digest(s.rule.ID + "\x00" + from.String()), Title: label(first(doc, s.rule.Title), 512), Author: label(first(doc, s.rule.Author), 512),
		Description: label(first(doc, s.rule.Description), 8192), Status: label(first(doc, s.rule.Status), 64),
		Language: s.rule.Language, Edition: s.rule.Edition,
		SourceID: s.rule.ID, SourceName: s.rule.Name, SourceURL: from.String(), Revision: s.revision, ActiveSourceKind: "original",
	}
	if b.Title == "" {
		return Book{}, errors.New("书源未返回作品标题")
	}
	if raw := attribute(first(doc, s.rule.Cover), "src"); raw != "" {
		if image, err := s.resolve(from, raw); err == nil {
			b.Cover = image.String()
		}
	}
	if toc := attribute(first(doc, s.rule.TOC), "href"); toc != "" {
		target, err = s.resolve(from, toc)
		if err != nil {
			return Book{}, err
		}
		doc, from, err = s.page(ctx, target)
		if err != nil {
			return Book{}, err
		}
	}
	visited, chapters := map[string]bool{}, map[string]bool{}
	for page := 0; page < maxPages; page++ {
		if visited[from.String()] {
			return Book{}, errors.New("书源目录分页循环")
		}
		visited[from.String()] = true
		for node := range doc.Descendants() {
			if !matches(node, s.rule.Entries) {
				continue
			}
			link := first(node, s.rule.ChapterLink)
			locked := first(node, s.rule.Locked) != nil
			title := label(link, 512)
			if title == "" && locked {
				title = label(node, 512)
			}
			if title == "" {
				continue
			}
			raw := attribute(link, "href")
			access := extractor.ChapterAccessAvailable
			if locked {
				access = extractor.ChapterAccessLocked
			}
			chapter := Chapter{Title: title, Volume: label(first(node, s.rule.Volume), 512), Order: len(b.Chapters) + 1, Locked: locked, AccessStatus: access}
			if raw != "" {
				if s.chapterPath != nil {
					ref, err := url.Parse(strings.TrimSpace(raw))
					if err != nil || !s.chapterPath.MatchString(from.ResolveReference(ref).Path) {
						continue
					}
				}
				href, err := s.resolve(from, raw)
				if err != nil {
					return Book{}, err
				}
				chapter.URL = href.String()
				chapter.ID = digest(chapter.URL)
				if chapters[chapter.ID] {
					continue
				}
				chapters[chapter.ID] = true
			} else if !locked {
				continue
			}
			b.Chapters = append(b.Chapters, chapter)
			if len(b.Chapters) > maxChapters {
				return Book{}, errors.New("书源目录超过章节上限")
			}
		}
		next := attribute(first(doc, s.rule.TOCNext), "href")
		if next == "" {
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
		target, err = s.resolve(from, next)
		if err != nil {
			return Book{}, err
		}
		if visited[target.String()] {
			return Book{}, errors.New("书源目录分页循环")
		}
		doc, from, err = s.page(ctx, target)
		if err != nil {
			return Book{}, err
		}
	}
	return Book{}, errors.New("书源目录超过分页上限")
}

func (s *Source) Body(ctx context.Context, chapter Chapter, catalog map[string]bool) (*html.Node, error) {
	if chapter.Locked {
		return nil, extractor.ErrAPIDenied
	}
	if s.usesJSONChapter() {
		return s.bodyStructured(ctx, chapter, catalog)
	}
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
		doc, from, err := s.page(ctx, target)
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
		body := first(doc, s.rule.Body)
		if body == nil {
			return nil, errors.New("书源未返回章节正文")
		}
		before := size
		for child := body.FirstChild; child != nil; child = child.NextSibling {
			size += copyText(root, child, 0, s.rule.Exclude)
		}
		if size == before || size > maxPage {
			return nil, errors.New("书源正文为空或超过大小限制")
		}
		next := attribute(first(doc, s.rule.ChapterNext), "href")
		if next == "" {
			return root, nil
		}
		target, err = s.resolve(from, next)
		if err != nil {
			return nil, err
		}
	}
	return nil, errors.New("书源正文超过分页上限")
}

func (s *Source) ID() string      { return s.rule.ID }
func (s *Source) Name() string    { return s.rule.Name }
func (s *Source) Edition() string { return s.rule.Edition }
func (s *Source) BaseURL() string { return s.base.String() }

// FindAlternate 查找是否显式声明了指定原始作品在本书源对应的备选地址。
func (s *Source) FindAlternate(originSite, originID, originURL string) (WorkBinding, bool) {
	site := strings.ToLower(strings.TrimSpace(originSite))
	id := strings.TrimSpace(originID)
	rawURL := strings.TrimRight(strings.TrimSpace(originURL), "/")
	for _, b := range s.rule.Alternates {
		if b.OriginURL != "" && strings.TrimRight(b.OriginURL, "/") == rawURL {
			return b, true
		}
		if b.OriginSite != "" && b.OriginID != "" && b.OriginSite == site && b.OriginID == id {
			return b, true
		}
	}
	return WorkBinding{}, false
}

func (s *Source) Matches(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !u.IsAbs() || u.RawQuery != "" || u.ForceQuery || !s.allowed(u) || !s.pattern.MatchString(u.Path) {
		return false
	}
	if s.fragmentPattern != nil {
		return s.fragmentPattern.MatchString(u.Fragment)
	}
	return u.Fragment == ""
}

func (s *Source) Cover(ctx context.Context, raw string) ([]byte, string, error) {
	if raw == "" {
		return nil, "", nil
	}
	target, err := s.resolve(s.base, raw)
	if err != nil {
		return nil, "", err
	}
	data, _, _, err := s.get(ctx, target, "image/png,image/jpeg", 2<<20)
	if err != nil {
		return nil, "", err
	}
	dimensions, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || kind != "jpeg" && kind != "png" || dimensions.Width < 1 || dimensions.Height < 1 ||
		dimensions.Width > 4096 || dimensions.Height > 4096 || dimensions.Height > (8<<20)/dimensions.Width {
		return nil, "", errors.New("书源封面图片格式或尺寸不受支持")
	}
	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		return nil, "", err
	}
	return data, "image/" + kind, nil
}

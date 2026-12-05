package media

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"media-fetcher/core/booksource"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const (
	builtinMaxPageBytes  = 3 << 20
	builtinMaxCoverBytes = 2 << 20
	builtinMaxHTMLNodes  = 120000
	builtinMaxTOCPages   = 120
	builtinMaxSubPages   = 16
	builtinMaxSearchHits = 15
	builtinMaxChapters   = 5000
	builtinMaxWaitDelay  = 15 * time.Second
	builtinBrowserUA     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"
)

// RateLimitError 携带上游 429/503 与合法 Retry-After 信息，供章节调度器区分限频与普通断连。
type RateLimitError struct {
	StatusCode int
	RetryAfter time.Duration
	Message    string
}

func (e *RateLimitError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("来源暂缓响应（HTTP %d）", e.StatusCode)
}

func (e *RateLimitError) Unwrap() error { return extractor.ErrNetworkFailed }

// BuiltinBookProviders 返回随程序开箱即用的内置文学搜索渠道（不抢占首页直链入口，仅作为可停用的备选发现与正文来源）。
func BuiltinBookProviders(opts booksource.Options) []BookProvider {
	return []BookProvider{
		newBiqugePagedProvider("biquge5", "笔趣阁 (biquge5)", "https://www.biquge5.com", "", opts),
		newBiqugePagedProvider("fsshu", "笔趣阁 (fsshu)", "https://www.fsshu.com", "biquge", opts),
		newBiquge345Provider(opts),
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

type builtinHTTP struct {
	base          *url.URL
	client        *http.Client
	gate          chan struct{}
	mu            sync.Mutex
	cooldownUntil time.Time
	lastStart     time.Time
	baseSpacing   time.Duration
	minSpacing    time.Duration
	consecutiveOK int
}

func newBuiltinHTTP(rawBase string, opts booksource.Options, useCookieJar bool, maxInFlight int) *builtinHTTP {
	base, err := url.Parse(rawBase)
	if err != nil {
		panic(fmt.Sprintf("invalid builtin base url %q: %v", rawBase, err))
	}
	if maxInFlight < 1 {
		maxInFlight = 1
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
	baseSpacing := 35 * time.Millisecond
	if opts.Transport != nil {
		// 离线可控测试夹具注入自定义 Transport 时无需人为等待节流间隔。
		baseSpacing = 0
	}
	h := &builtinHTTP{
		base:        base,
		gate:        make(chan struct{}, maxInFlight),
		baseSpacing: baseSpacing,
		minSpacing:  baseSpacing,
	}
	var jar http.CookieJar
	if useCookieJar {
		// 仅限当前匿名内存会话，绝不读写任何用户凭证库。
		jar, _ = cookiejar.New(nil)
	}
	h.client = &http.Client{
		Transport: transport,
		Timeout:   22 * time.Second,
		Jar:       jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 || !h.allowed(req.URL) {
				return errors.New("内置书源重定向超出站点范围")
			}
			return nil
		},
	}
	return h
}

func (h *builtinHTTP) allowed(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && u.Opaque == "" && u.User == nil && u.Port() == "" &&
		strings.EqualFold(u.Host, h.base.Host) &&
		!strings.ContainsAny(u.Path, "\\\x00\r\n") && len(u.String()) <= 2048
}

func (h *builtinHTTP) resolve(from *url.URL, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") {
		return nil, errors.New("空链接")
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	target := from.ResolveReference(ref)
	target.Fragment = ""
	if !h.allowed(target) {
		return nil, errors.New("内置书源链接超出同域 HTTPS 范围")
	}
	return target, nil
}

func parseRetryAfterHeader(raw string, fallback time.Duration) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	if sec, err := strconv.Atoi(raw); err == nil && sec >= 0 {
		return time.Duration(sec) * time.Second
	}
	if at, err := http.ParseTime(raw); err == nil {
		if d := time.Until(at); d > 0 {
			return d
		}
		return 0
	}
	return fallback
}

// acquireSlot 先在门控外等待限频冷却，进入门控后复核冷却期与起跑间隔，避免并发请求穿透 Retry-After。
func (h *builtinHTTP) acquireSlot(ctx context.Context) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := h.waitCooldown(ctx); err != nil {
			return nil, err
		}
		select {
		case h.gate <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			<-h.gate
			return nil, err
		}

		now := time.Now()
		h.mu.Lock()
		if h.cooldownUntil.After(now) {
			// 等待门控期间其他请求触发了限频冷却，立即让出门控重新等待冷却。
			h.mu.Unlock()
			<-h.gate
			continue
		}
		wait := time.Duration(0)
		if h.minSpacing > 0 {
			nextAllowed := h.lastStart.Add(h.minSpacing)
			if nextAllowed.After(now) {
				wait = nextAllowed.Sub(now)
				h.lastStart = nextAllowed
			} else {
				h.lastStart = now
			}
		} else {
			h.lastStart = now
		}
		h.mu.Unlock()

		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				<-h.gate
				return nil, ctx.Err()
			}
			// 间隔等待后再核对一次是否进入冷却期。
			h.mu.Lock()
			inCooldown := h.cooldownUntil.After(time.Now())
			h.mu.Unlock()
			if inCooldown {
				<-h.gate
				continue
			}
		}
		return func() { <-h.gate }, nil
	}
}

func (h *builtinHTTP) waitCooldown(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h.mu.Lock()
		wait := time.Until(h.cooldownUntil)
		h.mu.Unlock()
		if wait <= 0 {
			return nil
		}
		if wait > builtinMaxWaitDelay {
			return &RateLimitError{
				StatusCode: http.StatusTooManyRequests,
				RetryAfter: wait,
				Message:    fmt.Sprintf("来源限频冷却中（需等待约 %d 秒）", int(wait.Seconds())+1),
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

func (h *builtinHTTP) recordCooldown(d time.Duration) {
	if d <= 0 {
		return
	}
	until := time.Now().Add(d)
	h.mu.Lock()
	if until.After(h.cooldownUntil) {
		h.cooldownUntil = until
	}
	h.consecutiveOK = 0
	if h.baseSpacing > 0 {
		next := max(h.minSpacing*2, 150*time.Millisecond)
		if next > 600*time.Millisecond {
			next = 600 * time.Millisecond
		}
		h.minSpacing = next
	}
	h.mu.Unlock()
}

func (h *builtinHTTP) recordSuccess() {
	h.mu.Lock()
	if h.baseSpacing > 0 && h.minSpacing > h.baseSpacing {
		h.consecutiveOK++
		if h.consecutiveOK >= 12 {
			h.consecutiveOK = 0
			h.minSpacing = max(h.baseSpacing, h.minSpacing/2)
		}
	}
	h.mu.Unlock()
}

func (h *builtinHTTP) do(ctx context.Context, method string, target *url.URL, body io.Reader, contentType, referer, accept string, limit int64) ([]byte, string, *url.URL, error) {
	if !h.allowed(target) {
		return nil, "", nil, extractor.ErrAPIDenied
	}
	release, err := h.acquireSlot(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	defer release()

	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, "", nil, err
	}
	req.Header.Set("User-Agent", builtinBrowserUA)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	if strings.Contains(accept, "text/html") {
		req.Header.Set("Accept-Encoding", "gzip")
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := downloader.Do(h.client, req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", nil, ctx.Err()
		}
		if errors.Is(err, httpguard.ErrTunFakeIP) {
			return nil, "", nil, fmt.Errorf("%w: 书源主机解析到 TUN Fake IP（198.18.0.0/15），请在设置中启用本地书源 TUN 兼容或配置代理", extractor.ErrNetworkFailed)
		}
		if errors.Is(err, httpguard.ErrNonPublicHost) {
			return nil, "", nil, fmt.Errorf("%w: 书源主机未解析到可用公网地址", extractor.ErrNetworkFailed)
		}
		return nil, "", nil, fmt.Errorf("%w: 连接 %s 失败（%v）", extractor.ErrNetworkFailed, h.base.Host, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable {
		retryAfter := parseRetryAfterHeader(res.Header.Get("Retry-After"), 3*time.Second)
		if retryAfter > 60*time.Second {
			retryAfter = 60 * time.Second
		}
		h.recordCooldown(retryAfter)
		return nil, "", nil, &RateLimitError{
			StatusCode: res.StatusCode,
			RetryAfter: retryAfter,
			Message:    fmt.Sprintf("内置书源暂缓响应（HTTP %d）", res.StatusCode),
		}
	}
	if res.StatusCode >= 500 {
		return nil, "", nil, fmt.Errorf("%w: HTTP %d", extractor.ErrNetworkFailed, res.StatusCode)
	}
	if res.StatusCode != http.StatusOK {
		return nil, "", nil, fmt.Errorf("%w: 内置书源拒绝访问（HTTP %d）", extractor.ErrAPIDenied, res.StatusCode)
	}
	raw, err := readBoundedBody(res.Body, res.Header.Get("Content-Encoding"), limit)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", nil, ctx.Err()
		}
		if errors.Is(err, errBodyTooLarge) {
			return nil, "", nil, errors.New("内置书源响应超过大小上限")
		}
		return nil, "", nil, fmt.Errorf("%w: 读取内置书源响应失败（%v）", extractor.ErrNetworkFailed, err)
	}
	h.recordSuccess()
	return raw, res.Header.Get("Content-Type"), res.Request.URL, nil
}

var errBodyTooLarge = errors.New("response body exceeds limit")

func readBoundedBody(r io.Reader, contentEncoding string, limit int64) ([]byte, error) {
	wire, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(wire)) > limit {
		return nil, errBodyTooLarge
	}
	isGzip := strings.Contains(strings.ToLower(contentEncoding), "gzip") || (len(wire) >= 2 && wire[0] == 0x1f && wire[1] == 0x8b)
	if !isGzip {
		return wire, nil
	}
	gr, err := gzip.NewReader(bytes.NewReader(wire))
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	decoded, err := io.ReadAll(io.LimitReader(gr, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(decoded)) > limit {
		return nil, errBodyTooLarge
	}
	return decoded, nil
}

func (h *builtinHTTP) fetchHTML(ctx context.Context, target *url.URL, referer string) (*html.Node, []byte, *url.URL, error) {
	raw, ct, final, err := h.do(ctx, http.MethodGet, target, nil, "", referer, "text/html,application/xhtml+xml,*/*;q=0.8", builtinMaxPageBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	return parseBoundedHTML(raw, ct, final)
}

func (h *builtinHTTP) postFormHTML(ctx context.Context, target *url.URL, form url.Values, referer string) (*html.Node, []byte, *url.URL, error) {
	encoded := form.Encode()
	raw, ct, final, err := h.do(ctx, http.MethodPost, target, strings.NewReader(encoded), "application/x-www-form-urlencoded", referer, "text/html,application/xhtml+xml,*/*;q=0.8", builtinMaxPageBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	return parseBoundedHTML(raw, ct, final)
}

func (h *builtinHTTP) fetchCover(ctx context.Context, raw string) ([]byte, string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, "", nil
	}
	target, err := h.resolve(h.base, raw)
	if err != nil {
		return nil, "", err
	}
	data, ct, _, err := h.do(ctx, http.MethodGet, target, nil, "", h.base.String()+"/", "image/jpeg,image/png,image/webp,*/*;q=0.5", builtinMaxCoverBytes)
	if err != nil {
		return nil, "", err
	}
	mediaType, _, _ := mime.ParseMediaType(ct)
	if mediaType == "" || mediaType == "application/octet-stream" {
		mediaType = http.DetectContentType(data)
	}
	switch mediaType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return data, mediaType, nil
	default:
		return nil, "", errors.New("封面图片格式不受支持")
	}
}

func parseBoundedHTML(raw []byte, contentType string, final *url.URL) (*html.Node, []byte, *url.URL, error) {
	if mediaType, _, err := mime.ParseMediaType(contentType); err == nil && mediaType != "" &&
		mediaType != "text/html" && mediaType != "application/xhtml+xml" {
		return nil, nil, nil, errors.New("书源响应不是 HTML")
	}
	var reader io.Reader = bytes.NewReader(raw)
	enc, _, explicit := charset.DetermineEncoding(raw, contentType)
	if explicit || !utf8.Valid(raw) {
		reader = enc.NewDecoder().Reader(reader)
	}
	decoded, err := io.ReadAll(io.LimitReader(reader, builtinMaxPageBytes+1))
	if err != nil || len(decoded) > builtinMaxPageBytes {
		return nil, nil, nil, errors.New("书源页面编码解析失败")
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return nil, nil, nil, err
	}
	nodes := 0
	for range doc.Descendants() {
		nodes++
		if nodes > builtinMaxHTMLNodes {
			return nil, nil, nil, errors.New("书源页面节点数量超过上限")
		}
	}
	return doc, decoded, final, nil
}

// -----------------------------------------------------------------------------
// 通用 DOM 辅助函数（独立实现，专注中文网文页面解析与正文净化）
// -----------------------------------------------------------------------------

var (
	reCategoryPrefix = regexp.MustCompile(`^\s*[\[【(（][^\]】)）]{1,12}[\]】)）]\s*`)
	reWhitespace     = regexp.MustCompile(`\s+`)
	rePageMark       = regexp.MustCompile(`[（(]\s*第\s*\d+\s*/\s*\d+\s*页\s*[)）]|第\s*[（(]\s*\d+\s*/\s*\d+\s*[)）]\s*页`)
)

func domAttr(n *html.Node, key string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func domHasClass(n *html.Node, cls string) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	for _, part := range strings.Fields(domAttr(n, "class")) {
		if part == cls {
			return true
		}
	}
	return false
}

func domHasAncestor(n *html.Node, match func(*html.Node) bool) bool {
	for cur := n.Parent; cur != nil; cur = cur.Parent {
		if match(cur) {
			return true
		}
	}
	return false
}

func domText(n *html.Node) string {
	if n == nil {
		return ""
	}
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.ElementNode && (cur.Data == "script" || cur.Data == "style" || cur.Data == "noscript") {
			return
		}
		if cur.Type == html.TextNode {
			sb.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.TrimSpace(reWhitespace.ReplaceAllString(sb.String(), " "))
}

func domMetaProperty(doc *html.Node, prop string) string {
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && n.Data == "meta" && strings.EqualFold(domAttr(n, "property"), prop) {
			return strings.TrimSpace(domAttr(n, "content"))
		}
	}
	return ""
}

func domLines(n *html.Node) []string {
	if n == nil {
		return nil
	}
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.ElementNode {
			switch cur.Data {
			case "script", "style", "noscript", "iframe", "nav", "header", "footer", "form":
				return
			case "br":
				sb.WriteByte('\n')
				return
			case "p", "div", "li", "h1", "h2", "h3", "h4":
				sb.WriteByte('\n')
			}
		} else if cur.Type == html.TextNode {
			sb.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if cur.Type == html.ElementNode {
			switch cur.Data {
			case "p", "div", "li", "h1", "h2", "h3", "h4":
				sb.WriteByte('\n')
			}
		}
	}
	walk(n)
	rawLines := strings.Split(strings.ReplaceAll(sb.String(), "\r\n", "\n"), "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		cleaned := strings.TrimSpace(strings.ReplaceAll(line, "\u00a0", " "))
		if cleaned != "" {
			out = append(out, cleaned)
		}
	}
	return out
}

func buildParagraphDoc(lines []string) *html.Node {
	doc := &html.Node{Type: html.DocumentNode}
	for _, line := range lines {
		p := &html.Node{Type: html.ElementNode, Data: "p"}
		p.AppendChild(&html.Node{Type: html.TextNode, Data: line})
		doc.AppendChild(p)
	}
	return doc
}

func stripCategoryTag(title string) string {
	return strings.TrimSpace(reCategoryPrefix.ReplaceAllString(strings.TrimSpace(title), ""))
}

// -----------------------------------------------------------------------------
// 内置渠道 A：分页目录/分页正文模板（biquge5 与 fsshu 共享实现）
// -----------------------------------------------------------------------------

var (
	rePagedIndexHref   = regexp.MustCompile(`index_(\d+)\.html$`)
	rePagedBookPath    = regexp.MustCompile(`^/([0-9]+_[0-9]+)/?$`)
	rePagedChapterPath = regexp.MustCompile(`^/([0-9]+_[0-9]+)/([A-Za-z]?[0-9]+)(?:_([0-9]+))?\.html$`)
)

type biqugePagedProvider struct {
	id       string
	name     string
	baseURL  string
	prefix   string // "" (biquge5) 或 "biquge" (fsshu)
	revision string
	http     *builtinHTTP
}

func newBiqugePagedProvider(id, name, baseURL, prefix string, opts booksource.Options) *biqugePagedProvider {
	cleanPrefix := strings.Trim(prefix, "/")
	return &biqugePagedProvider{
		id:      id,
		name:    name,
		baseURL: strings.TrimRight(baseURL, "/"),
		prefix:  cleanPrefix,
		// v2 隔离旧版本可能残留的不完整分页章节缓存。
		revision: sha256Hex("builtin-biquge-paged:v2:" + id + ":" + baseURL + ":" + cleanPrefix),
		http:     newBuiltinHTTP(baseURL, opts, false, 4),
	}
}

func (p *biqugePagedProvider) ID() string              { return p.id }
func (p *biqugePagedProvider) Name() string            { return p.name }
func (p *biqugePagedProvider) Edition() string         { return "" }
func (p *biqugePagedProvider) BaseURL() string         { return p.baseURL }
func (p *biqugePagedProvider) Revision() string        { return p.revision }
func (p *biqugePagedProvider) Builtin() bool           { return true }
func (p *biqugePagedProvider) DirectMatch() bool       { return false }
func (p *biqugePagedProvider) HasSearch() bool         { return true }
func (p *biqugePagedProvider) ArchiveConcurrency() int { return 4 }
func (p *biqugePagedProvider) FindAlternate(string, string, string) (booksource.WorkBinding, bool) {
	return booksource.WorkBinding{}, false
}

func (p *biqugePagedProvider) stripPrefix(path string) (string, bool) {
	if p.prefix == "" {
		return path, true
	}
	want := "/" + p.prefix + "/"
	if !strings.HasPrefix(path, want) {
		return "", false
	}
	return "/" + strings.TrimPrefix(path, want), true
}

func (p *biqugePagedProvider) bookURL(bookID string) string {
	if p.prefix == "" {
		return fmt.Sprintf("%s/%s/", p.baseURL, bookID)
	}
	return fmt.Sprintf("%s/%s/%s/", p.baseURL, p.prefix, bookID)
}

func (p *biqugePagedProvider) bookPageURL(bookID string, page int) string {
	base := p.bookURL(bookID)
	if page <= 1 {
		return base
	}
	return base + fmt.Sprintf("index_%d.html", page)
}

func (p *biqugePagedProvider) extractBookID(raw string) (string, bool) {
	u, err := p.http.resolve(p.http.base, raw)
	if err != nil || u.RawQuery != "" {
		return "", false
	}
	rel, ok := p.stripPrefix(u.Path)
	if !ok {
		return "", false
	}
	m := rePagedBookPath.FindStringSubmatch(rel)
	if len(m) != 2 {
		return "", false
	}
	return m[1], true
}

func (p *biqugePagedProvider) Matches(raw string) bool {
	_, ok := p.extractBookID(raw)
	return ok
}

func (p *biqugePagedProvider) Search(ctx context.Context, query string) ([]booksource.SearchCandidate, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, errors.New("搜索关键词为空")
	}
	searchRaw := fmt.Sprintf("%s/search.php?q=%s", p.baseURL, url.QueryEscape(q))
	if p.prefix == "" {
		searchRaw += "&p=1"
	}
	target, err := p.http.resolve(p.http.base, searchRaw)
	if err != nil {
		return nil, err
	}
	doc, _, from, err := p.http.fetchHTML(ctx, target, p.baseURL+"/")
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var out []booksource.SearchCandidate
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "dl" {
			continue
		}
		var titleLink *html.Node
		for c := range n.Descendants() {
			if c.Type == html.ElementNode && c.Data == "a" && domHasAncestor(c, func(a *html.Node) bool {
				return a.Type == html.ElementNode && a.Data == "h3"
			}) {
				titleLink = c
				break
			}
		}
		if titleLink == nil {
			continue
		}
		href, err := p.http.resolve(from, domAttr(titleLink, "href"))
		if err != nil {
			continue
		}
		bookID, ok := p.extractBookID(href.String())
		if !ok || seen[bookID] {
			continue
		}
		seen[bookID] = true

		title := stripCategoryTag(domText(titleLink))
		if title == "" {
			continue
		}
		author := ""
		for c := range n.Descendants() {
			if c.Type == html.ElementNode && c.Data == "dd" && domHasClass(c, "book_other") {
				txt := domText(c)
				if strings.HasPrefix(txt, "作者：") || strings.HasPrefix(txt, "作者:") {
					author = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(txt, "作者："), "作者:"))
					break
				}
			}
		}
		out = append(out, booksource.SearchCandidate{
			SourceID:   p.id,
			SourceName: p.name,
			Revision:   p.revision,
			Title:      title,
			Author:     author,
			BookURL:    p.bookURL(bookID),
		})
		if len(out) >= builtinMaxSearchHits {
			break
		}
	}
	return out, nil
}

func (p *biqugePagedProvider) Inspect(ctx context.Context, raw string) (booksource.Book, error) {
	bookID, ok := p.extractBookID(raw)
	if !ok {
		return booksource.Book{}, errors.New("作品链接不匹配所选内置书源")
	}
	firstURL, err := p.http.resolve(p.http.base, p.bookPageURL(bookID, 1))
	if err != nil {
		return booksource.Book{}, err
	}
	firstDoc, _, from, err := p.http.fetchHTML(ctx, firstURL, p.baseURL+"/")
	if err != nil {
		return booksource.Book{}, err
	}

	title := stripCategoryTag(domMetaProperty(firstDoc, "og:novel:book_name"))
	if title == "" {
		title = stripCategoryTag(strings.TrimSuffix(domMetaProperty(firstDoc, "og:title"), "最新章节"))
	}
	author := domMetaProperty(firstDoc, "og:novel:author")
	desc := strings.ReplaceAll(strings.ReplaceAll(domMetaProperty(firstDoc, "og:description"), `\r\n`, "\n"), `\n`, "\n")
	status := domMetaProperty(firstDoc, "og:novel:status")
	cover := ""
	if rawCover := domMetaProperty(firstDoc, "og:image"); rawCover != "" {
		if cu, cerr := p.http.resolve(from, rawCover); cerr == nil {
			cover = cu.String()
		}
	}

	// 严格仅解析 <a class="page-link" href="..."> 中的真实目录页码，忽略 >= 9999 的模板占位符；超限时明确报错而非静默截断。
	maxPage := 1
	for n := range firstDoc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "a" || !domHasClass(n, "page-link") {
			continue
		}
		if m := rePagedIndexHref.FindStringSubmatch(domAttr(n, "href")); len(m) == 2 {
			if num, perr := strconv.Atoi(m[1]); perr == nil && num < 9999 {
				if num > builtinMaxTOCPages {
					return booksource.Book{}, fmt.Errorf("目录分页数（%d 页）超过上限（%d 页），已中止以避免不完整目录", num, builtinMaxTOCPages)
				}
				if num > maxPage {
					maxPage = num
				}
			}
		}
	}

	pageDocs := make([]*html.Node, maxPage)
	pageURLs := make([]*url.URL, maxPage)
	pageDocs[0] = firstDoc
	pageURLs[0] = from
	if maxPage > 1 {
		pageCtx, cancelPages := context.WithCancel(ctx)
		defer cancelPages()
		var wg sync.WaitGroup
		sem := make(chan struct{}, 2)
		errs := make([]error, maxPage)
		for page := 2; page <= maxPage; page++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-pageCtx.Done():
					errs[idx-1] = pageCtx.Err()
					return
				}
				defer func() { <-sem }()
				pu, uerr := p.http.resolve(p.http.base, p.bookPageURL(bookID, idx))
				if uerr != nil {
					errs[idx-1] = uerr
					cancelPages()
					return
				}
				// 单页偶发网络错误允许有限重试 1 次，避免整套分页目录轻易失败。
				var pdoc *html.Node
				var pfrom *url.URL
				var ferr error
				for attempt := 0; attempt < 2; attempt++ {
					pdoc, _, pfrom, ferr = p.http.fetchHTML(pageCtx, pu, firstURL.String())
					if ferr == nil || !isRetryableBookError(pageCtx, ferr) {
						break
					}
					if !sleepRetryContext(pageCtx, retryDelayForError(ferr, attempt)) {
						ferr = pageCtx.Err()
						break
					}
				}
				if ferr != nil {
					errs[idx-1] = fmt.Errorf("目录第 %d / %d 页获取失败: %w", idx, maxPage, ferr)
					cancelPages()
					return
				}
				pageDocs[idx-1] = pdoc
				pageURLs[idx-1] = pfrom
			}(page)
		}
		wg.Wait()
		for i := 1; i < maxPage; i++ {
			if errs[i] != nil {
				return booksource.Book{}, errs[i]
			}
		}
	}

	seen := map[string]bool{}
	var chapters []booksource.Chapter
	for i, pdoc := range pageDocs {
		if pdoc == nil {
			continue
		}
		pageFrom := pageURLs[i]
		if pageFrom == nil {
			pageFrom = from
		}
		for n := range pdoc.Descendants() {
			if n.Type != html.ElementNode || n.Data != "a" {
				continue
			}
			if !domHasAncestor(n, func(a *html.Node) bool { return domHasClass(a, "book_list2") }) {
				continue
			}
			chURL, uerr := p.http.resolve(pageFrom, domAttr(n, "href"))
			if uerr != nil {
				continue
			}
			rel, ok := p.stripPrefix(chURL.Path)
			if !ok {
				continue
			}
			m := rePagedChapterPath.FindStringSubmatch(rel)
			// 仅收集属于当前作品的主章节链接（忽略子分页 _2.html）。
			if len(m) != 4 || m[1] != bookID || m[3] != "" {
				continue
			}
			chTitle := domText(n)
			if chTitle == "" {
				continue
			}
			chID := sha256Hex(chURL.String())
			if seen[chID] {
				continue
			}
			seen[chID] = true
			if len(chapters) >= builtinMaxChapters {
				return booksource.Book{}, fmt.Errorf("目录章节数超过上限（%d 章），已中止以避免静默截断", builtinMaxChapters)
			}
			chapters = append(chapters, booksource.Chapter{
				ID:           chID,
				Title:        chTitle,
				Order:        len(chapters) + 1,
				URL:          chURL.String(),
				AccessStatus: extractor.ChapterAccessAvailable,
			})
		}
	}
	if len(chapters) == 0 {
		return booksource.Book{}, errors.New("内置书源未解析到章节目录")
	}

	canonicalURL := p.bookURL(bookID)
	book := booksource.Book{
		ID:               sha256Hex(p.id + "\x00" + canonicalURL),
		Title:            title,
		Author:           author,
		Description:      strings.TrimSpace(desc),
		Cover:            cover,
		Language:         "zh-CN",
		Status:           status,
		ChapterCount:     len(chapters),
		SourceID:         p.id,
		SourceName:       p.name,
		SourceURL:        canonicalURL,
		Revision:         p.revision,
		ActiveSourceKind: "alternative",
		Chapters:         chapters,
	}
	return book, nil
}

func (p *biqugePagedProvider) Cover(ctx context.Context, raw string) ([]byte, string, error) {
	return p.http.fetchCover(ctx, raw)
}

func (p *biqugePagedProvider) findNextChapterSubpage(doc *html.Node, pageFrom *url.URL, bookID, chapterNum string, nextPage int) (*url.URL, bool) {
	wantSub := strconv.Itoa(nextPage)
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "a" {
			continue
		}
		href := domAttr(n, "href")
		if href == "" {
			continue
		}
		u, err := p.http.resolve(pageFrom, href)
		if err != nil {
			continue
		}
		rel, ok := p.stripPrefix(u.Path)
		if !ok {
			continue
		}
		m := rePagedChapterPath.FindStringSubmatch(rel)
		if len(m) == 4 && m[1] == bookID && m[2] == chapterNum && m[3] == wantSub {
			return u, true
		}
	}
	return nil, false
}

func (p *biqugePagedProvider) Body(ctx context.Context, ch booksource.Chapter, _ map[string]bool) (*html.Node, error) {
	firstURL, err := p.http.resolve(p.http.base, ch.URL)
	if err != nil || ch.ID != sha256Hex(firstURL.String()) {
		return nil, errors.New("章节身份无效")
	}
	rel, ok := p.stripPrefix(firstURL.Path)
	if !ok {
		return nil, errors.New("章节路径不属于当前来源")
	}
	m := rePagedChapterPath.FindStringSubmatch(rel)
	if len(m) != 4 || m[3] != "" {
		return nil, errors.New("章节路径格式无效")
	}
	bookID, chapterNum := m[1], m[2]

	var paragraphs []string
	visitedURLs := map[string]bool{}
	seenPageHashes := map[string]bool{}
	currentURL := firstURL

	for page := 1; ; page++ {
		if visitedURLs[currentURL.String()] {
			return nil, fmt.Errorf("章节第 %d 分页出现链接循环", page)
		}
		visitedURLs[currentURL.String()] = true

		doc, _, finalURL, ferr := p.http.fetchHTML(ctx, currentURL, firstURL.String())
		if ferr != nil {
			// 已知后续分页失败绝不返回残缺正文，确保章节完整性。
			if page == 1 {
				return nil, ferr
			}
			return nil, fmt.Errorf("章节第 %d 分页获取失败: %w", page, ferr)
		}
		if finalURL != nil {
			finalRel, ok := p.stripPrefix(finalURL.Path)
			fm := rePagedChapterPath.FindStringSubmatch(finalRel)
			if !ok || len(fm) != 4 || fm[1] != bookID || fm[2] != chapterNum {
				return nil, fmt.Errorf("章节第 %d 分页跳转到异常页面（%s）", page, finalURL.Path)
			}
		}

		var pageLines []string
		foundArticle := false
		for n := range doc.Descendants() {
			if n.Type != html.ElementNode || n.Data != "article" {
				continue
			}
			foundArticle = true
			for _, line := range domLines(n) {
				cleaned := cleanBuiltinLine(line, ch.Title)
				if cleaned != "" {
					pageLines = append(pageLines, cleaned)
				}
			}
		}
		if !foundArticle {
			return nil, fmt.Errorf("章节第 %d 分页缺少正文容器", page)
		}
		if len(pageLines) == 0 {
			return nil, fmt.Errorf("章节第 %d 分页未返回有效正文", page)
		}
		pageHash := sha256Hex(strings.Join(pageLines, "\n"))
		if seenPageHashes[pageHash] {
			return nil, fmt.Errorf("章节第 %d 分页重复返回已有正文，拒绝保存异常章节", page)
		}
		seenPageHashes[pageHash] = true
		paragraphs = append(paragraphs, pageLines...)

		pageFrom := finalURL
		if pageFrom == nil {
			pageFrom = currentURL
		}
		nextURL, hasNext := p.findNextChapterSubpage(doc, pageFrom, bookID, chapterNum, page+1)
		if !hasNext {
			break
		}
		if page >= builtinMaxSubPages {
			return nil, fmt.Errorf("章节分页超过上限（%d 页），拒绝截断归档", builtinMaxSubPages)
		}
		currentURL = nextURL
	}
	if len(paragraphs) == 0 {
		return nil, errors.New("内置书源未返回有效章节正文")
	}
	return buildParagraphDoc(paragraphs), nil
}

// -----------------------------------------------------------------------------
// 内置渠道 B：biquge345（POST /s.php 表单搜索 + 单页全量目录 + 正文去噪）
// -----------------------------------------------------------------------------

var (
	re345BookPath    = regexp.MustCompile(`^/book/([0-9]+)/?$`)
	re345ChapterPath = regexp.MustCompile(`^/chapter/([0-9]+)/([0-9]+)\.html$`)
)

type biquge345Provider struct {
	id       string
	name     string
	baseURL  string
	revision string
	http     *builtinHTTP
	searchMu sync.Mutex
}

func newBiquge345Provider(opts booksource.Options) *biquge345Provider {
	const base = "https://www.xbiquge345.com"
	return &biquge345Provider{
		id:       "biquge345",
		name:     "笔趣阁 (xbiquge345)",
		baseURL:  base,
		revision: sha256Hex("builtin-biquge345:v2:" + base),
		http:     newBuiltinHTTP(base, opts, true, 4),
	}
}

func (p *biquge345Provider) ID() string              { return p.id }
func (p *biquge345Provider) Name() string            { return p.name }
func (p *biquge345Provider) Edition() string         { return "" }
func (p *biquge345Provider) BaseURL() string         { return p.baseURL }
func (p *biquge345Provider) Revision() string        { return p.revision }
func (p *biquge345Provider) Builtin() bool           { return true }
func (p *biquge345Provider) DirectMatch() bool       { return false }
func (p *biquge345Provider) HasSearch() bool         { return true }
func (p *biquge345Provider) ArchiveConcurrency() int { return 4 }
func (p *biquge345Provider) FindAlternate(string, string, string) (booksource.WorkBinding, bool) {
	return booksource.WorkBinding{}, false
}

func (p *biquge345Provider) extractBookID(raw string) (string, bool) {
	u, err := p.http.resolve(p.http.base, raw)
	if err != nil || u.RawQuery != "" {
		return "", false
	}
	m := re345BookPath.FindStringSubmatch(u.Path)
	if len(m) != 2 {
		return "", false
	}
	return m[1], true
}

func (p *biquge345Provider) Matches(raw string) bool {
	_, ok := p.extractBookID(raw)
	return ok
}

func (p *biquge345Provider) Search(ctx context.Context, query string) ([]booksource.SearchCandidate, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, errors.New("搜索关键词为空")
	}
	target, err := p.http.resolve(p.http.base, p.baseURL+"/s.php")
	if err != nil {
		return nil, err
	}
	p.searchMu.Lock()
	defer p.searchMu.Unlock()

	searchOnce := func() ([]booksource.SearchCandidate, error) {
		form := url.Values{}
		form.Set("type", "articlename")
		form.Set("s", q)
		form.Set("submit", "")
		doc, _, from, err := p.http.postFormHTML(ctx, target, form, p.baseURL+"/")
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		var out []booksource.SearchCandidate
		for ul := range doc.Descendants() {
			if ul.Type != html.ElementNode || ul.Data != "ul" || !domHasClass(ul, "search") {
				continue
			}
			for li := ul.FirstChild; li != nil; li = li.NextSibling {
				if li.Type != html.ElementNode || li.Data != "li" || domHasClass(li, "fen") {
					continue
				}
				var nameLink, authorNode *html.Node
				for c := range li.Descendants() {
					if c.Type == html.ElementNode && c.Data == "a" {
						if nameLink == nil && domHasAncestor(c, func(a *html.Node) bool { return domHasClass(a, "name") }) {
							nameLink = c
						} else if authorNode == nil && domHasAncestor(c, func(a *html.Node) bool { return domHasClass(a, "zuo") }) {
							authorNode = c
						}
					}
				}
				if nameLink == nil {
					continue
				}
				href, uerr := p.http.resolve(from, domAttr(nameLink, "href"))
				if uerr != nil {
					continue
				}
				bookID, ok := p.extractBookID(href.String())
				if !ok || seen[bookID] {
					continue
				}
				seen[bookID] = true
				title := stripCategoryTag(domText(nameLink))
				if title == "" {
					continue
				}
				out = append(out, booksource.SearchCandidate{
					SourceID:   p.id,
					SourceName: p.name,
					Revision:   p.revision,
					Title:      title,
					Author:     domText(authorNode),
					BookURL:    fmt.Sprintf("%s/book/%s/", p.baseURL, bookID),
				})
				if len(out) >= builtinMaxSearchHits {
					break
				}
			}
		}
		return out, nil
	}

	hits, err := searchOnce()
	if err != nil || len(hits) > 0 {
		return hits, err
	}
	// /s.php 存在会话软限流，空结果时在未取消前提下短暂退避重试一次。
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return searchOnce()
}

func (p *biquge345Provider) Inspect(ctx context.Context, raw string) (booksource.Book, error) {
	bookID, ok := p.extractBookID(raw)
	if !ok {
		return booksource.Book{}, errors.New("作品链接不匹配所选内置书源")
	}
	canonicalURL := fmt.Sprintf("%s/book/%s/", p.baseURL, bookID)
	target, err := p.http.resolve(p.http.base, canonicalURL)
	if err != nil {
		return booksource.Book{}, err
	}
	doc, _, from, err := p.http.fetchHTML(ctx, target, p.baseURL+"/")
	if err != nil {
		return booksource.Book{}, err
	}

	var title, author, desc, cover string
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch {
		case title == "" && n.Data == "h1" && domHasAncestor(n, func(a *html.Node) bool { return domHasClass(a, "right_border") }):
			title = stripCategoryTag(domText(n))
		case author == "" && n.Data == "a" && domHasAncestor(n, func(a *html.Node) bool { return domHasClass(a, "x1") }):
			author = domText(n)
		case desc == "" && n.Data == "div" && domHasClass(n, "x3"):
			desc = domText(n)
		case cover == "" && n.Data == "img" && domHasAncestor(n, func(a *html.Node) bool { return domHasClass(a, "zhutu") }):
			if cu, cerr := p.http.resolve(from, domAttr(n, "src")); cerr == nil {
				cover = cu.String()
			}
		}
	}
	if title == "" {
		title = stripCategoryTag(domMetaProperty(doc, "og:novel:book_name"))
	}
	if author == "" {
		author = domMetaProperty(doc, "og:novel:author")
	}
	if desc == "" {
		desc = strings.TrimSpace(domMetaProperty(doc, "og:description"))
	}

	seen := map[string]bool{}
	var chapters []booksource.Chapter
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "a" {
			continue
		}
		if !domHasAncestor(n, func(a *html.Node) bool { return a.Data == "ul" && domHasClass(a, "info") }) {
			continue
		}
		chURL, uerr := p.http.resolve(from, domAttr(n, "href"))
		if uerr != nil {
			continue
		}
		m := re345ChapterPath.FindStringSubmatch(chURL.Path)
		if len(m) != 3 || m[1] != bookID {
			continue
		}
		chTitle := domText(n)
		if chTitle == "" {
			continue
		}
		chID := sha256Hex(chURL.String())
		if seen[chID] {
			continue
		}
		seen[chID] = true
		if len(chapters) >= builtinMaxChapters {
			return booksource.Book{}, fmt.Errorf("目录章节数超过上限（%d 章），已中止以避免静默截断", builtinMaxChapters)
		}
		chapters = append(chapters, booksource.Chapter{
			ID:           chID,
			Title:        chTitle,
			Order:        len(chapters) + 1,
			URL:          chURL.String(),
			AccessStatus: extractor.ChapterAccessAvailable,
		})
	}
	if len(chapters) == 0 {
		return booksource.Book{}, errors.New("内置书源未解析到章节目录")
	}

	return booksource.Book{
		ID:               sha256Hex(p.id + "\x00" + canonicalURL),
		Title:            title,
		Author:           author,
		Description:      desc,
		Cover:            cover,
		Language:         "zh-CN",
		Status:           domMetaProperty(doc, "og:novel:status"),
		ChapterCount:     len(chapters),
		SourceID:         p.id,
		SourceName:       p.name,
		SourceURL:        canonicalURL,
		Revision:         p.revision,
		ActiveSourceKind: "alternative",
		Chapters:         chapters,
	}, nil
}

func (p *biquge345Provider) Cover(ctx context.Context, raw string) ([]byte, string, error) {
	return p.http.fetchCover(ctx, raw)
}

func (p *biquge345Provider) Body(ctx context.Context, ch booksource.Chapter, _ map[string]bool) (*html.Node, error) {
	target, err := p.http.resolve(p.http.base, ch.URL)
	if err != nil || ch.ID != sha256Hex(target.String()) {
		return nil, errors.New("章节身份无效")
	}
	m := re345ChapterPath.FindStringSubmatch(target.Path)
	if len(m) != 3 {
		return nil, errors.New("章节路径格式无效")
	}
	bookID, chapterNum := m[1], m[2]

	doc, _, finalURL, err := p.http.fetchHTML(ctx, target, p.baseURL+"/")
	if err != nil {
		return nil, err
	}
	if finalURL != nil {
		fm := re345ChapterPath.FindStringSubmatch(finalURL.Path)
		if len(fm) != 3 || fm[1] != bookID || fm[2] != chapterNum {
			return nil, fmt.Errorf("章节页面跳转到异常地址（%s）", finalURL.Path)
		}
	}
	var container *html.Node
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && (domAttr(n, "id") == "txt" || (n.Data == "div" && domHasClass(n, "txt"))) {
			container = n
			break
		}
	}
	if container == nil {
		return nil, errors.New("内置书源未找到正文容器")
	}
	var paragraphs []string
	for _, line := range domLines(container) {
		cleaned := cleanBuiltinLine(line, ch.Title)
		if cleaned != "" {
			paragraphs = append(paragraphs, cleaned)
		}
	}
	if len(paragraphs) == 0 {
		return nil, errors.New("内置书源未返回有效章节正文")
	}
	return buildParagraphDoc(paragraphs), nil
}

// cleanBuiltinLine 去除常见网文页内分页标记、站点短广告与重复章节标题行。
func cleanBuiltinLine(line, chapterTitle string) string {
	s := strings.TrimSpace(line)
	for _, marker := range []string{
		"（本章未完，请点击下一页继续阅读）",
		"(本章未完，请点击下一页继续阅读)",
		"本章未完，请点击下一页继续阅读",
	} {
		s = strings.ReplaceAll(s, marker, "")
	}
	s = strings.TrimSpace(rePageMark.ReplaceAllString(s, ""))
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	for _, hostHint := range []string{"xbiquge345.com", "biquge345.com", "biquge5.com", "fsshu.com"} {
		if strings.Contains(lower, hostHint) {
			return ""
		}
	}
	if strings.HasPrefix(s, "一秒记住") || strings.HasPrefix(s, "记住本站域名") {
		return ""
	}
	if len([]rune(s)) <= 40 && (strings.Contains(s, "笔趣阁") || strings.Contains(s, "手机阅读")) {
		return ""
	}
	if chapterTitle != "" && reWhitespace.ReplaceAllString(s, "") == reWhitespace.ReplaceAllString(chapterTitle, "") {
		return ""
	}
	return s
}

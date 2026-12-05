package booksource

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"media-fetcher/core/extractor"
)

type fixtureTransport map[string]string

func (f fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" {
		panic("unexpected credentials")
	}
	body, ok := f[req.URL.RequestURI()]
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func TestTwoStructures(t *testing.T) {
	for _, source := range []string{
		`{"id":"library-one","name":"书库","base":"https://one.example","bookPath":"/book","title":"h1","author":".author","entries":"li","chapterLink":"a","volume":".volume","body":"article","chapterNext":".next"}`,
		`{"id":"library-two","name":"作者页","base":"https://two.example","bookPath":"/book","title":".title","author":".writer","entries":".entry","chapterLink":"a","volume":".part","body":".prose","chapterNext":"a.next"}`,
	} {
		s, err := Load(strings.NewReader(source))
		if err != nil {
			t.Fatal(err)
		}
		s.client.Transport = fixtureTransport{
			"/book": `<h1 class="title">标题</h1><b class="author writer">作者</b><ol><li class="entry"><span class="volume part">卷一</span><a href="./1">第一章</a></li><li class="entry"><a href="./1">重复</a></li></ol>`,
			"/1":    `<article class="prose"><p>上页</p><script>test()</script></article><a class="next" href="/2">下一页</a>`,
			"/2":    `<article class="prose"><p>下页</p></article>`,
		}
		book, err := s.Inspect(context.Background(), s.base.String()+"/book")
		if err != nil {
			t.Fatal(err)
		}
		if book.Title != "标题" || book.Author != "作者" || len(book.Chapters) != 1 || book.Chapters[0].Volume != "卷一" {
			t.Fatalf("%+v", book)
		}
		node, err := s.Body(t.Context(), book.Chapters[0], nil)
		if err != nil || node.FirstChild == nil || node.FirstChild.NextSibling == nil {
			t.Fatalf("分页正文错误: %v", err)
		}
	}
}

func TestInvalidConfiguration(t *testing.T) {
	for _, raw := range []string{
		`{"id":"x","name":"x","base":"http://localhost","bookPath":"/","title":"h1","entries":"li","chapterLink":"a","body":"main"}`,
		`{"id":"x","name":"x","base":"https://a.example","bookPath":"[","title":"h1","entries":"li","chapterLink":"a","body":"main"}`,
		`{"id":"x","name":"x","base":"https://a.example","bookPath":"/","title":"h1","entries":"li","chapterLink":"a","body":"main","script":"no"}`,
	} {
		if _, err := Load(strings.NewReader(raw)); err == nil {
			t.Fatalf("接受了无效配置")
		}
	}
}

func TestDirectoryPaginationEncodingAndLockedRows(t *testing.T) {
	rule := `{"id":"sample","name":"测试","base":"https://book.example","bookPath":"/work","encoding":"gb18030","title":"h1","entries":"li","locked":".locked","chapterLink":"a","tocNext":".next","body":"main","chapterNext":".next"}`
	s, err := Load(strings.NewReader(rule))
	if err != nil {
		t.Fatal(err)
	}
	gb := func(text string) string {
		binary, err := simplifiedchinese.GB18030.NewEncoder().String(text)
		if err != nil {
			t.Fatal(err)
		}
		return binary
	}
	pages := fixtureTransport{
		"/work":        gb(`<h1>中文作品</h1><ul><li class="locked">锁定章</li><li><a href="/one">第一章</a></li></ul><a class="next" href="?page=2">目录下一页</a>`),
		"/work?page=2": gb(`<li><a href="/one">重复章</a></li><li><a href="/two">第二章</a></li>`),
		"/one":         gb(`<main>第一章</main><a class="next" href="/two">下一章</a>`),
	}
	s.client.Transport = pages
	book, err := s.Inspect(t.Context(), "https://book.example/work")
	if err != nil || book.Title != "中文作品" || len(book.Chapters) != 3 || !book.Chapters[0].Locked || book.Chapters[0].Title != "锁定章" {
		t.Fatalf("目录数据错误: %+v %v", book, err)
	}
	if _, err := s.Body(t.Context(), book.Chapters[1], map[string]bool{book.Chapters[2].URL: true}); err == nil {
		t.Fatal("正文分页混入另一选章")
	}
	pages["/work?page=2"] = gb(`<a class="next" href="/work">循环至首目录</a>`)
	if _, err := s.Inspect(t.Context(), "https://book.example/work"); err == nil {
		t.Fatal("目录循环未拒绝")
	}
	if _, err := s.Inspect(t.Context(), "https://outside.example/work"); err == nil {
		t.Fatal("跨域作品未拒绝")
	}
}

type readResponse func(*http.Request) (*http.Response, error)

func (f readResponse) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRateLimitCancellationAndCover(t *testing.T) {
	const rule = `{"id":"test","name":"作品","base":"https://example.org","bookPath":"/book","chapterPath":"/chapter","title":"h1","cover":"img.cover","entries":"li","chapterLink":"a","body":"main"}`
	s, err := Load(strings.NewReader(rule))
	if err != nil {
		t.Fatal(err)
	}
	if s.ID() != "test" || len(s.Revision()) != 64 || s.Matches("https://example.org/book?token=bad") || !s.Matches("https://example.org/book") {
		t.Fatal("作品来源身份校验错误")
	}
	var calls int
	s.client.Transport = readResponse(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{Request: r, StatusCode: 429, Header: http.Header{"Retry-After": {"90"}},
			Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	for range 2 {
		if _, err := s.Inspect(t.Context(), "https://example.org/book"); !errors.Is(err, extractor.ErrNetworkFailed) {
			t.Fatalf("限流返回: %v", err)
		}
	}
	if calls != 1 || time.Until(s.next) < 60*time.Second {
		t.Fatal("限流后再次向站点发请求")
	}
	s.next = time.Time{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.gate <- struct{}{}
	if _, err := s.Inspect(ctx, "https://example.org/book"); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消未生效: %v", err)
	}
	<-s.gate
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 7, 8))); err != nil {
		t.Fatal(err)
	}
	s.client.Transport = fixtureTransport{
		"/book":  `<h1>作品</h1><img class="cover" src="/cover"><li><a href="/chapter">第一章</a></li><li><a href="/notes">不收录</a></li>`,
		"/cover": imageData.String(),
	}
	b, err := s.Inspect(t.Context(), "https://example.org/book")
	if err != nil || len(b.Chapters) != 1 || b.Cover != "https://example.org/cover" {
		t.Fatalf("目录或封面错误: %+v %v", b, err)
	}
	if raw, mime, err := s.Cover(t.Context(), b.Cover); err != nil || mime != "image/png" || !bytes.Equal(raw, imageData.Bytes()) {
		t.Fatalf("未验证并返回 PNG: %s %v", mime, err)
	}
	if _, _, err := s.Cover(t.Context(), "https://outside.example/cover"); err == nil {
		t.Fatal("允许跨域取封面")
	}
}

func TestRejectsUnusableDocumentsAndRedirects(t *testing.T) {
	const rule = `{"id":"test","name":"测试","base":"https://test.example","bookPath":"/book","title":"h1","toc":"a.catalog","entries":"li","chapterLink":"a","body":"main","blocked":"#notice"}`
	s, err := Load(strings.NewReader(rule))
	if err != nil {
		t.Fatal(err)
	}
	input := "https://test.example/book"
	s.client.Transport = fixtureTransport{"/book": `<h1>题名</h1><a class="catalog" href="/catalog">目录</a>`, "/catalog": `<li><a href="/chapter">题目</a></li>`, "/chapter": `<main><p>正文</p></main><div id="notice">受限</div>`}
	book, err := s.Inspect(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Body(t.Context(), book.Chapters[0], nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("受限结果: %v", err)
	}
	s.client.Transport = readResponse(func(r *http.Request) (*http.Response, error) {
		return &http.Response{Request: r, StatusCode: 302, Header: http.Header{"Location": {"https://outside.example/book"}},
			Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if _, err = s.Inspect(t.Context(), input); !errors.Is(err, extractor.ErrNetworkFailed) {
		t.Fatalf("跨域跳转结果: %v", err)
	}
	s.client.Transport = fixtureTransport{}
	if _, err = s.Inspect(t.Context(), input); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("404 结果: %v", err)
	}
}

func TestExcludeSelectorsLocalHostAndAlternates(t *testing.T) {
	// 拒绝本地域名后缀。
	for _, host := range []string{"https://app.local", "https://intranet.internal", "https://box.lan"} {
		raw := `{"id":"bad","name":"坏","base":"` + host + `","bookPath":"/book","title":"h1","entries":"li","chapterLink":"a","body":"main"}`
		if _, err := Load(strings.NewReader(raw)); err == nil {
			t.Fatalf("接受了本地域名 %s", host)
		}
	}

	const rule = `{
		"id":"ws-test","name":"维基测试","edition":"公开校本",
		"base":"https://wiki.example","bookPath":"/wiki/[^/:]+","chapterPath":"/wiki/[^/:]+/[^:]+",
		"title":"h1","author":".author","entries":"ul li","chapterLink":"a","body":".content",
		"exclude":["#nav",".edit"],
		"alternates":[{"originSite":"fanqie","originId":"727","bookUrl":"https://wiki.example/wiki/Work","edition":"校对版"}]
	}`
	s, err := Load(strings.NewReader(rule))
	if err != nil {
		t.Fatal(err)
	}
	b, ok := s.FindAlternate("fanqie", "727", "")
	if !ok || b.BookURL != "https://wiki.example/wiki/Work" || b.Edition != "校对版" {
		t.Fatalf("备选绑定匹配失败: %+v %v", b, ok)
	}
	if _, ok := s.FindAlternate("fanqie", "999", ""); ok {
		t.Fatal("不应匹配未绑定的作品 ID")
	}
	s.client.Transport = fixtureTransport{
		"/wiki/Work":     `<h1>西遊記</h1><span class="author">吳承恩</span><ul><li><a href="/wiki/Work/Ch1">第一回</a></li></ul>`,
		"/wiki/Work/Ch1": `<div class="content"><div id="nav">导航栏不应收录</div><p>正文首段</p><dl><dd>詩曰：測試詩句</dd></dl><span class="edit">编辑</span></div>`,
	}
	book, err := s.Inspect(t.Context(), "https://wiki.example/wiki/Work")
	if err != nil || len(book.Chapters) != 1 || book.Edition != "公开校本" {
		t.Fatalf("Inspect 失败: %+v %v", book, err)
	}
	node, err := s.Body(t.Context(), book.Chapters[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	text := label(node, 4096)
	if strings.Contains(text, "导航栏") || strings.Contains(text, "编辑") {
		t.Fatalf("未排除噪音节点: %q", text)
	}
	if !strings.Contains(text, "正文首段") || !strings.Contains(text, "詩曰：測試詩句") {
		t.Fatalf("正文或诗句缺失: %q", text)
	}
}

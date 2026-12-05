package booksource

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"media-fetcher/core/extractor"
)

type dynamicTransport map[string]struct {
	contentType string
	body        string
	status      int
}

func (d dynamicTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	item, ok := d[req.URL.RequestURI()]
	if !ok {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":"not found"}`)),
			Request:    req,
		}, nil
	}
	st := item.status
	if st == 0 {
		st = http.StatusOK
	}
	ct := item.contentType
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	return &http.Response{
		StatusCode: st,
		Header:     http.Header{"Content-Type": {ct}},
		Body:       io.NopCloser(strings.NewReader(item.body)),
		Request:    req,
	}, nil
}

func TestHashRouterSPAWithJSONAPIAndSearch(t *testing.T) {
	const rule = `{
		"id":"spa-json","name":"SPA 开源书库","edition":"公开校对版",
		"base":"https://spa.example","bookPath":"/?","bookFragment":"/book/(?P<id>[0-9]+)/?",
		"dataFormat":"json",
		"bookApi":"/api/book/{id}.json",
		"tocApi":"/api/book/{id}/chapters.json",
		"chapterApi":"/api/book/{bookId}/chapter/{chapterId}.json",
		"language":"zh-CN",
		"title":"data.title","author":"data.author","description":"data.intro","status":"data.status","cover":"data.cover",
		"entries":"data.chapters","chapterId":"cid","chapterTitle":"name","volume":"vol","locked":"locked",
		"tocNext":"data.nextPage",
		"body":"data.paragraphs","chapterNext":"data.nextPart","blocked":"data.blocked",
		"search":{
			"url":"/api/search?q={query}","format":"json",
			"results":"data.items","id":"id","title":"title","author":"author","edition":"ver",
			"urlTemplate":"/#/book/{id}/"
		}
	}`
	s, err := Load(strings.NewReader(rule))
	if err != nil {
		t.Fatal(err)
	}
	if !s.HasSearch() || !s.Matches("https://spa.example/#/book/341/") || !s.Matches("https://spa.example/#/book/342/") || s.Matches("https://spa.example/#/other/1") {
		t.Fatal("Hash 路由匹配判断错误")
	}

	s.client.Transport = dynamicTransport{
		"/api/book/341.json": {body: `{"data":{"title":"星海游记","author":"甲作者","intro":"简介","status":"已完结"}}`},
		"/api/book/342.json": {body: `{"data":{"title":"另一部作品","author":"乙作者"}}`},
		"/api/book/341/chapters.json": {body: `{"data":{"chapters":[
			{"cid":"c1","name":"第一章","vol":"卷一","locked":false},
			{"cid":"c2","name":"第二章（锁定）","vol":"卷一","locked":true}
		],"nextPage":"/api/book/341/chapters-p2.json"}}`},
		"/api/book/341/chapters-p2.json": {body: `{"data":{"chapters":[
			{"cid":"c3","name":"第三章","vol":"卷二","locked":false}
		]}}`},
		"/api/book/342/chapters.json":      {body: `{"data":{"chapters":[{"cid":"c1","name":"序章","locked":false}]}}`},
		"/api/book/341/chapter/c1.json":    {body: `{"data":{"paragraphs":["第一段正文","第二段正文"],"nextPart":"/api/book/341/chapter/c1-p2.json"}}`},
		"/api/book/341/chapter/c1-p2.json": {body: `{"data":{"paragraphs":["分页续段"]}}`},
		"/api/search?q=%E6%98%9F%E6%B5%B7": {body: `{"data":{"items":[
			{"id":"341","title":"星海游记","author":"甲作者","ver":"修订版"},
			{"id":"../bad","title":"越界注入","author":"坏人"}
		]}}`},
	}

	b341, err := s.Inspect(t.Context(), "https://spa.example/#/book/341/")
	if err != nil {
		t.Fatalf("Inspect 341 failed: %v", err)
	}
	b342, err := s.Inspect(t.Context(), "https://spa.example/#/book/342/")
	if err != nil {
		t.Fatalf("Inspect 342 failed: %v", err)
	}
	if b341.ID == b342.ID || b341.SourceURL != "https://spa.example/#/book/341/" {
		t.Fatalf("Hash 路由作品身份未隔离: %q vs %q, url=%q", b341.ID, b342.ID, b341.SourceURL)
	}
	if b341.Title != "星海游记" || b341.Author != "甲作者" || b341.Status != "已完结" || len(b341.Chapters) != 3 {
		t.Fatalf("元数据或分页目录异常: %+v", b341)
	}
	if !b341.Chapters[1].Locked || b341.Chapters[2].Volume != "卷二" {
		t.Fatalf("锁章或分卷解析异常: %+v", b341.Chapters)
	}
	// 正文分页读取。
	body, err := s.Body(t.Context(), b341.Chapters[0], nil)
	if err != nil {
		t.Fatalf("Body failed: %v", err)
	}
	text := label(body, 4096)
	if !strings.Contains(text, "第一段正文") || !strings.Contains(text, "分页续段") {
		t.Fatalf("JSON 正文分页缺失: %q", text)
	}
	// 搜索应编码关键词并过滤非法注入 ID。
	results, err := s.Search(t.Context(), "星海")
	if err != nil || len(results) != 1 || results[0].BookURL != "https://spa.example/#/book/341/" || results[0].Edition != "修订版" {
		t.Fatalf("JSON 搜索结果异常: %+v %v", results, err)
	}
}

func TestEmbeddedJSONScriptAndVarAndHTMLSearch(t *testing.T) {
	const scriptRule = `{
		"id":"next-embed","name":"内嵌JSON书库",
		"base":"https://ssr.example","bookPath":"/works/[0-9]+",
		"embedScript":"script#__NEXT_DATA__",
		"title":"props.book.title","author":"props.book.author",
		"entries":"props.chapters","chapterTitle":"title","chapterLink":"href",
		"body":"props.chapter.html",
		"exclude":[".ad"],
		"search":{"url":"/search?q={query}","format":"html","results":".res-item","title":"a","author":".by","link":"a"}
	}`
	s, err := Load(strings.NewReader(scriptRule))
	if err != nil {
		t.Fatal(err)
	}
	s.client.Transport = dynamicTransport{
		"/works/7": {
			contentType: "text/html; charset=utf-8",
			body:        `<html><body><script id="__NEXT_DATA__" type="application/json">{"props":{"book":{"title":"内嵌作品","author":"林某"},"chapters":[{"title":"序","href":"/read/7-1"}]}}</script></body></html>`,
		},
		"/read/7-1": {
			contentType: "text/html; charset=utf-8",
			body:        `<html><body><script id="__NEXT_DATA__" type="application/json">{"props":{"chapter":{"html":"<p>内嵌正文</p><div class=\"ad\">广告</div>"}}}</script></body></html>`,
		},
		"/search?q=%E5%86%85%E5%B5%8C": {
			contentType: "text/html; charset=utf-8",
			body:        `<div class="res-item"><a href="/works/7">内嵌作品</a><span class="by">林某</span></div><div class="res-item"><a href="https://evil.example/works/8">跨域结果</a></div>`,
		},
	}
	b, err := s.Inspect(t.Context(), "https://ssr.example/works/7")
	if err != nil || b.Title != "内嵌作品" || len(b.Chapters) != 1 {
		t.Fatalf("内嵌 JSON Inspect 失败: %+v %v", b, err)
	}
	node, err := s.Body(t.Context(), b.Chapters[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	text := label(node, 4096)
	if !strings.Contains(text, "内嵌正文") || strings.Contains(text, "广告") {
		t.Fatalf("内嵌 HTML 片段清洗异常: %q", text)
	}
	hits, err := s.Search(t.Context(), "内嵌")
	if err != nil || len(hits) != 1 || hits[0].BookURL != "https://ssr.example/works/7" || hits[0].Author != "林某" {
		t.Fatalf("HTML 搜索异常: %+v %v", hits, err)
	}

	// 验证 embedVar（如 window.__INITIAL_STATE__）+ 深度超限拒绝 + 取消。
	const varRule = `{
		"id":"var-embed","name":"变量内嵌",
		"base":"https://var.example","bookPath":"/b/[0-9]+",
		"embedVar":"window.__STATE__",
		"title":"book.name","entries":"book.list","chapterTitle":"t","chapterLink":"u","body":"ch.text"
	}`
	vs, err := Load(strings.NewReader(varRule))
	if err != nil {
		t.Fatal(err)
	}
	vs.client.Transport = dynamicTransport{
		"/b/1": {contentType: "text/html; charset=utf-8", body: `<script>window.__STATE__ = {"book":{"name":"状态书","extra":undefined,"list":[{"t":"第一章","u":"/c/1"}]}};</script>`},
		"/c/1": {contentType: "text/html; charset=utf-8", body: `<script>window.__STATE__ = {"ch":{"text":"第一行\n第二行"}};</script>`},
	}
	vb, err := vs.Inspect(t.Context(), "https://var.example/b/1")
	if err != nil || vb.Title != "状态书" || len(vb.Chapters) != 1 {
		t.Fatalf("embedVar Inspect 失败: %+v %v", vb, err)
	}
	vnode, err := vs.Body(t.Context(), vb.Chapters[0], nil)
	if err != nil || !strings.Contains(label(vnode, 1024), "第二行") {
		t.Fatalf("embedVar Body 失败: %v", err)
	}

	// 验证嵌套过深的 JSON 被拒绝。
	deep := strings.Repeat(`{"a":`, 40) + `1` + strings.Repeat(`}`, 40)
	if _, err := decodeBoundedJSON([]byte(deep)); err == nil {
		t.Fatal("嵌套过深的 JSON 未被拒绝")
	}

	// 验证已取消的上下文不发搜索请求。
	cctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Search(cctx, "内嵌"); !errors.Is(err, context.Canceled) && !errors.Is(err, extractor.ErrNetworkFailed) {
		t.Fatalf("取消搜索应返回错误: %v", err)
	}
}

package qqreader

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/html"

	"media-fetcher/core/extractor"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 22, G: 119, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseURLAndCleanSource(t *testing.T) {
	valid := []struct {
		raw       string
		bookID    string
		chapterID string
		canonical string
	}{
		{"https://book.qq.com/book-detail/59745972", "59745972", "", "https://book.qq.com/book-detail/59745972"},
		{"https://book.qq.com/book-detail/59745972/?from=share#top", "59745972", "", "https://book.qq.com/book-detail/59745972"},
		{"https://book.qq.com/book-chapter/59745972", "59745972", "", "https://book.qq.com/book-detail/59745972"},
		{"https://ubook.reader.qq.com/book-detail/59745972", "59745972", "", "https://book.qq.com/book-detail/59745972"},
		{"https://ubook.qq.com/5/intro.html?bid=59745972&extra=1", "59745972", "", "https://book.qq.com/book-detail/59745972"},
		{"https://book.qq.com/book-read/59745972/1", "59745972", "1", "https://book.qq.com/book-read/59745972/1"},
		{"https://ubook.reader.qq.com/book-read/59745972/12/", "59745972", "12", "https://book.qq.com/book-read/59745972/12"},
	}
	for _, tc := range valid {
		got, err := ParseURL(tc.raw)
		if err != nil {
			t.Fatalf("ParseURL(%q) 失败: %v", tc.raw, err)
		}
		if got.BookID != tc.bookID || got.ChapterID != tc.chapterID || got.Canonical != tc.canonical {
			t.Fatalf("ParseURL(%q) = %+v，期望 %+v", tc.raw, got, tc)
		}
		if cleaned := CleanSource(tc.raw); cleaned != tc.canonical {
			t.Fatalf("CleanSource(%q) = %q，期望 %q", tc.raw, cleaned, tc.canonical)
		}
	}

	invalid := []string{
		"",
		"https://book.qq.com/",
		"https://book.qq.com/book-rank",
		"https://book.qq.com/book-detail/0",
		"https://book.qq.com/book-detail/abc",
		"https://book.qq.com/book-read/59745972/0",
		"https://ubook.qq.com/5/intro.html?bid=0",
		"https://example.com/book-detail/59745972",
		"https://user:pass@book.qq.com/book-detail/59745972",
		"https://book.qq.com:443/book-detail/59745972",
	}
	for _, raw := range invalid {
		if _, err := ParseURL(raw); err == nil {
			t.Fatalf("应拒绝非法链接 %q", raw)
		}
	}
}

func TestCoverURLAndWhitelist(t *testing.T) {
	if got := defaultCoverURL("59745972"); got != "https://wfqqreader-1252317822.image.myqcloud.com/cover/972/59745972/t5_59745972.jpg" {
		t.Fatalf("defaultCoverURL(59745972) = %q", got)
	}
	if got := defaultCoverURL("42"); got != "https://wfqqreader-1252317822.image.myqcloud.com/cover/042/42/t5_42.jpg" {
		t.Fatalf("defaultCoverURL(42) = %q", got)
	}
	if got := NormalizeCover("https://example.invalid/cover.jpg"); got != "" {
		t.Fatalf("不应接受非官方封面域: %q", got)
	}
}

func TestExtractAndChapterBodyParsing(t *testing.T) {
	detailJSON := `{"code":0,"msg":"ok","data":{"bid":59745972,"title":"示例奇谭","author":"示例作者","intro":"第一行简介。\r\n第二行简介。","finished":0,"totalChapters":3,"cover":""}}`
	catalogJSON := `{"code":0,"msg":"ok","data":[
		{"cid":1,"chapterName":"封面页","free":1,"purchased":0},
		{"cid":2,"chapterName":"第1章 初入山谷","free":1,"purchased":0,"volumeName":"第一卷"},
		{"cid":3,"chapterName":"第2章 暗影重重","free":1,"purchased":0,"volumeName":"第一卷"},
		{"cid":4,"chapterName":"第3章 付费章节","free":0,"purchased":0,"volumeName":"第二卷"}
	]}`
	ch2PlainJSON := `{"code":0,"msg":"ok","data":{"loginStatus":0,"chapterTitle":"第1章 初入山谷","totalWords":42,"authStatus":1,"content":"第1章 初入山谷\r\n　　清晨薄雾漫过青石台阶。\r\n　　山谷深处传来清脆的铃声。","chapterVipFlag":0,"onlyMonthRead":false,"showGotoApp":0,"encrypt":false,"fontEncrypt":false}}`
	ch3HTMLJSON := `{"code":0,"msg":"ok","data":{"loginStatus":0,"chapterTitle":"第2章 暗影重重","totalWords":36,"authStatus":1,"content":"<p>第2章 暗影重重</p><p>　　夜幕降临，灯火渐次亮起。</p><p>　　风声穿过长廊。</p>","chapterVipFlag":0,"onlyMonthRead":false,"showGotoApp":0,"encrypt":false,"fontEncrypt":false}}`

	coverPNG := testPNGBytes(t)
	var readCalls atomic.Int32

	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Host == "book.qq.com" && req.URL.Path == "/api/book/detail":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}, "Content-Encoding": []string{"gzip"}},
				Body:       io.NopCloser(bytes.NewReader(gzipBytes(t, []byte(detailJSON)))),
				Request:    req,
			}, nil
		case req.URL.Host == "book.qq.com" && req.URL.Path == "/api/book/detail/chapters":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(catalogJSON)),
				Request:    req,
			}, nil
		case req.URL.Host == "book.qq.com" && req.URL.Path == "/api/book/read":
			readCalls.Add(1)
			body := ch2PlainJSON
			if req.URL.Query().Get("cid") == "3" {
				body = ch3HTMLJSON
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		case req.URL.Host == "wfqqreader-1252317822.image.myqcloud.com":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/png"}},
				Body:       io.NopCloser(bytes.NewReader(coverPNG)),
				Request:    req,
			}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
	})

	ext := New()
	ext.minInterval = 0
	ext.client.Transport = rt
	ext.coverClient.Transport = rt

	info, err := ext.Extract(t.Context(), "https://book.qq.com/book-read/59745972/2", extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("Extract 失败: %v", err)
	}
	if info.SiteID != SiteID || info.ID != "59745972" || info.Title != "示例奇谭" || info.Author != "示例作者" {
		t.Fatalf("基础信息异常: %+v", info)
	}
	book := info.BookSource
	if book == nil || book.Status != "连载中" || book.Description != "第一行简介。\n第二行简介。" {
		t.Fatalf("元数据异常: %+v", book)
	}
	if !strings.HasPrefix(book.CoverPreview, "data:image/png;base64,") {
		t.Fatalf("未生成封面预览: %q", book.CoverPreview)
	}
	// 封面页占位符应被跳过，保留 3 章真实目录
	if len(book.Chapters) != 3 {
		t.Fatalf("章节总数应为 3，实际 %d", len(book.Chapters))
	}
	if book.Chapters[0].Locked || book.Chapters[0].AccessStatus != extractor.ChapterAccessAvailable || book.Chapters[0].Volume != "第一卷" {
		t.Fatalf("第 1 章应为免费可归档: %+v", book.Chapters[0])
	}
	if !book.Chapters[2].Locked || book.Chapters[2].AccessStatus != extractor.ChapterAccessLocked {
		t.Fatalf("第 3 章应标为付费锁定: %+v", book.Chapters[2])
	}

	adapter := ext.BookChapterAdapter(book.ID)
	// 纯文本换行正文解析 + 去重首行章节标题
	node1, err := adapter.Body(t.Context(), book.Chapters[0], nil)
	if err != nil {
		t.Fatalf("纯文本章节读取失败: %v", err)
	}
	var buf1 bytes.Buffer
	_ = html.Render(&buf1, node1)
	if strings.Contains(buf1.String(), "第1章 初入山谷") || !strings.Contains(buf1.String(), "清晨薄雾漫过青石台阶。") {
		t.Fatalf("纯文本正文清理异常: %s", buf1.String())
	}

	// HTML 段落正文解析 + 去重首行章节标题
	node2, err := adapter.Body(t.Context(), book.Chapters[1], nil)
	if err != nil {
		t.Fatalf("HTML 章节读取失败: %v", err)
	}
	var buf2 bytes.Buffer
	_ = html.Render(&buf2, node2)
	if strings.Contains(buf2.String(), "第2章 暗影重重") || !strings.Contains(buf2.String(), "夜幕降临，灯火渐次亮起。") {
		t.Fatalf("HTML 正文清理异常: %s", buf2.String())
	}

	// 付费章在发请求前直接拒绝
	before := readCalls.Load()
	if _, err := adapter.Body(t.Context(), book.Chapters[2], nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("付费章应返回 ErrAPIDenied，实际 %v", err)
	}
	if readCalls.Load() != before {
		t.Fatalf("付费章不应触发网络请求")
	}
}

func TestRejectVIPTrialEncryptedRiskAndMissingBook(t *testing.T) {
	cases := []struct {
		name string
		body string
		want error
	}{
		{
			name: "VIP试读截断",
			body: `{"code":0,"msg":"ok","data":{"authStatus":0,"chapterVipFlag":1,"totalWords":3131,"content":"只有两百字试读片段..."}}`,
			want: extractor.ErrAPIDenied,
		},
		{
			name: "仅会员可读",
			body: `{"code":0,"msg":"ok","data":{"authStatus":1,"chapterVipFlag":0,"onlyMonthRead":true,"totalWords":50,"content":"会员专享正文"}}`,
			want: extractor.ErrAPIDenied,
		},
		{
			name: "仅App可读",
			body: `{"code":0,"msg":"ok","data":{"authStatus":1,"chapterVipFlag":0,"showGotoApp":1,"totalWords":50,"content":"请前往App阅读"}}`,
			want: extractor.ErrAPIDenied,
		},
		{
			name: "正文加密",
			body: `{"code":0,"msg":"ok","data":{"authStatus":1,"chapterVipFlag":0,"encrypt":true,"totalWords":50,"content":"ciphertext"}}`,
			want: extractor.ErrContentProtected,
		},
		{
			name: "字体加密",
			body: `{"code":0,"msg":"ok","data":{"authStatus":1,"chapterVipFlag":0,"fontEncrypt":true,"totalWords":50,"content":"garbled"}}`,
			want: extractor.ErrContentProtected,
		},
		{
			name: "上架后免费但受加密与字体保护的章节",
			body: `{"code":0,"msg":"ok","data":{"authStatus":1,"chapterPrice":0,"chapterVipFlag":1,"encrypt":true,"fontEncrypt":true,"fontResponse":{"css":".p{order:1}","randomFont":"AAA"},"totalWords":120,"content":"r3PRNcEIIV=="}}`,
			want: extractor.ErrContentProtected,
		},
		{
			name: "风控校验",
			body: `{"code":0,"msg":"ok","data":{"authStatus":1,"chapterVipFlag":0,"checkRisk":{"need":true},"totalWords":50,"content":"正文"}}`,
			want: extractor.ErrAPIDenied,
		},
		{
			name: "字数严重不足疑似试读",
			body: `{"code":0,"msg":"ok","data":{"authStatus":1,"chapterVipFlag":0,"totalWords":3000,"content":"只有短短二十个字的截断内容。"}}`,
			want: extractor.ErrAPIDenied,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ext := New()
			ext.minInterval = 0
			ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(tc.body)),
					Request:    req,
				}, nil
			})
			_, err := ext.BodyForBook(t.Context(), "59745972", extractor.BookSourceChapter{
				ID:           "1",
				AccessStatus: extractor.ChapterAccessAvailable,
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("期望 %v，实际 %v", tc.want, err)
			}
		})
	}

	// 不存在的作品（QQ 阅读返回 HTTP 200 code=0 title=""）
	ext := New()
	ext.minInterval = 0
	ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"code":0,"data":{"bid":10000000000,"title":"","totalChapters":0}}`)),
			Request:    req,
		}, nil
	})
	if _, err := ext.InspectBook(t.Context(), "999999999999"); !errors.Is(err, extractor.ErrResourceExpired) {
		t.Fatalf("不存在作品应返回 ErrResourceExpired，实际 %v", err)
	}
}

func TestRetryAfterHandling(t *testing.T) {
	var calls atomic.Int32
	ext := New()
	ext.minInterval = 0
	ext.maxWaitDelay = 2 * time.Second
	ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Retry-After": []string{"40"}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	})
	ch := extractor.BookSourceChapter{ID: "1", AccessStatus: extractor.ChapterAccessAvailable}
	_, err := ext.BodyForBook(t.Context(), "59745972", ch)
	var rl *extractor.RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter != 40*time.Second {
		t.Fatalf("期望 40s RateLimitError，实际 %v", err)
	}
	_, err = ext.BodyForBook(t.Context(), "59745972", ch)
	if !errors.As(err, &rl) || calls.Load() != 1 {
		t.Fatalf("长冷却期不应提前发请求，err=%v calls=%d", err, calls.Load())
	}

	// 短冷却等待期间可被取消打断
	ext2 := New()
	ext2.minInterval = 0
	ext2.maxWaitDelay = 10 * time.Second
	ext2.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     http.Header{"Retry-After": []string{"5"}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	})
	_, _ = ext2.BodyForBook(t.Context(), "59745972", ch)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := ext2.BodyForBook(ctx, "59745972", ch); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("冷却等待期间取消应返回 DeadlineExceeded，实际 %v", err)
	}
}

func TestAcceptHarmlessDefaultProtectionFields(t *testing.T) {
	body := `{"code":0,"msg":"ok","data":{
		"authStatus":1,
		"chapterPrice":0,
		"chapterVipFlag":0,
		"encrypt":false,
		"fontEncrypt":false,
		"fontResponse":{},
		"checkRisk":false,
		"userCheckRisk":"",
		"onlyMonthRead":false,
		"showGotoApp":0,
		"totalWords":28,
		"chapterTitle":"第1章 测试",
		"content":"第1章 测试\n风起云涌，长夜将明。\n远处灯塔微微亮起。"
	}}`
	ext := New()
	ext.minInterval = 0
	ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})
	node, err := ext.BodyForBook(t.Context(), "59745972", extractor.BookSourceChapter{
		ID:           "1",
		Title:        "第1章 测试",
		AccessStatus: extractor.ChapterAccessAvailable,
	})
	if err != nil {
		t.Fatalf("空对象/false/空串等无害默认值不应误判拦截: %v", err)
	}
	var buf bytes.Buffer
	_ = html.Render(&buf, node)
	if !strings.Contains(buf.String(), "风起云涌，长夜将明。") {
		t.Fatalf("正文解析异常: %s", buf.String())
	}
}

package qidian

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
			img.Set(x, y, color.RGBA{R: 180, G: 30, B: 30, A: 255})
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
		{"https://www.qidian.com/book/1010868264/", "1010868264", "", "https://www.qidian.com/book/1010868264/"},
		{"http://qidian.com/book/1010868264?from=share#top", "1010868264", "", "https://www.qidian.com/book/1010868264/"},
		{"https://m.qidian.com/book/1010868264/", "1010868264", "", "https://www.qidian.com/book/1010868264/"},
		{"https://m.qidian.com/book/1010868264/catalog/", "1010868264", "", "https://www.qidian.com/book/1010868264/"},
		{"https://book.qidian.com/info/1010868264/", "1010868264", "", "https://www.qidian.com/book/1010868264/"},
		{"https://www.qidian.com/chapter/1010868264/405976997/", "1010868264", "405976997", "https://www.qidian.com/chapter/1010868264/405976997/"},
		{"https://m.qidian.com/chapter/1010868264/405976997/", "1010868264", "405976997", "https://www.qidian.com/chapter/1010868264/405976997/"},
		{"https://vipreader.qidian.com/chapter/1010868264/414074529/", "1010868264", "414074529", "https://www.qidian.com/chapter/1010868264/414074529/"},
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
		"https://www.qidian.com/",
		"https://www.qidian.com/rank/",
		"https://www.qidian.com/book/0/",
		"https://www.qidian.com/book/abc/",
		"https://www.qidian.com/chapter/1010868264/0/",
		"https://read.qidian.com/chapter/abc/def/",
		"https://example.com/book/1010868264/",
		"https://user:pass@www.qidian.com/book/1010868264/",
		"https://www.qidian.com:443/book/1010868264/",
	}
	for _, raw := range invalid {
		if _, err := ParseURL(raw); err == nil {
			t.Fatalf("应拒绝非法链接 %q", raw)
		}
	}
}

func TestNormalizeCover(t *testing.T) {
	if got := NormalizeCover("//bookcover.yuewen.com/qdbimg/349573/1010868264/180"); got != "https://bookcover.yuewen.com/qdbimg/349573/1010868264/600" {
		t.Fatalf("封面高清规整结果 = %q", got)
	}
	if got := NormalizeCover("https://example.invalid/cover.jpg"); got != "" {
		t.Fatalf("不应接受非官方封面域: %q", got)
	}
}

func TestExtractAndChapterBodyClassification(t *testing.T) {
	bookHTML := `<!doctype html><html><head>
		<meta property="og:image" content="//bookcover.yuewen.com/qdbimg/349573/10086/180"/>
	</head><body>
		<script id="vite-plugin-ssr_pageContext" type="application/json">{
			"pageContext": {
				"pageProps": {
					"pageData": {
						"bookInfo": {
							"bookId": 10086,
							"bookName": "雾都纪事",
							"authorName": "示例作者",
							"bookStatus": "完本",
							"actionStatus": "已经完本",
							"desc": "　　第一段简介。<br>　　第二段简介。"
						}
					}
				}
			}
		}</script>
	</body></html>`

	catalogHTML := `<!doctype html><html><body>
		<script id="vite-plugin-ssr_pageContext" type="application/json">{
			"pageContext": {
				"pageProps": {
					"pageData": {
						"bookId": 10086,
						"vs": [
							{
								"vN": "第一卷 序幕",
								"vS": 0,
								"cs": [
									{"id": 1001, "cN": "第一章 启程", "sS": 1, "cnt": 120},
									{"id": 1002, "cN": "第二章 迷雾", "sS": 0, "cnt": 2500}
								]
							},
							{
								"vN": "第二卷 付费篇",
								"vS": 1,
								"cs": [
									{"id": 2001, "cN": "第三章 钟楼", "sS": 0, "cnt": 3100}
								]
							}
						]
					}
				}
			}
		}</script>
	</body></html>`

	ch1HTML := `<!doctype html><html><body>
		<script id="vite-plugin-ssr_pageContext" type="application/json">{
			"pageContext": {
				"pageProps": {
					"pageData": {
						"chapterInfo": {
							"chapterId": 1001,
							"chapterName": "第一章 启程",
							"vipStatus": 0,
							"isBuy": 0,
							"limitFree": 0,
							"cES": 0,
							"fEnS": 0,
							"wordsCount": 42,
							"content": "<p>　　清晨薄雾散尽，列车缓缓驶出站台。<p>　　窗外钟楼敲响了七点钟声。",
							"authorSay": "新书开篇，欢迎收藏！<br>明天继续更新。"
						}
					}
				}
			}
		}</script>
	</body></html>`

	coverPNG := testPNGBytes(t)
	var chCalls atomic.Int32

	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Host == "m.qidian.com" && req.URL.Path == "/book/10086/":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}, "Content-Encoding": []string{"gzip"}},
				Body:       io.NopCloser(bytes.NewReader(gzipBytes(t, []byte(bookHTML)))),
				Request:    req,
			}, nil
		case req.URL.Host == "m.qidian.com" && req.URL.Path == "/book/10086/catalog/":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(catalogHTML)),
				Request:    req,
			}, nil
		case req.URL.Host == "m.qidian.com" && req.URL.Path == "/chapter/10086/1001/":
			chCalls.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(ch1HTML)),
				Request:    req,
			}, nil
		case req.URL.Host == "bookcover.yuewen.com":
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

	info, err := ext.Extract(t.Context(), "https://www.qidian.com/book/10086/", extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("Extract 失败: %v", err)
	}
	if info.SiteID != SiteID || info.ID != "10086" || info.Title != "雾都纪事" || info.Author != "示例作者" {
		t.Fatalf("基础信息异常: %+v", info)
	}
	book := info.BookSource
	if book == nil || book.Status != "已完结" || book.Description != "第一段简介。\n第二段简介。" {
		t.Fatalf("作品元数据异常: %+v", book)
	}
	if !strings.HasPrefix(book.CoverPreview, "data:image/png;base64,") {
		t.Fatalf("封面预览未生成: %q", book.CoverPreview)
	}
	if len(book.Chapters) != 3 {
		t.Fatalf("章节总数应为 3，实际 %d", len(book.Chapters))
	}
	if book.Chapters[0].Locked || book.Chapters[0].AccessStatus != extractor.ChapterAccessAvailable || book.Chapters[0].Volume != "第一卷 序幕" {
		t.Fatalf("第 1 章应为可归档免费章: %+v", book.Chapters[0])
	}
	if !book.Chapters[1].Locked || book.Chapters[1].AccessStatus != extractor.ChapterAccessLocked {
		t.Fatalf("第 2 章（sS=0）应标记为 VIP 锁定: %+v", book.Chapters[1])
	}
	if !book.Chapters[2].Locked || book.Chapters[2].AccessStatus != extractor.ChapterAccessLocked || book.Chapters[2].Volume != "第二卷 付费篇" {
		t.Fatalf("第 3 章（vS=1）应标记为 VIP 锁定: %+v", book.Chapters[2])
	}

	adapter := ext.BookChapterAdapter("10086")
	node, err := adapter.Body(t.Context(), book.Chapters[0], nil)
	if err != nil {
		t.Fatalf("公开免费章读取失败: %v", err)
	}
	var rendered bytes.Buffer
	_ = html.Render(&rendered, node)
	out := rendered.String()
	if !strings.Contains(out, "清晨薄雾散尽，列车缓缓驶出站台。") || !strings.Contains(out, "窗外钟楼敲响了七点钟声。") {
		t.Fatalf("正文段落解析不完整: %s", out)
	}
	if !strings.Contains(out, "作者说：") || !strings.Contains(out, "新书开篇，欢迎收藏！") {
		t.Fatalf("作者说未正确保留: %s", out)
	}
	if chCalls.Load() != 1 {
		t.Fatalf("期望章节请求 1 次，实际 %d", chCalls.Load())
	}

	// VIP 章节在发请求前即应直接拒绝。
	if _, err := adapter.Body(t.Context(), book.Chapters[2], nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("VIP 章节应返回 ErrAPIDenied，实际 %v", err)
	}
	if chCalls.Load() != 1 {
		t.Fatalf("VIP 章节不应触发网络请求，实际请求次数 %d", chCalls.Load())
	}
}

func TestRejectVIPTrialEncryptedAndAntiBotResponses(t *testing.T) {
	makeChapterHTML := func(ciJSON string) string {
		return `<html><body><script id="vite-plugin-ssr_pageContext">` +
			`{"pageContext":{"pageProps":{"pageData":{"chapterInfo":` + ciJSON + `}}}}` +
			`</script></body></html>`
	}

	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{
			name:   "VIP试读截断拒绝保存",
			status: http.StatusOK,
			body:   makeChapterHTML(`{"chapterId":1001,"vipStatus":1,"isBuy":0,"limitFree":0,"cES":0,"fEnS":0,"wordsCount":3200,"content":"<p>　　截断试读开头..."}`),
			want:   extractor.ErrAPIDenied,
		},
		{
			name:   "内容加密章节拒绝保存",
			status: http.StatusOK,
			body:   makeChapterHTML(`{"chapterId":1001,"vipStatus":0,"isBuy":0,"cES":2,"fEnS":0,"wordsCount":2000,"content":"encrypted-blob"}`),
			want:   extractor.ErrAPIDenied,
		},
		{
			name:   "字体加密章节拒绝保存",
			status: http.StatusOK,
			body:   makeChapterHTML(`{"chapterId":1001,"vipStatus":0,"isBuy":0,"cES":0,"fEnS":1,"wordsCount":2000,"content":"<p>乱码字符"}`),
			want:   extractor.ErrAPIDenied,
		},
		{
			name:   "字数严重不足疑似试读片段",
			status: http.StatusOK,
			body:   makeChapterHTML(`{"chapterId":1001,"vipStatus":0,"isBuy":0,"cES":0,"fEnS":0,"wordsCount":3000,"content":"<p>　　只有短短二十几个字的片段。"}`),
			want:   extractor.ErrAPIDenied,
		},
		{
			name:   "HTTP202站点风控验证直接终止",
			status: http.StatusAccepted,
			body:   `<html><script>var buid="ffff";</script></html>`,
			want:   extractor.ErrAPIDenied,
		},
		{
			name:   "HTTP404作品或章节不存在",
			status: http.StatusNotFound,
			body:   `<html>not found</html>`,
			want:   extractor.ErrResourceExpired,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ext := New()
			ext.minInterval = 0
			ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: tc.status,
					Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
					Body:       io.NopCloser(strings.NewReader(tc.body)),
					Request:    req,
				}, nil
			})
			_, err := ext.BodyForBook(t.Context(), "10086", extractor.BookSourceChapter{
				ID:           "1001",
				Title:        "测试章",
				AccessStatus: extractor.ChapterAccessAvailable,
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("期望错误 %v，实际 %v", tc.want, err)
			}
		})
	}
}

func TestRetryAfterHandling(t *testing.T) {
	okHTML := `<html><body><script id="vite-plugin-ssr_pageContext">{"pageContext":{"pageProps":{"pageData":{"chapterInfo":{"chapterId":1001,"vipStatus":0,"isBuy":0,"cES":0,"fEnS":0,"wordsCount":20,"content":"<p>　　正常公开章节完整正文内容。"}}}}}</script></body></html>`

	t.Run("长冷却不提前请求", func(t *testing.T) {
		var calls atomic.Int32
		ext := New()
		ext.minInterval = 0
		ext.maxWaitDelay = 2 * time.Second
		ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": []string{"45"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		})
		ch := extractor.BookSourceChapter{ID: "1001", AccessStatus: extractor.ChapterAccessAvailable}
		_, err := ext.BodyForBook(t.Context(), "10086", ch)
		var rl *extractor.RateLimitError
		if !errors.As(err, &rl) || rl.RetryAfter != 45*time.Second {
			t.Fatalf("期望 45s RateLimitError，实际 %v", err)
		}
		_, err = ext.BodyForBook(t.Context(), "10086", ch)
		if !errors.As(err, &rl) || calls.Load() != 1 {
			t.Fatalf("长冷却期不应提前发请求，err=%v calls=%d", err, calls.Load())
		}
	})

	t.Run("短Retry-After冷却后恢复并支持取消", func(t *testing.T) {
		var calls atomic.Int32
		var t1, t2 time.Time
		ext := New()
		ext.minInterval = 0
		ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				t1 = time.Now()
				return &http.Response{
					StatusCode: http.StatusServiceUnavailable,
					Header:     http.Header{"Retry-After": []string{"1"}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			}
			t2 = time.Now()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(okHTML)),
				Request:    req,
			}, nil
		})
		ch := extractor.BookSourceChapter{ID: "1001", AccessStatus: extractor.ChapterAccessAvailable}
		_, err := ext.BodyForBook(t.Context(), "10086", ch)
		var rl *extractor.RateLimitError
		if !errors.As(err, &rl) {
			t.Fatalf("期望 RateLimitError，实际 %v", err)
		}
		// 先测试等待期间取消
		cancelCtx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if _, err := ext.BodyForBook(cancelCtx, "10086", ch); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("等待期间取消应返回 DeadlineExceeded，实际 %v", err)
		}
		// 冷却后正常成功
		if _, err := ext.BodyForBook(t.Context(), "10086", ch); err != nil {
			t.Fatalf("冷却后应成功: %v", err)
		}
		if t2.Sub(t1) < 900*time.Millisecond {
			t.Fatalf("冷却期未满足 1s: %v", t2.Sub(t1))
		}
	})
}

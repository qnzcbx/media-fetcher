package jjwxc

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
	"golang.org/x/text/encoding/simplifiedchinese"

	"media-fetcher/core/extractor"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func encodeGB18030(t *testing.T, s string) []byte {
	t.Helper()
	b, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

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
	img := image.NewRGBA(image.Rect(0, 0, 12, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 12; x++ {
			img.Set(x, y, color.RGBA{R: 20, G: 150, B: 90, A: 255})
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
		{"https://www.jjwxc.net/onebook.php?novelid=123456", "123456", "", "https://www.jjwxc.net/onebook.php?novelid=123456"},
		{"http://jjwxc.net/onebook.php?novelid=123456&extra=1#top", "123456", "", "https://www.jjwxc.net/onebook.php?novelid=123456"},
		{"https://www.jjwxc.net/onebook.php?novelid=123456&chapterid=7", "123456", "7", "https://www.jjwxc.net/onebook.php?novelid=123456&chapterid=7"},
		{"https://m.jjwxc.net/book2/123456?more=0&whole=1", "123456", "", "https://www.jjwxc.net/onebook.php?novelid=123456"},
		{"https://m.jjwxc.net/book2/123456/9/", "123456", "9", "https://www.jjwxc.net/onebook.php?novelid=123456&chapterid=9"},
		{"https://wap.jjwxc.net/book2/987654/2", "987654", "2", "https://www.jjwxc.net/onebook.php?novelid=987654&chapterid=2"},
	}
	for _, tc := range valid {
		got, err := ParseURL(tc.raw)
		if err != nil {
			t.Fatalf("ParseURL(%q) failed: %v", tc.raw, err)
		}
		if got.BookID != tc.bookID || got.ChapterID != tc.chapterID || got.Canonical != tc.canonical {
			t.Fatalf("ParseURL(%q) = %+v, want book=%s ch=%s canon=%s", tc.raw, got, tc.bookID, tc.chapterID, tc.canonical)
		}
		if CleanSource(tc.raw) != tc.canonical {
			t.Fatalf("CleanSource(%q) = %q, want %q", tc.raw, CleanSource(tc.raw), tc.canonical)
		}
	}

	invalid := []string{
		"https://www.jjwxc.net/",
		"https://my.jjwxc.net/onebook_vip.php?novelid=123&chapterid=25",
		"https://www.jjwxc.net/onebook.php?novelid=0",
		"https://www.jjwxc.net/onebook.php?novelid=abc",
		"https://www.jjwxc.net/onebook.php?novelid=123&chapterid=0",
		"https://m.jjwxc.net/vip/123/25",
		"https://evil.example/onebook.php?novelid=123",
		"https://user:pass@www.jjwxc.net/onebook.php?novelid=123",
	}
	for _, raw := range invalid {
		if _, err := ParseURL(raw); err == nil {
			t.Fatalf("ParseURL(%q) 应当拒绝", raw)
		}
		if CleanSource(raw) != "" {
			t.Fatalf("CleanSource(%q) 应当返回空", raw)
		}
	}
}

func TestExtractGB18030GzipCatalogClassificationAndBody(t *testing.T) {
	bookHTML := `<!doctype html><html><head><meta http-equiv="Content-Type" content="text/html; charset=gb18030" /></head><body>
		<img class="noveldefaultimage" itemprop="image" src="https://i9-static.jjwxc.net/novelimage.php?novelid=10086&coverid=2" />
		<span itemprop="updataStatus"><font color="red">完结</font></span>
		<div id="novelintro">这是第一行文案。<br>这是第二行文案。</div>
		<table id="oneboolt"><tbody>
			<tr><td colspan="6"><h1 itemprop="name"><span itemprop="articleSection">山海茶馆</span></h1><h2><a href="/oneauthor.php?authorid=1"><span itemprop="author">测试笔名</span></a></h2></td></tr>
			<tr bgcolor="#eefaee"><td colspan="6"><b class="volumnfont">第一卷 · 初见</b></td></tr>
			<tr itemprop="chapter"><td>1</td><td><a href="http://www.jjwxc.net/onebook.php?novelid=10086&chapterid=1">开张大吉</a></td></tr>
			<tr itemprop="chapter"><td>2</td><td>[锁]</td></tr>
			<tr bgcolor="#eefaee"><td colspan="6"><b class="volumnfont">第二卷 · 入V</b></td></tr>
			<tr itemprop="chapter"><td>3</td><td><a onclick="vip()" rel="http://my.jjwxc.net/onebook_vip.php?novelid=10086&chapterid=3">风云再起</a><font color="red">[VIP]</font></td></tr>
			<tr itemprop="chapter"><td>4</td><td><span>神秘章节</span></td></tr>
		</tbody></table>
	</body></html>`

	ch1HTML := `<!doctype html><html><head><meta http-equiv="Content-Type" content="text/html; charset=gb18030" /></head><body>
		<div class="novelbody"><div class="noveltext">
			<div style="text-align:center"><span class="favorite_novel">[添加书签]</span></div>
			<div id="paragraph_comment_content">
				<br>　　清晨薄雾散尽，茶馆木门吱呀一声推开。<br><br>
				　　桌案上摆着刚沏好的龙井，香气扑鼻。@无限好文，尽在晋江文学城<br><br>
				<span id="message" style="display:none">请稍候</span>
			</div>
			<div id="note_danmu_wrapper">
				<script id="note_str" type="text/html">感谢大家支持！<br>明天继续更新。</script>
			</div>
		</div></div>
	</body></html>`

	coverPNG := testPNGBytes(t)
	var chCalls atomic.Int32

	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Host == "www.jjwxc.net" && req.URL.Path == "/onebook.php" && req.URL.Query().Get("chapterid") == "":
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/html"}, "Content-Encoding": []string{"gzip"}},
				Body:       io.NopCloser(bytes.NewReader(gzipBytes(t, encodeGB18030(t, bookHTML)))),
				Request:    req,
			}, nil
		case req.URL.Host == "www.jjwxc.net" && req.URL.Path == "/onebook.php" && req.URL.Query().Get("chapterid") == "1":
			chCalls.Add(1)
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/html"}, "Content-Encoding": []string{"gzip"}},
				Body:       io.NopCloser(bytes.NewReader(gzipBytes(t, encodeGB18030(t, ch1HTML)))),
				Request:    req,
			}, nil
		case req.URL.Host == "i9-static.jjwxc.net":
			// 刻意复现实测现象：响应头宣称 image/jpeg，但实际字节是 PNG。
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
				Body:       io.NopCloser(bytes.NewReader(coverPNG)),
				Request:    req,
			}, nil
		}
		return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})

	ext := New()
	ext.minInterval = 0
	ext.client.Transport = rt
	ext.coverClient.Transport = rt

	// 支持移动端章节链接自动归一到所属作品。
	info, err := ext.Extract(t.Context(), "https://m.jjwxc.net/book2/10086/1", extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("Extract 失败: %v", err)
	}
	if info.SiteID != SiteID || info.ID != "10086" || info.Title != "山海茶馆" || info.Author != "测试笔名" {
		t.Fatalf("作品元数据异常: %+v", info)
	}
	book := info.BookSource
	if book == nil || book.Status != "完结" || !strings.Contains(book.Description, "第一行文案") || !strings.HasPrefix(book.CoverPreview, "data:image/png;base64,") {
		t.Fatalf("书目扩展字段或真实 PNG MIME 识别异常: %+v", book)
	}
	if len(book.Chapters) != 4 {
		t.Fatalf("章节数量异常: got %d", len(book.Chapters))
	}
	// 1: 免费可用；2: 锁章；3: VIP；4: 未知状态
	if book.Chapters[0].Locked || book.Chapters[0].AccessStatus != extractor.ChapterAccessAvailable || book.Chapters[0].Volume != "第一卷 · 初见" || book.Chapters[0].ID != "1" {
		t.Fatalf("第 1 章状态异常: %+v", book.Chapters[0])
	}
	if !book.Chapters[1].Locked || book.Chapters[1].AccessStatus != extractor.ChapterAccessLocked {
		t.Fatalf("第 2 章锁章分类异常: %+v", book.Chapters[1])
	}
	if !book.Chapters[2].Locked || book.Chapters[2].AccessStatus != extractor.ChapterAccessLocked || book.Chapters[2].Volume != "第二卷 · 入V" {
		t.Fatalf("第 3 章 VIP 分类异常: %+v", book.Chapters[2])
	}
	if !book.Chapters[3].Locked || book.Chapters[3].AccessStatus != extractor.ChapterAccessUnknown {
		t.Fatalf("第 4 章未知状态分类异常: %+v", book.Chapters[3])
	}

	// VIP 与锁章必须在发请求前直接拒绝，不触发网络请求。
	adapter := ext.BookChapterAdapter("10086")
	if _, err := adapter.Body(t.Context(), book.Chapters[1], nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("锁章应直接拒绝: %v", err)
	}
	if _, err := adapter.Body(t.Context(), book.Chapters[2], nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("VIP 章应直接拒绝: %v", err)
	}
	if _, err := adapter.Body(t.Context(), book.Chapters[3], nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("未知状态章应直接拒绝: %v", err)
	}
	if chCalls.Load() != 0 {
		t.Fatalf("受限章节拒绝前不应发出网络请求，实际 %d", chCalls.Load())
	}

	// 公开免费章正常提取正文 + 清理水印/占位符 + 保留作者有话说。
	node, err := adapter.Body(t.Context(), book.Chapters[0], nil)
	if err != nil {
		t.Fatalf("公开章正文提取失败: %v", err)
	}
	var rendered bytes.Buffer
	if err := html.Render(&rendered, node); err != nil {
		t.Fatal(err)
	}
	out := rendered.String()
	if !strings.Contains(out, "清晨薄雾散尽") || !strings.Contains(out, "桌案上摆着刚沏好的龙井") {
		t.Fatalf("正文缺失: %s", out)
	}
	if strings.Contains(out, "@无限好文") || strings.Contains(out, "请稍候") || strings.Contains(out, "添加书签") {
		t.Fatalf("正文残留水印或占位符: %s", out)
	}
	if !strings.Contains(out, "作者有话说") || !strings.Contains(out, "明天继续更新") {
		t.Fatalf("作者有话说未保留: %s", out)
	}
}

func TestRejectLockedNotFoundAndVIPRedirectPages(t *testing.T) {
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Query().Get("novelid") {
		case "999999":
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(`<html><body>该文不存在或者已经删除</body></html>`)),
				Request:    req,
			}, nil
		case "10086":
			if req.URL.Query().Get("chapterid") == "35" {
				return &http.Response{
					StatusCode: 200,
					Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
					Body:       io.NopCloser(strings.NewReader(`<html><body>相关内容因出版、修改等原因而被作者或网站管理员锁定或删除</body></html>`)),
					Request:    req,
				}, nil
			}
			if req.URL.Query().Get("chapterid") == "26" {
				return &http.Response{
					StatusCode: 302,
					Header:     http.Header{"Location": []string{"http://my.jjwxc.net/onebook_vip.php?novelid=10086&chapterid=26"}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			}
		}
		return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})

	ext := New()
	ext.minInterval = 0
	ext.client.Transport = rt

	if _, err := ext.InspectBook(t.Context(), "999999"); !errors.Is(err, extractor.ErrResourceExpired) {
		t.Fatalf("不存在作品应返回 ErrResourceExpired，实际 %v", err)
	}
	if _, err := ext.BodyForBook(t.Context(), "10086", extractor.BookSourceChapter{ID: "35", AccessStatus: extractor.ChapterAccessAvailable}); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("运行期发现锁章页应返回 ErrAPIDenied，实际 %v", err)
	}
	if _, err := ext.BodyForBook(t.Context(), "10086", extractor.BookSourceChapter{ID: "26", AccessStatus: extractor.ChapterAccessAvailable}); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("重定向至 onebook_vip.php 应返回 ErrAPIDenied，实际 %v", err)
	}
}

func TestRetryAfterHandling(t *testing.T) {
	okHTML := `<html><head><title>测试</title></head><body><div class="novelbody"><div class="noveltext"><div style="clear:both;"></div>这是完整正文第一段，内容充实可读。<br/><br/>第二段正文继续展开。</div></div></body></html>`

	t.Run("秒数Retry-After与冷却后恢复", func(t *testing.T) {
		var calls atomic.Int32
		var firstAt, secondAt time.Time
		ext := New()
		ext.minInterval = 0
		ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			n := calls.Add(1)
			if n == 1 {
				firstAt = time.Now()
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Retry-After": []string{"1"}},
					Body:       io.NopCloser(strings.NewReader("rate limited")),
					Request:    req,
				}, nil
			}
			secondAt = time.Now()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(okHTML)),
				Request:    req,
			}, nil
		})

		ch := extractor.BookSourceChapter{ID: "1", Title: "第一章", AccessStatus: extractor.ChapterAccessAvailable}
		_, err := ext.BodyForBook(t.Context(), "10086", ch)
		var rl *extractor.RateLimitError
		if !errors.As(err, &rl) || rl.StatusCode != http.StatusTooManyRequests || rl.RetryAfter != time.Second {
			t.Fatalf("429 应返回携带 1s RetryAfter 的 RateLimitError，实际 err=%v", err)
		}
		if _, err := ext.BodyForBook(t.Context(), "10086", ch); err != nil {
			t.Fatalf("冷却结束后第二次请求应恢复成功: %v", err)
		}
		if gap := secondAt.Sub(firstAt); gap < 900*time.Millisecond {
			t.Fatalf("下一次请求不得早于 Retry-After 冷却时间，实际间隔 %v", gap)
		}
	})

	t.Run("HTTP-date格式Retry-After", func(t *testing.T) {
		var calls atomic.Int32
		var firstAt, secondAt time.Time
		ext := New()
		ext.minInterval = 0
		ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			n := calls.Add(1)
			if n == 1 {
				firstAt = time.Now()
				target := time.Now().Add(1500 * time.Millisecond).UTC().Format(http.TimeFormat)
				return &http.Response{
					StatusCode: http.StatusServiceUnavailable,
					Header:     http.Header{"Retry-After": []string{target}},
					Body:       io.NopCloser(strings.NewReader("busy")),
					Request:    req,
				}, nil
			}
			secondAt = time.Now()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(okHTML)),
				Request:    req,
			}, nil
		})

		ch := extractor.BookSourceChapter{ID: "1", Title: "第一章", AccessStatus: extractor.ChapterAccessAvailable}
		_, err := ext.BodyForBook(t.Context(), "10086", ch)
		var rl *extractor.RateLimitError
		if !errors.As(err, &rl) || rl.StatusCode != http.StatusServiceUnavailable || rl.RetryAfter <= 0 {
			t.Fatalf("503+HTTP-date 应解析为正数冷却时长，实际 err=%v", err)
		}
		if _, err := ext.BodyForBook(t.Context(), "10086", ch); err != nil {
			t.Fatalf("HTTP-date 冷却后应恢复成功: %v", err)
		}
		if gap := secondAt.Sub(firstAt); gap < 400*time.Millisecond {
			t.Fatalf("HTTP-date 冷却期未生效，实际间隔 %v", gap)
		}
	})

	t.Run("非法Retry-After回退默认退避", func(t *testing.T) {
		ext := New()
		ext.minInterval = 0
		ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": []string{"not-a-date-or-seconds"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		})
		ch := extractor.BookSourceChapter{ID: "1", Title: "第一章", AccessStatus: extractor.ChapterAccessAvailable}
		_, err := ext.BodyForBook(t.Context(), "10086", ch)
		var rl *extractor.RateLimitError
		if !errors.As(err, &rl) || rl.RetryAfter != defaultRetryAfter {
			t.Fatalf("非法 Retry-After 应回退默认值 %v，实际 err=%v", defaultRetryAfter, err)
		}
	})

	t.Run("长冷却期直接返回可恢复限频错误且不提前发请求", func(t *testing.T) {
		var calls atomic.Int32
		ext := New()
		ext.minInterval = 0
		ext.maxWaitDelay = 2 * time.Second
		ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": []string{"60"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		})
		ch := extractor.BookSourceChapter{ID: "1", Title: "第一章", AccessStatus: extractor.ChapterAccessAvailable}
		_, err := ext.BodyForBook(t.Context(), "10086", ch)
		var rl *extractor.RateLimitError
		if !errors.As(err, &rl) || rl.RetryAfter != 60*time.Second {
			t.Fatalf("长 Retry-After 应保留 60s，实际 err=%v", err)
		}
		// 紧接着再次请求不得穿透冷却期发出网络请求。
		_, err = ext.BodyForBook(t.Context(), "10086", ch)
		if !errors.As(err, &rl) || !errors.Is(err, extractor.ErrNetworkFailed) {
			t.Fatalf("长冷却期内再次请求应立即返回可恢复限频错误，实际 err=%v", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("长冷却期内不应提前向服务端发请求，实际请求次数=%d", calls.Load())
		}
	})

	t.Run("等待冷却期间支持取消打断", func(t *testing.T) {
		var calls atomic.Int32
		ext := New()
		ext.minInterval = 0
		ext.maxWaitDelay = 10 * time.Second
		ext.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": []string{"5"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		})
		ch := extractor.BookSourceChapter{ID: "1", Title: "第一章", AccessStatus: extractor.ChapterAccessAvailable}
		_, _ = ext.BodyForBook(t.Context(), "10086", ch)

		ctx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := ext.BodyForBook(ctx, "10086", ch)
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			t.Fatalf("等待 Retry-After 时取消应返回上下文取消错误，实际 %v", err)
		}
		if elapsed > 1*time.Second {
			t.Fatalf("取消未能及时打断 Retry-After 等待，耗时 %v", elapsed)
		}
		if calls.Load() != 1 {
			t.Fatalf("取消后不应发起第二次请求，实际请求次数=%d", calls.Load())
		}
	})
}

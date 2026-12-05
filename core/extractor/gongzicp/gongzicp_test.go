package gongzicp

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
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

	"media-fetcher/core/extractor"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 41, G: 204, B: 204, A: 255})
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
		{"https://www.gongzicp.com/novel-273600.html", "273600", "", "https://www.gongzicp.com/novel-273600.html"},
		{"http://gongzicp.com/novel-273600.html?from=share#top", "273600", "", "https://www.gongzicp.com/novel-273600.html"},
		{"https://m.gongzicp.com/novel-273600.html", "273600", "", "https://www.gongzicp.com/novel-273600.html"},
		{"https://www.gongzicp.com/novel/index/id/273600", "273600", "", "https://www.gongzicp.com/novel-273600.html"},
		{"https://www.gongzicp.com/read-1896248.html", "", "1896248", "https://www.gongzicp.com/read-1896248.html"},
		{"https://m.gongzicp.com/read-1896248.html?v=1", "", "1896248", "https://www.gongzicp.com/read-1896248.html"},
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
		"https://www.gongzicp.com/",
		"https://www.gongzicp.com/home/indexType",
		"https://www.gongzicp.com/novel-0.html",
		"https://www.gongzicp.com/novel-abc.html",
		"https://www.gongzicp.com/read-0.html",
		"https://example.com/novel-273600.html",
		"https://user:pass@www.gongzicp.com/novel-273600.html",
		"https://www.gongzicp.com:443/novel-273600.html",
	}
	for _, raw := range invalid {
		if _, err := ParseURL(raw); err == nil {
			t.Fatalf("应拒绝非法链接 %q", raw)
		}
	}
}

func TestNormalizeCover(t *testing.T) {
	if got := NormalizeCover("//resourcecp-cdn.gongzicp.com/uploads/sample.png"); got != "https://resourcecp-cdn.gongzicp.com/uploads/sample.png" {
		t.Fatalf("官方封面规范化异常: %q", got)
	}
	if got := NormalizeCover("https://example.invalid/cover.jpg"); got != "" {
		t.Fatalf("不应接受非官方封面域名: %q", got)
	}
}

func TestExtractPartialSupportAndChapterReverseLookup(t *testing.T) {
	novelJSON := `{"code":200,"msg":"操作成功","data":{"novel_id":273600,"novel_name":"示例作品","novel_process":"完结","novel_cover":"https://resourcecp-cdn.gongzicp.com/uploads/cover.png","novel_info":"<p>第一段简介。</p><p></p><p>第二段简介。</p>","author_nickname":"示例作者"}}`
	listJSON := `{"code":200,"msg":"操作成功","data":{"list":[
		{"type":"volume","name":"正文"},
		{"type":"item","id":1001,"name":"第一章 免费公开","lock":false,"pay":false,"price":0,"chapter_status":1},
		{"type":"item","id":1002,"name":"第二章 付费","lock":false,"pay":true,"price":10,"chapter_status":1},
		{"type":"item","id":1003,"name":"第三章 锁定","lock":true,"pay":false,"price":0,"chapter_status":1}
	]}}`
	lookupJSON := `{"code":200,"msg":"操作成功","data":{"novelInfo":{"id":273600}},"check":2}`
	coverPNG := testPNGBytes(t)

	var bodyAPICalls atomic.Int32
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Host == "www.gongzicp.com" && req.URL.Path == "/webapi/novel/novelInfo":
			if req.URL.Query().Get("id") == "999999" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":4204,"msg":"作品不存在","data":[]}`)),
					Request:    req,
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(novelJSON)),
				Request:    req,
			}, nil
		case req.URL.Host == "www.gongzicp.com" && req.URL.Path == "/webapi/novel/chapterGetList":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(listJSON)),
				Request:    req,
			}, nil
		case req.URL.Host == "www.gongzicp.com" && req.URL.Path == "/webapi/novel/chapterGetInfo":
			bodyAPICalls.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(lookupJSON)),
				Request:    req,
			}, nil
		case req.URL.Host == "resourcecp-cdn.gongzicp.com":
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

	// 通过章节链接反查作品，即使响应含 check=2 也能准确解析作品书目与目录。
	info, err := ext.Extract(t.Context(), "https://m.gongzicp.com/read-1001.html", extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("Extract 失败: %v", err)
	}
	if info.SiteID != SiteID || info.ID != "273600" || info.Title != "示例作品" || info.Author != "示例作者" {
		t.Fatalf("基础信息异常: %+v", info)
	}
	book := info.BookSource
	if book == nil || book.Status != "已完结" || book.Description != "第一段简介。\n第二段简介。" {
		t.Fatalf("元数据异常: %+v", book)
	}
	if !strings.HasPrefix(book.CoverPreview, "data:image/png;base64,") {
		t.Fatalf("未生成封面预览: %q", book.CoverPreview)
	}
	if book.MatchWarning == "" || !strings.Contains(book.MatchWarning, "暂不支持直接归档") {
		t.Fatalf("缺少原站正文暂不可归档明确提示: %q", book.MatchWarning)
	}
	if len(book.Chapters) != 3 {
		t.Fatalf("章节总数应为 3，实际 %d", len(book.Chapters))
	}
	if !book.Chapters[0].Locked || book.Chapters[0].AccessStatus != extractor.ChapterAccessUnavailable || book.Chapters[0].Volume != "正文" {
		t.Fatalf("原站免费章应标记为 unavailable 且 locked=true: %+v", book.Chapters[0])
	}
	if !book.Chapters[1].Locked || book.Chapters[1].AccessStatus != extractor.ChapterAccessLocked {
		t.Fatalf("付费章应标记为 locked: %+v", book.Chapters[1])
	}
	if !book.Chapters[2].Locked || book.Chapters[2].AccessStatus != extractor.ChapterAccessLocked {
		t.Fatalf("锁章应标记为 locked: %+v", book.Chapters[2])
	}

	// 原站正文读取必须直接拒绝且不发任何网络请求。
	beforeCalls := bodyAPICalls.Load()
	adapter := ext.BookChapterAdapter(book.ID)
	if _, err := adapter.Body(t.Context(), book.Chapters[0], nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("原站正文应返回 ErrAPIDenied，实际 %v", err)
	}
	if bodyAPICalls.Load() != beforeCalls {
		t.Fatalf("原站正文拒绝不应发起网络请求")
	}

	// 不存在的作品返回 ErrResourceExpired。
	if _, err := ext.InspectBook(t.Context(), "999999"); !errors.Is(err, extractor.ErrResourceExpired) {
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
			Header:     http.Header{"Retry-After": []string{"30"}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	})
	_, err := ext.InspectBook(t.Context(), "273600")
	var rl *extractor.RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter != 30*time.Second {
		t.Fatalf("期望 30s RateLimitError，实际 %v", err)
	}
	_, err = ext.InspectBook(t.Context(), "273600")
	if !errors.As(err, &rl) || calls.Load() != 1 {
		t.Fatalf("长冷却期不应提前发请求，err=%v calls=%d", err, calls.Load())
	}

	// 验证短冷却等待支持取消。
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
	_, _ = ext2.InspectBook(t.Context(), "273600")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := ext2.InspectBook(ctx, "273600"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("冷却等待期间取消应返回 DeadlineExceeded，实际 %v", err)
	}
}

// TestAuthorizedSyntheticAESCBCProcessing 使用自建合成授权测试密钥与明文验证 Go 标准库
// AES-CBC 解密、PKCS7 去填充、UTF-8 与 HTML 段落清理能力；不包含任何第三方平台保护密钥。
func TestAuthorizedSyntheticAESCBCProcessing(t *testing.T) {
	key := []byte("0123456789abcdef") // 仅用于本测试的合成 128-bit 密钥
	iv := []byte("fedcba9876543210")
	plainHTML := `<p>　　清晨微风拂过湖面。</p><p>　　远山渐渐露出轮廓。</p>`

	// 加密（PKCS7 填充）
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	padLen := aes.BlockSize - (len(plainHTML) % aes.BlockSize)
	padded := append([]byte(plainHTML), bytes.Repeat([]byte{byte(padLen)}, padLen)...)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)
	b64 := base64.StdEncoding.EncodeToString(ct)

	// 解密与去填充
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		t.Fatalf("Base64 密文格式无效: %v", err)
	}
	out := make([]byte, len(raw))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, raw)
	unpad := int(out[len(out)-1])
	if unpad < 1 || unpad > aes.BlockSize {
		t.Fatalf("无效 PKCS7 填充: %d", unpad)
	}
	decoded := cleanHTMLDescription(string(out[:len(out)-unpad]))
	want := "清晨微风拂过湖面。\n远山渐渐露出轮廓。"
	if decoded != want {
		t.Fatalf("解码清理结果 = %q，期望 %q", decoded, want)
	}
}

package fanqie

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"media-fetcher/core/extractor"
)

type stubTransport map[string]*http.Response

func (s stubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if res, ok := s[req.URL.RequestURI()]; ok {
		return res, nil
	}
	return &http.Response{
		StatusCode: http.StatusNotFound,
		Header:     http.Header{"Content-Type": {"text/html; charset=utf-8"}},
		Body:       io.NopCloser(strings.NewReader("not found")),
		Request:    req,
	}, nil
}

func htmlResp(reqURL, body string, status int) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"text/html; charset=utf-8"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    &http.Request{Method: http.MethodGet},
	}
}

func TestParseAndCleanURL(t *testing.T) {
	cases := []struct {
		raw       string
		wantBook  string
		wantChap  string
		wantClean string
		wantErr   bool
	}{
		{"https://fanqienovel.com/page/7276384138653862966?from=share", "7276384138653862966", "", "https://fanqienovel.com/page/7276384138653862966", false},
		{"https://www.fanqienovel.com/page/7276384138653862966/", "7276384138653862966", "", "https://fanqienovel.com/page/7276384138653862966", false},
		{"https://fanqienovel.com/reader/7276663560427471412", "", "7276663560427471412", "https://fanqienovel.com/reader/7276663560427471412", false},
		{"https://fanqienovel.com/rank/1_1", "", "", "", true},
		{"https://evil.example/page/7276384138653862966", "", "", "", true},
		{"https://fanqienovel.com/page/abc", "", "", "", true},
	}
	for _, tc := range cases {
		got, err := ParseURL(tc.raw)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseURL(%q) err=%v wantErr=%v", tc.raw, err, tc.wantErr)
		}
		if err == nil && (got.BookID != tc.wantBook || got.ChapterID != tc.wantChap || got.Canonical != tc.wantClean) {
			t.Fatalf("ParseURL(%q) = %+v", tc.raw, got)
		}
		if !tc.wantErr && CleanSource(tc.raw) != tc.wantClean {
			t.Fatalf("CleanSource(%q) = %q, want %q", tc.raw, CleanSource(tc.raw), tc.wantClean)
		}
	}
}

func TestExtractMetadataDirectoryAndBody(t *testing.T) {
	ext := New()
	ext.minInterval = 0
	ext.skipCoverB64 = true

	bookHTML := `<!doctype html><html><head></head><body><script>window.__INITIAL_STATE__ = {"page":{"bookId":"7276384138653862966","bookName":"测试戏神","authorName":"三九测试","abstract":"简介文本","thumbUri":"https://p6-novel-sign.byteimg.com/novel-pic/sample.jpg","creationStatus":0,"extra":undefined}};</script></body></html>`
	dirJSON := `{"code":0,"message":"success","data":{"volumeNameList":["第一卷"],"chapterListWithVolume":[[{"itemId":"1001","title":"第1章 开端","volume_name":"第一卷","needPay":0,"isChapterLock":false,"isPaidPublication":false,"isPaidStory":false},{"itemId":"1002","title":"第2章 锁定","volume_name":"第一卷","needPay":0,"isChapterLock":true,"isPaidPublication":false,"isPaidStory":false},{"itemId":"1003","title":"第3章 未知状态","volume_name":"第一卷"}]]}}`
	// 使用已知字形码点：0xe521='我', 0xe41e='是', 0xe4f3='的'
	ch1HTML := `<!doctype html><html><head><style>@font-face{src:url(https://lf6-awef.bytetos.com/obj/awesome-font/c/dc027189e0ba4cd.woff2)}</style></head><body><script>window.__INITIAL_STATE__={"reader":{"chapterData":{"bookId":"7276384138653862966","itemId":"1001","title":"第1章 开端","isChapterLock":false,"needPay":0,"chapterWordNumber":20,"content":"<p>“\ue521\ue41e谁？”</p><p>这\ue41e正常\ue4f3正文段落。</p>"}}};</script></body></html>`

	ext.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.RequestURI() {
		case "/page/7276384138653862966":
			r := htmlResp(req.URL.String(), bookHTML, http.StatusOK)
			r.Request = req
			return r, nil
		case "/api/reader/directory/detail?bookId=7276384138653862966":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(dirJSON)),
				Request:    req,
			}, nil
		case "/reader/1001":
			r := htmlResp(req.URL.String(), ch1HTML, http.StatusOK)
			r.Request = req
			return r, nil
		default:
			t.Fatalf("unexpected request: %s", req.URL.String())
			return nil, nil
		}
	})}

	// 1. 章节链接应反查 bookId 并返回完整作品目录。
	info, err := ext.Extract(context.Background(), "https://fanqienovel.com/reader/1001", extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	book := info.BookSource
	if book == nil || book.Title != "测试戏神" || book.Author != "三九测试" || book.Status != "已完结" {
		t.Fatalf("unexpected book metadata: %+v", book)
	}
	if len(book.Chapters) != 3 {
		t.Fatalf("expected 3 chapters, got %d", len(book.Chapters))
	}
	if book.Chapters[0].Locked || book.Chapters[0].AccessStatus != extractor.ChapterAccessAvailable {
		t.Fatalf("chapter 1 should be available: %+v", book.Chapters[0])
	}
	if !book.Chapters[1].Locked || book.Chapters[1].AccessStatus != extractor.ChapterAccessLocked {
		t.Fatalf("chapter 2 should be locked: %+v", book.Chapters[1])
	}
	if !book.Chapters[2].Locked || book.Chapters[2].AccessStatus != extractor.ChapterAccessUnknown {
		t.Fatalf("chapter 3 should be unknown & non-downloadable: %+v", book.Chapters[2])
	}

	// 2. 可访问章节应正确解码正文。
	adapter := ext.BookChapterAdapter(book.ID)
	body, err := adapter.Body(context.Background(), book.Chapters[0], nil)
	if err != nil {
		t.Fatalf("Body failed: %v", err)
	}
	var got strings.Builder
	for n := range body.Descendants() {
		if n.Type == html.TextNode {
			got.WriteString(n.Data)
		}
	}
	if got.String() != "“我是谁？”这是正常的正文段落。" {
		t.Fatalf("unexpected decoded body: %q", got.String())
	}

	// 3. 锁定章节和未知状态章节必须在发出任何网络请求前直接拒绝。
	if _, err := adapter.Body(context.Background(), book.Chapters[1], nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("locked chapter expected ErrAPIDenied, got %v", err)
	}
	if _, err := adapter.Body(context.Background(), book.Chapters[2], nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("unknown chapter expected ErrAPIDenied, got %v", err)
	}
}

func TestRejectPreviewTruncatedAndUnknownFont(t *testing.T) {
	ext := New()
	ext.minInterval = 0

	// 试读截断：声明 1800 字，仅返回 12 字。
	shortHTML := `<html><style>@font-face{src:url(dc027189e0ba4cd.woff2)}</style><script>window.__INITIAL_STATE__={"reader":{"chapterData":{"bookId":"727","itemId":"2001","isChapterLock":false,"needPay":0,"chapterWordNumber":1800,"content":"<p>这是一段很短的试读片段</p>"}}};</script></html>`
	// 未知字体：未声明 dc027189e0ba4cd 却含 PUA 字符。
	unknownFontHTML := `<html><style>@font-face{src:url(otherfont999.woff2)}</style><script>window.__INITIAL_STATE__={"reader":{"chapterData":{"bookId":"727","itemId":"2002","isChapterLock":false,"needPay":0,"chapterWordNumber":20,"content":"<p>\ue521\ue41e测试</p>"}}};</script></html>`
	// 跨作品错章。
	mismatchBookHTML := `<html><script>window.__INITIAL_STATE__={"reader":{"chapterData":{"bookId":"999","itemId":"2003","isChapterLock":false,"needPay":0,"chapterWordNumber":20,"content":"<p>正文内容</p>"}}};</script></html>`

	ext.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := ""
		switch req.URL.Path {
		case "/reader/2001":
			body = shortHTML
		case "/reader/2002":
			body = unknownFontHTML
		case "/reader/2003":
			body = mismatchBookHTML
		}
		r := htmlResp(req.URL.String(), body, http.StatusOK)
		r.Request = req
		return r, nil
	})}

	adapter := ext.BookChapterAdapter("727")
	if _, err := adapter.Body(context.Background(), extractor.BookSourceChapter{ID: "2001", AccessStatus: extractor.ChapterAccessAvailable}, nil); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("expected ErrAPIDenied on truncated preview, got %v", err)
	}
	if _, err := adapter.Body(context.Background(), extractor.BookSourceChapter{ID: "2002", AccessStatus: extractor.ChapterAccessAvailable}, nil); err == nil {
		t.Fatal("expected error on unknown PUA font")
	}
	if _, err := adapter.Body(context.Background(), extractor.BookSourceChapter{ID: "2003", AccessStatus: extractor.ChapterAccessAvailable}, nil); !errors.Is(err, extractor.ErrResourceExpired) {
		t.Fatalf("expected ErrResourceExpired on bookId mismatch, got %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

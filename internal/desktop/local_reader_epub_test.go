package desktop

import (
	"bytes"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/net/html"
	"media-fetcher/core/ebook"
)

func TestLocalEPUBChapterAndScopedImage(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("本地会话依赖 Windows 路径验证")
	}
	dir := t.TempDir()
	pic := filepath.Join(dir, "dot.png")
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pic, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	parse := func(body string) *html.Node {
		n, err := html.Parse(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	file := filepath.Join(dir, "测试.epub")
	work := ebook.Work{ID: "test:book", Title: "测试", Chapters: []ebook.Chapter{
		{Title: "第一章", Body: parse(`<h1 id="one">第一章</h1><a href="#one">跳转</a><img src="local"><p>章节外链</p>`)},
		{Title: "第二章", Body: parse(`<p>隔离正文</p><img src="https://example.com/img.png">`)},
	}, Images: []ebook.Image{{Reference: "local", File: pic, MIME: "image/png"}}}
	if err := ebook.Write(t.Context(), file, work); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	s := &DesktopService{historyDir: t.TempDir()}
	record := viewerTestRecord(t, file, "book", "document", raw)
	if err = writeHistory(s.historyDir, []DownloadRecord{record}); err != nil {
		t.Fatal(err)
	}
	view, err := s.OpenLocalView(record.ID)
	if err != nil {
		t.Fatal(err)
	}
	book, err := s.OpenLocalBook(view.Token)
	if err != nil || len(book.Contents) != 2 || book.PositionKey == "" {
		t.Fatalf("书籍信息错误: %+v %v", book, err)
	}
	first, err := s.ReadLocalBookChapter(view.Token, 0)
	if err != nil || !strings.Contains(first.HTML, "data-reader-chapter") || !strings.Contains(first.HTML, viewerURL(view.Token, 1)) || strings.Contains(first.HTML, "隔离正文") {
		t.Fatalf("章节错误: %+v %v", first, err)
	}
	second, err := s.ReadLocalBookChapter(view.Token, 1)
	if err != nil || !strings.Contains(second.HTML, "隔离正文") || strings.Contains(second.HTML, "example.com") {
		t.Fatalf("章节错误: %+v %v", second, err)
	}
	response := func() int {
		w := httptest.NewRecorder()
		s.serveLocalResource(w, httptest.NewRequest("GET", viewerScheme+"://localhost/"+view.Token+"/1", nil))
		return w.Code
	}
	if response() != 200 {
		t.Fatal("章节切换后已有本地资源无法读取")
	}
	s.CloseLocalView(view.Token)
	if response() != 404 {
		t.Fatal("关闭后 EPUB 图片仍可访问")
	}
	if _, err = s.ReadLocalBookChapter(view.Token, 0); err == nil {
		t.Fatal("关闭后 EPUB 章节仍可访问")
	}
}

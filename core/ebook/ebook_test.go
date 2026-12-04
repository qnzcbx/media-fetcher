package ebook

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestRoundTrip(t *testing.T) {
	root, err := html.Parse(strings.NewReader(`<body><h1 id="段落">第一章</h1><a href="#段落">回到开头</a><p>正文 &amp; 内容</p></body>`))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "作品.epub")
	work := Work{ID: "test:1", Title: "书 & 名", Author: "作者", Language: "zh-CN"}
	for i := range 3000 {
		work.Chapters = append(work.Chapters, Chapter{Title: fmt.Sprint(i + 1), Volume: fmt.Sprintf("第 %d 卷", i/1500+1), Body: root})
	}
	if err := Write(t.Context(), file, work); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil || z.File[0].Name != "mimetype" || z.File[0].Method != zip.Store || len(z.File[0].Extra) > 0 {
		t.Fatalf("mimetype 无效: %v", err)
	}
	book, err := Open(f, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	if book.Title != "书 & 名" || book.Author != "作者" || len(book.Chapters) != 3000 || len(book.Outline) != 3002 || book.Outline[1].Level != 2 {
		t.Fatalf("书籍结构不完整")
	}
	latest, err := book.Chapter(2999)
	if err != nil || !strings.Contains(latest, "正文 &amp; 内容") || !strings.Contains(latest, `href="#a-1"`) {
		t.Fatalf("读取末章: %v %s", err, latest)
	}
	target, ok := book.Link(2999, "#a-1")
	if !ok || target.Chapter != 2999 || target.Anchor != "a-1" {
		t.Fatalf("章节锚点错误: %+v", target)
	}
}

var epub2Parts = map[string]string{
	"mimetype":               "application/epub+zip",
	"META-INF/container.xml": `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`,
	"book.opf": `<package version="2.0" xmlns="http://www.idpf.org/2007/opf"><metadata/><manifest>
  <item id="c" href="body.xhtml" media-type="application/xhtml+xml"/>
  <item id="n" href="notes.xhtml" media-type="application/xhtml+xml"/>
  <item id="toc" href="toc.ncx" media-type="application/x-dtbncx+xml"/>
 </manifest><spine toc="toc"><itemref idref="c"/><itemref idref="n" linear="no"/></spine></package>`,
	"toc.ncx": `<ncx><navMap><navPoint><navLabel><text>第一章</text></navLabel><content src="body.xhtml"/>
  <navPoint><navLabel><text>注释</text></navLabel><content src="notes.xhtml#ref"/></navPoint>
 </navPoint></navMap></ncx>`,
	"body.xhtml":  `<html><body><a href="notes.xhtml#ref">查看注释</a></body></html>`,
	"notes.xhtml": `<html><body><p id="ref">注释文字</p></body></html>`,
}

func zipFixture(t *testing.T, extras []string) (*Book, error) {
	t.Helper()
	var buffer bytes.Buffer
	z := zip.NewWriter(&buffer)
	add := func(name, body string) {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	add("mimetype", epub2Parts["mimetype"])
	for name, body := range epub2Parts {
		if name != "mimetype" {
			add(name, body)
		}
	}
	for _, name := range extras {
		body := ""
		if name == "bomb" {
			body = strings.Repeat("x", 9<<20)
		}
		add(name, body)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return Open(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()))
}

func TestRejectUnsafeContainers(t *testing.T) {
	for _, names := range [][]string{{"../escape"}, {"a", "a"}, {"a\\b"}, {"C:/file"}, {"a//b"}, {"bomb"}} {
		if _, err := zipFixture(t, names); err == nil {
			t.Fatalf("接受非法容器: %v", names)
		}
	}
}

func TestEPUB2NCXAndNonlinearLink(t *testing.T) {
	book, err := zipFixture(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(book.ReadingOrder) != 1 || len(book.Outline) != 2 || book.Outline[1].Level != 2 || book.Outline[1].Chapter != 1 {
		t.Fatalf("阅读顺序或目录不正确: %+v", book.Outline)
	}
	if target, ok := book.Link(0, "notes.xhtml#ref"); !ok || target.Chapter != 1 || target.Anchor != "ref" {
		t.Fatalf("附注链接错误: %+v", target)
	}
}

func TestChapterCheckpointIntegrity(t *testing.T) {
	dir := t.TempDir()
	pic := filepath.Join(dir, "image.png")
	if err := os.WriteFile(pic, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := html.Parse(strings.NewReader("<p>正文</p>"))
	if err != nil {
		t.Fatal(err)
	}
	chapter := Chapter{ID: "1", Title: "一", Volume: "卷一", Body: doc}
	images := []Image{{File: pic, MIME: "image/png", Reference: "image.png"}}
	if err := CheckpointChapter(t.Context(), dir, "key", chapter, images); err != nil {
		t.Fatal(err)
	}
	if saved, files, ok := RestoreChapter(t.Context(), dir, "key"); !ok || saved.ID != "1" || saved.Volume != "卷一" || len(files) != 1 || files[0].File != pic {
		t.Fatalf("检查点恢复失败: %v", ok)
	}
	if _, _, ok := RestoreChapter(t.Context(), dir, "other"); ok {
		t.Fatal("跨作品复用")
	}
	if err := os.WriteFile(pic, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := RestoreChapter(t.Context(), dir, "key"); ok {
		t.Fatal("使用了已损坏的资源")
	}
}

package media

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"media-fetcher/core/booksource"
	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
)

type stubBook struct {
	revision string
	calls    map[string]int
	fail     string
}

func (s stubBook) Revision() string                                      { return s.revision }
func (s stubBook) Cover(context.Context, string) ([]byte, string, error) { return nil, "", nil }
func (s stubBook) Body(_ context.Context, ch booksource.Chapter, _ map[string]bool) (*html.Node, error) {
	s.calls[ch.ID]++
	if s.fail == ch.ID {
		return nil, errors.New("模拟临时失败")
	}
	node := &html.Node{Type: html.DocumentNode}
	node.AppendChild(&html.Node{Type: html.TextNode, Data: "示范正文 " + ch.Title})
	return node, nil
}

func TestArchiveBookFormatsAndScopedResume(t *testing.T) {
	book := booksource.Book{ID: "work-a", SourceID: "source-a", SourceURL: "https://a.example/book",
		Title: "书籍", Author: "作者", Description: "原版简介", Chapters: []booksource.Chapter{{ID: "c1", Title: "一"}, {ID: "c2", Title: "二"}}}
	ids := []string{"c1", "c2"}
	src := stubBook{revision: "r1", calls: map[string]int{}, fail: "c2"}
	ctx := downloader.WithWorkspace(t.Context(), t.TempDir())
	out := t.TempDir()
	if path, err := ArchiveBookSource(ctx, src, book, ids, out, "epub", nil); err == nil || path != "" {
		t.Fatal("发布了不完整作品")
	}
	src.fail = ""
	for _, format := range []string{"epub", "txt", "md", "docx"} {
		path, err := ArchiveBookSource(ctx, src, book, ids, out, format, nil)
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(path)
		if err != nil || len(content) == 0 {
			t.Fatalf("格式 %s 没有成品: %v", format, err)
		}
		if format == "epub" {
			decoded, err := ebook.Open(strings.NewReader(string(content)), int64(len(content)))
			if err != nil {
				t.Fatal(err)
			}
			if len(decoded.Outline) != 2 || decoded.Outline[0].Title != "一" || decoded.Description != "原版简介" {
				t.Fatalf("%+v", decoded.Outline)
			}
		}
		again, err := ArchiveBookSource(ctx, src, book, ids, out, format, nil)
		if err != nil || path == again {
			t.Fatalf("同名输出被覆盖: %v", err)
		}
	}
	if src.calls["c1"] != 1 || src.calls["c2"] != 2 {
		t.Fatalf("已完成章节被重取: %v", src.calls)
	}
	src.revision = "r2"
	book.ID, book.SourceID, book.Author = "work-b", "source-b", "另一作者"
	if _, err := ArchiveBookSource(ctx, src, book, ids, out, "epub", nil); err != nil {
		t.Fatal(err)
	}
	if src.calls["c1"] != 2 || src.calls["c2"] != 3 {
		t.Fatalf("不同来源共享旧缓存: %v", src.calls)
	}
}

func TestArchiveBookProgressTracksSuccessAndFailureSeparately(t *testing.T) {
	book := booksource.Book{
		ID: "work-p", SourceID: "fanqie", SourceURL: "https://fanqienovel.com/page/727",
		Title: "进度校验", Chapters: []booksource.Chapter{
			{ID: "1001", Title: "一", AccessStatus: "available"},
			{ID: "1002", Title: "二", AccessStatus: "available"},
			{ID: "1003", Title: "三", Locked: true, AccessStatus: "locked"},
		},
	}
	var events []BookArchiveProgress
	src := stubBook{revision: "r1", calls: map[string]int{}, fail: "1002"}
	_, err := ArchiveBookSource(t.Context(), src, book, []string{"1001", "1002"}, t.TempDir(), "epub", func(p BookArchiveProgress) {
		events = append(events, p)
	})
	if err == nil {
		t.Fatal("预期第二章失败")
	}
	last := events[len(events)-1]
	if last.Ready != 1 || last.Total != 2 || last.Failed != 1 || last.Skipped != 1 || last.Publishing {
		t.Fatalf("进度统计混淆了失败与成功: %+v", last)
	}
	if src.calls["1003"] != 0 {
		t.Fatal("不应向锁定章节发起请求")
	}
}

func TestMultiSourceMatchWarningAndValidation(t *testing.T) {
	origin := extractor.BookWorkOrigin{
		SiteID: "fanqie", WorkID: "727", Title: "戏神", Author: "三九音域",
		SourceURL: "https://fanqienovel.com/page/727", SourceName: "番茄小说", ChapterCount: 100,
	}
	switched := booksource.Book{
		ID: "alt1", Title: "戏神（校对版）", Author: "另一作者", ChapterCount: 80,
	}
	warn := BuildSourceMatchWarning(origin, switched)
	if !strings.Contains(warn, "作者与原始平台不一致") || !strings.Contains(warn, "书名与原始平台存在差异") {
		t.Fatalf("差异提示缺失: %q", warn)
	}
	// 接受番茄数字章节 ID 与 64 位 hex 章节 ID。
	rev := strings.Repeat("a", 64)
	if err := ValidateBookArchive(BookArchiveOptions{
		SourceID: "fanqie", Revision: rev, Format: "epub",
		ChapterIDs: []string{"7276663560427471412"}, ActiveSourceKind: "original",
		ActiveSourceURL: "https://fanqienovel.com/page/7276384138653862966",
	}); err != nil {
		t.Fatalf("有效番茄归档参数被拒绝: %v", err)
	}
}

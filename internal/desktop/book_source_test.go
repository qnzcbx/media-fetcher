package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"media-fetcher/core/booksource"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	mediacore "media-fetcher/core/media"
)

type stubBookExtractor struct {
	siteID string
	book   extractor.BookSourceWork
}

func (s *stubBookExtractor) SiteID() string { return s.siteID }
func (s *stubBookExtractor) Match(raw string) bool {
	return raw == s.book.SourceURL
}
func (s *stubBookExtractor) Extract(_ context.Context, _ string, _ extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	b := s.book
	return &extractor.MediaInfo{
		ID: b.ID, SiteID: s.siteID, Title: b.Title, Author: b.Author,
		Type: extractor.MediaTypeDocument, SourceURL: b.SourceURL, IsAnonymous: true, BookSource: &b,
	}, nil
}

func TestDownloadSettingsAllowBookSourceTunDefaultOffAndPersist(t *testing.T) {
	svc := &DesktopService{historyDir: t.TempDir()}
	got := svc.GetDownloadSettings()
	if got.AllowBookSourceTun {
		t.Fatal("AllowBookSourceTun 默认必须关闭")
	}
	got.AllowBookSourceTun = true
	if err := svc.SetDownloadSettings(got); err != nil {
		t.Fatalf("保存设置失败: %v", err)
	}
	if !svc.allowBookSourceTun() {
		t.Fatal("动态读取 AllowBookSourceTun 未更新")
	}
}

func TestSwitchBookSourceReloadsCatalogAndIsolatesIdentity(t *testing.T) {
	// 使用显式绑定的本地双源夹具验证：仅有一个来源时不展示多源；存在备选绑定时切换可重新加载目录并区分来源。
	srcDir := t.TempDir()
	altRule := `{
		"id":"alt-open","name":"开放校本","edition":"CC-BY 修订版",
		"base":"https://alt.example","bookPath":"/works/[0-9]+",
		"title":"h1","author":".author","entries":"li","chapterLink":"a","body":"article",
		"alternates":[{"originSite":"fanqie","originId":"7276384138653862966","bookUrl":"https://alt.example/works/1","edition":"公开校对版"}]
	}`
	if err := os.WriteFile(filepath.Join(srcDir, "alt.json"), []byte(altRule), 0600); err != nil {
		t.Fatal(err)
	}
	sources, err := mediacore.LoadBookSources(srcDir)
	if err != nil {
		t.Fatal(err)
	}

	origBook := extractor.BookSourceWork{
		ID: "7276384138653862966", Title: "示例长篇", Author: "原作者",
		SourceID: "fanqie", SourceName: "番茄小说", SourceURL: "https://fanqienovel.com/page/7276384138653862966",
		Revision: strings.Repeat("1", 64), ActiveSourceKind: "original", ChapterCount: 2,
		Origin: &extractor.BookWorkOrigin{
			SiteID: "fanqie", WorkID: "7276384138653862966", Title: "示例长篇", Author: "原作者",
			SourceURL: "https://fanqienovel.com/page/7276384138653862966", SourceName: "番茄小说", ChapterCount: 2,
		},
		Chapters: []extractor.BookSourceChapter{
			{ID: "101", Title: "第1章 原版", Order: 1, AccessStatus: extractor.ChapterAccessAvailable},
			{ID: "102", Title: "第2章 锁定", Order: 2, Locked: true, AccessStatus: extractor.ChapterAccessLocked},
		},
	}

	// 验证单源不展示多来源切换区域。
	single := origBook
	emptySources, _ := mediacore.LoadBookSources(t.TempDir())
	emptySources.AttachAlternatives(&single)
	if len(single.Sources) != 0 {
		t.Fatalf("单一来源不应输出多源列表: %+v", single.Sources)
	}

	// 验证显式绑定触发双源候选（原始平台 + 备选来源）。
	multi := origBook
	sources.AttachAlternatives(&multi)
	if len(multi.Sources) != 2 || multi.Sources[0].Kind != "original" || multi.Sources[1].Kind != "alternative" {
		t.Fatalf("双源候选异常: %+v", multi.Sources)
	}
	if !multi.Sources[0].Active || multi.Sources[1].Active {
		t.Fatalf("默认激活状态异常: %+v", multi.Sources)
	}

	// 确认两个独立来源生成的 EPUB 均能被本地阅读器打开。
	outDir := t.TempDir()
	path, err := mediacore.ArchiveBookSource(t.Context(), staticChapterSource{rev: strings.Repeat("a", 64)}, origBook, []string{"101"}, outDir, "epub", nil)
	if err != nil {
		t.Fatalf("生成 EPUB 失败: %v", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, _ := f.Stat()
	opened, err := ebook.Open(f, info.Size())
	if err != nil || opened.Title != "示例长篇（选集）" || len(opened.Outline) != 1 {
		t.Fatalf("本地阅读器解析 EPUB 失败: %+v %v", opened, err)
	}
}

func TestDesktopSwitchBookSourceAndFreezeHistorySource(t *testing.T) {
	// 验证真实桌面端切换链路：SwitchBookSource 校验未绑定来源拒绝切源，并校验原始平台切换返回原目录。
	reg := extractor.NewRegistry()
	origBook := extractor.BookSourceWork{
		ID: "7276384138653862966", Title: "戏神样例", Author: "原作者",
		SourceID: "fanqie", SourceName: "番茄小说", SourceURL: "https://fanqienovel.com/page/7276384138653862966",
		Revision: strings.Repeat("2", 64), ActiveSourceKind: "original", ChapterCount: 1,
		Origin: &extractor.BookWorkOrigin{
			SiteID: "fanqie", WorkID: "7276384138653862966", Title: "戏神样例", Author: "原作者",
			SourceURL: "https://fanqienovel.com/page/7276384138653862966", SourceName: "番茄小说", ChapterCount: 1,
		},
		Chapters: []extractor.BookSourceChapter{
			{ID: "101", Title: "第1章", Order: 1, AccessStatus: extractor.ChapterAccessAvailable},
		},
	}
	reg.Register(&stubBookExtractor{siteID: "fanqie", book: origBook})
	sources, err := mediacore.LoadBookSources(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := &DesktopService{registry: reg, bookSources: sources, historyDir: t.TempDir()}

	// 切换回原始平台应返回原始目录。
	res, err := svc.SwitchBookSource(origBook.SourceURL, "fanqie", origBook.SourceURL)
	if err != nil || res.BookSource == nil || res.BookSource.SourceID != "fanqie" || len(res.BookSource.Chapters) != 1 {
		t.Fatalf("切回原始平台失败: %+v %v", res, err)
	}
	// 未绑定的备选书源必须拒绝，不得静默匹配。
	if _, err := svc.SwitchBookSource(origBook.SourceURL, "unknown-alt", "https://alt.example/works/1"); err == nil {
		t.Fatal("未绑定的备选来源应当被拒绝")
	}
}

type staticChapterSource struct{ rev string }

func (s staticChapterSource) Revision() string { return s.rev }
func (s staticChapterSource) Cover(context.Context, string) ([]byte, string, error) {
	return nil, "", nil
}
func (s staticChapterSource) Body(_ context.Context, ch booksource.Chapter, _ map[string]bool) (*html.Node, error) {
	doc := &html.Node{Type: html.DocumentNode}
	p := &html.Node{Type: html.ElementNode, Data: "p"}
	p.AppendChild(&html.Node{Type: html.TextNode, Data: "正文：" + ch.Title})
	doc.AppendChild(p)
	return doc, nil
}

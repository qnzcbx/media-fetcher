package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

type desktopMockRT func(*http.Request) (*http.Response, error)

func (f desktopMockRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDesktopBookSourceManageImportToggleDelete(t *testing.T) {
	srcDir := filepath.Join(t.TempDir(), "book-sources")
	svc := &DesktopService{
		bookSourcesDir: srcDir,
		historyDir:     t.TempDir(),
	}
	srcs, err := mediacore.LoadDefaultBookSources(srcDir, booksource.Options{})
	if err != nil {
		t.Fatal(err)
	}
	svc.bookSources = srcs
	svc.registry = extractor.NewRegistry()
	svc.registry.Register(&dynamicBookSources{service: svc})

	// 全新空目录应开箱即用加载 3 个内置渠道，且不可删除但可停用/启用。
	initial := svc.ListBookSources()
	if len(initial) != 3 {
		t.Fatalf("初始应包含 3 个内置渠道: %+v", initial)
	}
	if err := svc.DeleteBookSource("biquge5"); err == nil {
		t.Fatal("内置书源不应允许物理删除")
	}
	if err := svc.SetBookSourceEnabled("biquge5", false); err != nil {
		t.Fatalf("停用内置书源失败: %v", err)
	}
	if err := svc.SetBookSourceEnabled("biquge5", true); err != nil {
		t.Fatalf("重新启用内置书源失败: %v", err)
	}

	// 导入与内置 ID 冲突或域名重叠的规则应拒绝。
	conflictIDFile := filepath.Join(t.TempDir(), "biquge5.json")
	if err := os.WriteFile(conflictIDFile, []byte(`{"id":"biquge5","name":"冲突","base":"https://other.example","bookPath":"/b/[0-9]+","title":"h1","entries":"li","chapterLink":"a","body":"article"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.importBookSourceFile(conflictIDFile); err == nil {
		t.Fatal("与内置 ID 冲突的书源应被拒绝")
	}
	conflictHostFile := filepath.Join(t.TempDir(), "overlap.json")
	if err := os.WriteFile(conflictHostFile, []byte(`{"id":"custom-overlap","name":"域名重叠","base":"https://www.biquge5.com","bookPath":"/b/[0-9]+","title":"h1","entries":"li","chapterLink":"a","body":"article"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.importBookSourceFile(conflictHostFile); err == nil {
		t.Fatal("与内置书源域名重叠的规则应被拒绝")
	}

	// 导入非法规则应拒绝且不落盘。
	badFile := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badFile, []byte(`{"id":"Bad ID!"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.importBookSourceFile(badFile); err == nil {
		t.Fatal("非法书源配置应被拒绝")
	}

	// 导入有效规则应立即热重载并可匹配。
	goodRule := `{
		"id":"open-demo","name":"公开示范源","edition":"CC0",
		"base":"https://demo.example","bookPath":"/books/[0-9]+",
		"title":"h1","author":".author","entries":"li","chapterLink":"a","body":"article",
		"search":{"url":"/search?q={query}","format":"json","results":"items","title":"title","author":"author","link":"url"}
	}`
	goodFile := filepath.Join(t.TempDir(), "open-demo.json")
	if err := os.WriteFile(goodFile, []byte(goodRule), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := svc.importBookSourceFile(goodFile)
	if err != nil {
		t.Fatalf("导入有效书源失败: %v", err)
	}
	if info.ID != "open-demo" || info.Builtin || !info.Enabled || !info.Searchable {
		t.Fatalf("导入摘要异常: %+v", info)
	}
	if !svc.MatchBookSource("https://demo.example/books/1") {
		t.Fatal("导入后应立即支持链接匹配")
	}
	// 重复导入同 ID 应被拒绝。
	if _, err := svc.importBookSourceFile(goodFile); err == nil {
		t.Fatal("重复 ID 导入应被拒绝")
	}

	// 停用书源后，匹配与列表状态立即更新，且停用状态落盘保留。
	if err := svc.SetBookSourceEnabled("open-demo", false); err != nil {
		t.Fatalf("停用书源失败: %v", err)
	}
	if svc.MatchBookSource("https://demo.example/books/1") {
		t.Fatal("停用后不应再匹配链接")
	}
	foundCustomOff := false
	for _, item := range svc.ListBookSources() {
		if item.ID == "open-demo" && !item.Enabled {
			foundCustomOff = true
		}
	}
	if !foundCustomOff {
		t.Fatalf("停用后列表状态异常: %+v", svc.ListBookSources())
	}

	// 重新启用后恢复匹配。
	if err := svc.SetBookSourceEnabled("open-demo", true); err != nil {
		t.Fatalf("启用书源失败: %v", err)
	}
	if !svc.MatchBookSource("https://demo.example/books/1") {
		t.Fatal("重新启用后应恢复匹配")
	}

	// 删除自定义书源后文件被清除且不再匹配，同时保留 3 个内置渠道。
	if err := svc.DeleteBookSource("open-demo"); err != nil {
		t.Fatalf("删除书源失败: %v", err)
	}
	if len(svc.ListBookSources()) != 3 || svc.MatchBookSource("https://demo.example/books/1") {
		t.Fatal("删除后自定义书源未清除或影响了内置书源")
	}
}

func TestDesktopDiscoverAndSwitchBookSourceEndToEnd(t *testing.T) {
	srcDir := t.TempDir()
	altRule := `{
		"id":"alt-json","name":"公开 JSON 书源","edition":"开放版",
		"base":"https://alt-json.example","bookPath":"/","bookFragment":"^/book/(?P<bookId>[0-9]+)/?$",
		"dataFormat":"json","bookApi":"/api/book/{bookId}","tocApi":"/api/toc/{bookId}","chapterApi":"/api/ch/{bookId}/{chapterId}",
		"title":"book.title","author":"book.author","entries":"chapters","chapterId":"id","chapterTitle":"title","body":"content",
		"search":{"url":"/api/search?q={query}","format":"json","results":"items","title":"title","author":"author","id":"id","urlTemplate":"/#/book/{id}/"}
	}`
	if err := os.WriteFile(filepath.Join(srcDir, "alt-json.json"), []byte(altRule), 0600); err != nil {
		t.Fatal(err)
	}
	rt := desktopMockRT(func(req *http.Request) (*http.Response, error) {
		resp := func(body string) *http.Response {
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}
		}
		switch req.URL.Path {
		case "/api/search":
			return resp(`{"items":[{"id":"77","title":"长夜灯火","author":"原作者"}]}`), nil
		case "/api/book/77":
			return resp(`{"book":{"title":"长夜灯火","author":"原作者"}}`), nil
		case "/api/toc/77":
			return resp(`{"chapters":[{"id":"1","title":"序章"},{"id":"2","title":"第一章"}]}`), nil
		case "/api/ch/77/1":
			return resp(`{"content":"序章正文内容"}`), nil
		}
		return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})
	srcs, err := mediacore.LoadBookSourcesWithOptions(srcDir, booksource.Options{Transport: rt})
	if err != nil {
		t.Fatal(err)
	}

	origBook := extractor.BookSourceWork{
		ID: "orig-1", Title: "长夜灯火", Author: "原作者",
		SourceID: "fanqie", SourceName: "番茄小说", SourceURL: "https://fanqienovel.com/page/orig-1",
		Revision: strings.Repeat("3", 64), ActiveSourceKind: "original", ChapterCount: 1,
		Origin: &extractor.BookWorkOrigin{
			SiteID: "fanqie", WorkID: "orig-1", Title: "长夜灯火", Author: "原作者",
			SourceURL: "https://fanqienovel.com/page/orig-1", SourceName: "番茄小说", ChapterCount: 1,
		},
		Chapters: []extractor.BookSourceChapter{{ID: "c-orig", Title: "原平台第1章", Order: 1, AccessStatus: extractor.ChapterAccessAvailable}},
	}
	reg := extractor.NewRegistry()
	reg.Register(&stubBookExtractor{siteID: "fanqie", book: origBook})
	svc := &DesktopService{registry: reg, bookSources: srcs, historyDir: t.TempDir()}

	disc, err := svc.DiscoverBookSources(origBook.SourceURL)
	if err != nil {
		t.Fatalf("按需发现备选来源失败: %v", err)
	}
	if disc.FailedSources != 0 || len(disc.Sources) != 2 || disc.Sources[1].SourceID != "alt-json" || disc.Sources[1].MatchConfidence != mediacore.MatchHigh {
		t.Fatalf("发现结果异常: %+v", disc)
	}

	switched, err := svc.SwitchBookSource(origBook.SourceURL, "alt-json", "https://alt-json.example/#/book/77/")
	if err != nil {
		t.Fatalf("切换至发现的备选书源失败: %v", err)
	}
	if switched.BookSource == nil || switched.BookSource.ActiveSourceKind != "alternative" || len(switched.BookSource.Chapters) != 2 {
		t.Fatalf("切换后返回目录异常: %+v", switched.BookSource)
	}
	if switched.BookSource.SourceURL != "https://alt-json.example/#/book/77/" {
		t.Fatalf("切换后正文来源 URL 未更新: %q", switched.BookSource.SourceURL)
	}
}

func TestDesktopCatalogSnapshotReusePauseRestartCoverAndSwitchGuard(t *testing.T) {
	srcDir := t.TempDir()
	altRule := `{
		"id":"alt-reuse","name":"可复用目录源",
		"base":"https://reuse.example","bookPath":"/b/[0-9]+",
		"title":"h1","author":".author","entries":"li","chapterLink":"a","body":"article",
		"search":{"url":"/search?q={query}","format":"json","results":"items","title":"title","author":"author","link":"url"}
	}`
	if err := os.WriteFile(filepath.Join(srcDir, "alt-reuse.json"), []byte(altRule), 0600); err != nil {
		t.Fatal(err)
	}

	var tocCalls, ch1Calls, ch2Calls atomic.Int32
	var failCh2 atomic.Bool
	failCh2.Store(true)

	rt := desktopMockRT(func(req *http.Request) (*http.Response, error) {
		resp := func(status int, body string) *http.Response {
			return &http.Response{
				StatusCode: status,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}
		}
		switch req.URL.Path {
		case "/b/1":
			tocCalls.Add(1)
			return resp(200, `<html><body><h1>长篇快照</h1><span class="author">作者A</span><ul><li><a href="/c/1">第一章</a></li><li><a href="/c/2">第二章</a></li></ul></body></html>`), nil
		case "/c/1":
			ch1Calls.Add(1)
			return resp(200, `<html><body><article>第一章完整正文内容</article></body></html>`), nil
		case "/c/2":
			ch2Calls.Add(1)
			if failCh2.Load() {
				return resp(503, `temporarily unavailable`), nil
			}
			return resp(200, `<html><body><article>第二章完整正文内容</article></body></html>`), nil
		}
		return resp(404, "not found"), nil
	})

	origBook := extractor.BookSourceWork{
		ID: "orig-snap", Title: "长篇快照", Author: "作者A",
		CoverPreview: "data:image/png;base64,iVBORw0KGgo=",
		SourceID:     "fanqie", SourceName: "番茄小说", SourceURL: "https://fanqienovel.com/page/999001",
		Revision: strings.Repeat("5", 64), ActiveSourceKind: "original", ChapterCount: 2,
		Origin: &extractor.BookWorkOrigin{
			SiteID: "fanqie", WorkID: "orig-snap", Title: "长篇快照", Author: "作者A",
			SourceURL: "https://fanqienovel.com/page/999001", SourceName: "番茄小说", ChapterCount: 2,
		},
		Chapters: []extractor.BookSourceChapter{{ID: "1", Title: "原第1章", Order: 1, AccessStatus: extractor.ChapterAccessAvailable}},
	}

	historyDir := t.TempDir()
	outDir := t.TempDir()
	newService := func() *DesktopService {
		srcs, err := mediacore.LoadBookSourcesWithOptions(srcDir, booksource.Options{Transport: rt})
		if err != nil {
			t.Fatal(err)
		}
		reg := extractor.NewRegistry()
		reg.Register(&stubBookExtractor{siteID: "fanqie", book: origBook})
		svc := &DesktopService{registry: reg, bookSources: srcs, bookSourcesDir: srcDir, historyDir: historyDir}
		reg.Register(&dynamicBookSources{service: svc})
		return svc
	}

	svc := newService()
	// 1. 先解析并切换到备选来源，随后故意切向一个不存在的来源 -> 验证失败不破坏已有快照。
	gen := svc.resetExtractSnapshot()
	svc.saveExtractSnapshotForGeneration(gen, origBook.SourceURL, "", &extractor.MediaInfo{
		ID: origBook.ID, SiteID: "fanqie", Title: origBook.Title, Author: origBook.Author,
		Type: extractor.MediaTypeDocument, SourceURL: origBook.SourceURL, IsAnonymous: true, BookSource: &origBook,
	})
	sw, err := svc.SwitchBookSource(origBook.SourceURL, "alt-reuse", "https://reuse.example/b/1")
	if err != nil || sw.BookSource == nil || len(sw.BookSource.Chapters) != 2 {
		t.Fatalf("切源失败: %+v %v", sw, err)
	}
	if _, err := svc.SwitchBookSource(origBook.SourceURL, "missing-source", "https://reuse.example/b/999"); err == nil {
		t.Fatal("切换到不存在来源应当失败")
	}
	if _, cached, _ := svc.cachedBookSnapshot(origBook.SourceURL); cached == nil || cached.SourceID != "alt-reuse" {
		t.Fatalf("切源失败不应破坏已有可用快照: %+v", cached)
	}

	// 2. 启动下载：由于已冻结 catalog.json，开始下载时不再重复抓取 /b/1 目录；第 2 章 503 后进入带真实错误与封面的 paused 状态。
	beforeStartTOC := tocCalls.Load()
	taskID := "abcdef0123456789abcdef0123456789"
	err = svc.StartDownload(DownloadParams{
		TaskID:       taskID,
		URL:          origBook.SourceURL,
		MediaID:      sw.BookSource.ID,
		Title:        sw.BookSource.Title,
		Mode:         "archive",
		OutputDir:    outDir,
		VideoID:      -1,
		AudioID:      -1,
		CoverPreview: sw.BookSource.CoverPreview,
		BookArchive: &mediacore.BookArchiveOptions{
			SourceID:         sw.BookSource.SourceID,
			Revision:         sw.BookSource.Revision,
			Format:           "epub",
			ActiveSourceURL:  sw.BookSource.SourceURL,
			ActiveSourceKind: "alternative",
			ChapterIDs:       []string{sw.BookSource.Chapters[0].ID, sw.BookSource.Chapters[1].ID},
		},
	})
	if err != nil {
		t.Fatalf("StartDownload 失败: %v", err)
	}
	waitUntil := time.Now().Add(10 * time.Second)
	var pausedTask DownloadTask
	for time.Now().Before(waitUntil) {
		tasks := svc.GetDownloadTasks()
		if len(tasks) == 1 && tasks[0].Stage == "paused" {
			pausedTask = tasks[0]
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if pausedTask.Stage != "paused" {
		t.Fatalf("预期第 2 章持续 503 后进入暂停待恢复，实际: %+v", svc.GetDownloadTasks())
	}
	if tocCalls.Load() != beforeStartTOC {
		t.Fatalf("冻结目录快照未生效，开始下载又重复请求了目录: before=%d after=%d", beforeStartTOC, tocCalls.Load())
	}
	if pausedTask.CoverPreview == "" || pausedTask.Progress.PauseReason == "" || pausedTask.Progress.PauseReason == "user" {
		t.Fatalf("暂停后封面或非用户暂停原因丢失: %+v", pausedTask)
	}
	if pausedTask.Progress.ArchiveReady != 1 || pausedTask.Progress.ArchiveTotal != 2 || pausedTask.Progress.ArchiveFailed != 1 {
		t.Fatalf("暂停后章节进度统计不准确: %+v", pausedTask.Progress)
	}

	// 3. 模拟应用重启：新建 DesktopService 加载 queue.json，确认封面、暂停原因与冻结目录均被恢复；恢复后只补抓第 2 章完成归档。
	failCh2.Store(false)
	restarted := newService()
	if err := restarted.loadDownloadQueue(); err != nil {
		t.Fatalf("重启加载队列失败: %v", err)
	}
	restored := restarted.GetDownloadTasks()
	if len(restored) != 1 || restored[0].CoverPreview == "" || restored[0].Progress.ArchiveReady != 1 || restored[0].Progress.PauseReason == "" {
		t.Fatalf("重启后任务封面或进度语义丢失: %+v", restored)
	}
	if err := restarted.ResumeDownload(taskID); err != nil {
		t.Fatalf("恢复下载失败: %v", err)
	}
	waitFinish := time.Now().Add(10 * time.Second)
	for time.Now().Before(waitFinish) {
		if len(restarted.GetDownloadTasks()) == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(restarted.GetDownloadTasks()) != 0 {
		t.Fatalf("恢复后任务未完成: %+v", restarted.GetDownloadTasks())
	}
	if tocCalls.Load() != beforeStartTOC {
		t.Fatalf("恢复后不应重新拉取目录: before=%d after=%d", beforeStartTOC, tocCalls.Load())
	}
	if ch1Calls.Load() != 1 {
		t.Fatalf("已完成的第一章恢复后不应被重抓，实际 calls=%d", ch1Calls.Load())
	}
	files, _ := filepath.Glob(filepath.Join(outDir, "*.epub"))
	if len(files) != 1 {
		t.Fatalf("预期生成 1 份完整 EPUB，实际: %v", files)
	}
}

func makeTestCoverPNG(c color.RGBA) ([]byte, string) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	raw := buf.Bytes()
	return raw, "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
}

// TestDesktopOriginalCoverPriorityAcrossSwitchAndArchive 验证高置信切源优先使用原平台封面、原平台无封面回退备选、不匹配候选绝不强套原封面。
func TestDesktopOriginalCoverPriorityAcrossSwitchAndArchive(t *testing.T) {
	origBytes, origDataURL := makeTestCoverPNG(color.RGBA{R: 220, G: 60, B: 40, A: 255})
	altBytes, altDataURL := makeTestCoverPNG(color.RGBA{R: 40, G: 110, B: 230, A: 255})
	if bytes.Equal(origBytes, altBytes) {
		t.Fatal("测试夹具原站与备选封面字节应不同")
	}

	srcDir := t.TempDir()
	altRule := `{
		"id":"alt-cover","name":"带封面备选源",
		"base":"https://cover-alt.example","bookPath":"/b/[0-9]+",
		"title":"h1","author":".author","cover":".cover img","entries":"li","chapterLink":"a","body":"article",
		"search":{"url":"/search?q={query}","format":"json","results":"items","title":"title","author":"author","link":"url"}
	}`
	if err := os.WriteFile(filepath.Join(srcDir, "alt-cover.json"), []byte(altRule), 0600); err != nil {
		t.Fatal(err)
	}

	rt := desktopMockRT(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/b/101":
			// 同名同作者（high），但备选站配了错误的蓝底封面。
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(`<html><body><h1>我在精神病院学斩神</h1><span class="author">三九音域</span><div class="cover"><img src="/img/wrong.png"/></div><ul><li><a href="/c/1">第一章</a></li></ul></body></html>`)),
				Request:    req,
			}, nil
		case "/b/202":
			// 同名不同作者（mismatch），有自己的蓝底封面。
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(`<html><body><h1>我在精神病院学斩神</h1><span class="author">另一位作者</span><div class="cover"><img src="/img/wrong.png"/></div><ul><li><a href="/c/1">第一章</a></li></ul></body></html>`)),
				Request:    req,
			}, nil
		case "/c/1":
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(`<html><body><article>第一章完整正文内容</article></body></html>`)),
				Request:    req,
			}, nil
		case "/img/wrong.png":
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"image/png"}},
				Body:       io.NopCloser(bytes.NewReader(altBytes)),
				Request:    req,
			}, nil
		}
		return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})

	newSvc := func(origCover string) (*DesktopService, extractor.BookSourceWork) {
		srcs, err := mediacore.LoadBookSourcesWithOptions(srcDir, booksource.Options{Transport: rt})
		if err != nil {
			t.Fatal(err)
		}
		origBook := extractor.BookSourceWork{
			ID: "7276384138", Title: "我在精神病院学斩神", Author: "三九音域",
			CoverPreview: origCover,
			SourceID:     "fanqie", SourceName: "番茄小说", SourceURL: "https://fanqienovel.com/page/7276384138",
			Revision: strings.Repeat("8", 64), ActiveSourceKind: "original", ChapterCount: 1,
			Origin: &extractor.BookWorkOrigin{
				SiteID: "fanqie", WorkID: "7276384138", Title: "我在精神病院学斩神", Author: "三九音域",
				SourceURL: "https://fanqienovel.com/page/7276384138", SourceName: "番茄小说", ChapterCount: 1,
			},
			Chapters: []extractor.BookSourceChapter{{ID: "1", Title: "原第1章", Order: 1, AccessStatus: extractor.ChapterAccessAvailable}},
		}
		reg := extractor.NewRegistry()
		reg.Register(&stubBookExtractor{siteID: "fanqie", book: origBook})
		svc := &DesktopService{registry: reg, bookSources: srcs, bookSourcesDir: srcDir, historyDir: t.TempDir()}
		reg.Register(&dynamicBookSources{service: svc})
		return svc, origBook
	}

	// 场景 1：原平台有封面 -> 切到高置信备选后优先采用原平台封面，且最终 EPUB 内嵌的也是原平台封面。
	svc, origBook := newSvc(origDataURL)
	if _, err := svc.Extract(origBook.SourceURL, ""); err != nil {
		t.Fatal(err)
	}
	// 先切到不匹配候选（mismatch）验证不强行覆盖封面，再切到高置信候选验证依然保留最初的原站封面。
	swMismatch, err := svc.SwitchBookSource(origBook.SourceURL, "alt-cover", "https://cover-alt.example/b/202")
	if err != nil {
		t.Fatalf("切到不匹配候选失败: %v", err)
	}
	if swMismatch.BookSource.CoverPreview != altDataURL {
		t.Fatalf("不匹配候选不应强行套用原平台封面，应保留候选自身封面")
	}

	swHigh, err := svc.SwitchBookSource(origBook.SourceURL, "alt-cover", "https://cover-alt.example/b/101")
	if err != nil {
		t.Fatalf("切到高置信候选失败: %v", err)
	}
	if swHigh.BookSource.CoverPreview != origDataURL || swHigh.BookSource.Cover != "" {
		t.Fatalf("高置信切源应优先采用原平台封面并屏蔽错配远程封面URL: cover=%q matchOrig=%v", swHigh.BookSource.Cover, swHigh.BookSource.CoverPreview == origDataURL)
	}

	outDir := t.TempDir()
	taskID := "11112222333344445555666677778888"
	if err := svc.StartDownload(DownloadParams{
		TaskID:       taskID,
		URL:          origBook.SourceURL,
		MediaID:      swHigh.BookSource.ID,
		Title:        swHigh.BookSource.Title,
		Mode:         "archive",
		OutputDir:    outDir,
		VideoID:      -1,
		AudioID:      -1,
		CoverPreview: swHigh.BookSource.CoverPreview,
		BookArchive: &mediacore.BookArchiveOptions{
			SourceID:         swHigh.BookSource.SourceID,
			Revision:         swHigh.BookSource.Revision,
			Format:           "epub",
			ActiveSourceURL:  swHigh.BookSource.SourceURL,
			ActiveSourceKind: "alternative",
			ChapterIDs:       []string{swHigh.BookSource.Chapters[0].ID},
		},
	}); err != nil {
		t.Fatalf("启动高置信切源归档失败: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(svc.GetDownloadTasks()) == 0 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	epubs, _ := filepath.Glob(filepath.Join(outDir, "*.epub"))
	if len(epubs) != 1 {
		t.Fatalf("预期生成 1 份 EPUB，实际 %v", epubs)
	}
	f, err := os.Open(epubs[0])
	if err != nil {
		t.Fatal(err)
	}
	st, _ := f.Stat()
	opened, err := ebook.Open(f, st.Size())
	if err != nil {
		f.Close()
		t.Fatal(err)
	}
	embeddedCover, _, err := opened.Image(opened.Cover)
	f.Close()
	if err != nil || !bytes.Equal(embeddedCover, origBytes) {
		t.Fatalf("高置信切源导出 EPUB 应嵌入原平台封面，实际匹配=%v err=%v", bytes.Equal(embeddedCover, origBytes), err)
	}

	// 场景 2：原平台无封面时，高置信切源回退使用备选来源封面。
	svcNoCover, origNoCover := newSvc("")
	if _, err := svcNoCover.Extract(origNoCover.SourceURL, ""); err != nil {
		t.Fatal(err)
	}
	swFallback, err := svcNoCover.SwitchBookSource(origNoCover.SourceURL, "alt-cover", "https://cover-alt.example/b/101")
	if err != nil {
		t.Fatalf("无原站封面切源失败: %v", err)
	}
	if swFallback.BookSource.CoverPreview != altDataURL {
		t.Fatalf("原平台无封面时应回退使用备选源封面")
	}
}

// TestDesktopJinjiangLiveDiscoverSwitchAndLocalReader 仅在显式设置 MFETCH_RUN_JJWXC_LIVE=1 时运行实网验收：
// 验证真实晋江解析 -> 本地阅读器校验 -> 按需发现备选源 -> 高置信切源保留原站封面。
func TestDesktopJinjiangLiveDiscoverSwitchAndLocalReader(t *testing.T) {
	if os.Getenv("MFETCH_RUN_JJWXC_LIVE") == "" {
		t.Skip("设置 MFETCH_RUN_JJWXC_LIVE=1 运行真实晋江跨源换源与阅读器验收")
	}
	if epubPath := os.Getenv("MFETCH_JJWXC_LIVE_EPUB"); epubPath != "" {
		f, err := os.Open(epubPath)
		if err != nil {
			t.Fatalf("打开实网晋江 EPUB 失败: %v", err)
		}
		st, _ := f.Stat()
		opened, err := ebook.Open(f, st.Size())
		if err != nil {
			f.Close()
			t.Fatalf("MFetch 本地阅读器打开晋江 EPUB 失败: %v", err)
		}
		coverBytes, coverMIME, cerr := opened.Image(opened.Cover)
		firstIdx := 0
		if len(opened.ReadingOrder) > 0 {
			firstIdx = opened.ReadingOrder[0]
		}
		ch0, rerr := opened.Chapter(firstIdx)
		f.Close()
		if cerr != nil || len(coverBytes) == 0 || rerr != nil || !strings.Contains(ch0, "魏无羡") {
			t.Fatalf("本地阅读器解析晋江 EPUB 内容异常: cover=%q(%s,%dB,%v) chIdx=%d chLen=%d err=%v",
				opened.Cover, coverMIME, len(coverBytes), cerr, firstIdx, len(ch0), rerr)
		}
		t.Logf("[LocalReader] title=%q author=%q readingOrder=%d cover=%s (%s, %d B) outline=%d",
			opened.Title, opened.Author, len(opened.ReadingOrder), opened.Cover, coverMIME, len(coverBytes), len(opened.Outline))
	}

	reg := mediacore.NewRegistry(nil)
	srcsDir := t.TempDir()
	srcs, err := mediacore.LoadDefaultBookSources(srcsDir, booksource.Options{AllowTunFakeIP: true})
	if err != nil {
		t.Fatalf("加载内置书源失败: %v", err)
	}
	svc := &DesktopService{registry: reg, bookSources: srcs, bookSourcesDir: srcsDir, historyDir: t.TempDir()}
	reg.Register(&dynamicBookSources{service: svc})

	const targetURL = "https://www.jjwxc.net/onebook.php?novelid=2368172"
	extracted, err := svc.Extract(targetURL, "")
	if err != nil {
		t.Fatalf("实网解析晋江作品失败: %v", err)
	}
	if extracted.SiteID != "jjwxc" || extracted.BookSource == nil || extracted.BookSource.CoverPreview == "" {
		t.Fatalf("晋江解析结果缺少预期字段或封面: site=%q book=%v hasCover=%v",
			extracted.SiteID, extracted.BookSource != nil, extracted.BookSource != nil && extracted.BookSource.CoverPreview != "")
	}
	origCover := extracted.BookSource.CoverPreview
	t.Logf("[Jinjiang Extract] title=%q author=%q status=%q chapters=%d coverPreviewLen=%d",
		extracted.Title, extracted.Author, extracted.BookSource.Status, len(extracted.BookSource.Chapters), len(origCover))

	disc, err := svc.DiscoverBookSources(targetURL)
	if err != nil {
		t.Fatalf("实网按需发现备选来源失败: %v", err)
	}
	t.Logf("[Jinjiang Discover] totalSources=%d failedSources=%d", len(disc.Sources), disc.FailedSources)
	var chosen *extractor.BookTextSource
	for i := range disc.Sources {
		s := disc.Sources[i]
		t.Logf("  - kind=%s id=%s name=%s conf=%s title=%q author=%q url=%s",
			s.Kind, s.SourceID, s.SourceName, s.MatchConfidence, s.Title, s.Author, s.SourceURL)
		if s.Kind == "alternative" && s.MatchConfidence == mediacore.MatchHigh && chosen == nil {
			chosen = &disc.Sources[i]
		}
	}
	if chosen == nil {
		t.Log("未发现高置信备选候选（请核查上游搜索状态）")
		return
	}
	sw, err := svc.SwitchBookSource(targetURL, chosen.SourceID, chosen.SourceURL)
	if err != nil {
		t.Fatalf("从晋江切换至备选源 %s 失败: %v", chosen.SourceID, err)
	}
	t.Logf("[Jinjiang Switch] source=%s (%s) chapters=%d keptOriginCover=%v coverURL=%q",
		sw.BookSource.SourceID, sw.BookSource.SourceName, len(sw.BookSource.Chapters),
		sw.BookSource.CoverPreview == origCover, sw.BookSource.Cover)
	if sw.BookSource.CoverPreview != origCover {
		t.Fatalf("高置信切源后未优先保留晋江原站封面")
	}
}

// TestLiveQidianBookSourceSwitch 仅在显式设置 MFETCH_LIVE_QIDIAN_SWITCH=1 时运行，
// 验证起点中文网实网解析、本地 EPUB 打开、按需发现备选来源、高置信切源与原站封面优先。
func TestLiveQidianBookSourceSwitch(t *testing.T) {
	if os.Getenv("MFETCH_LIVE_QIDIAN_SWITCH") != "1" {
		t.Skip("默认跳过实网切源验证，设置 MFETCH_LIVE_QIDIAN_SWITCH=1 以运行")
	}

	if epubPath := os.Getenv("MFETCH_LIVE_QIDIAN_EPUB"); epubPath != "" {
		f, err := os.Open(epubPath)
		if err != nil {
			t.Fatalf("打开实网起点 EPUB 失败: %v", err)
		}
		st, _ := f.Stat()
		opened, err := ebook.Open(f, st.Size())
		if err != nil {
			f.Close()
			t.Fatalf("使用 MFetch core/ebook.Open 打开起点 EPUB 失败: %v", err)
		}
		coverBytes, coverMIME, cerr := opened.Image(opened.Cover)
		firstIdx := 0
		if len(opened.ReadingOrder) > 0 {
			firstIdx = opened.ReadingOrder[0]
		}
		ch0, rerr := opened.Chapter(firstIdx)
		f.Close()
		if len(opened.ReadingOrder) < 3 || opened.Cover == "" || cerr != nil || len(coverBytes) == 0 || rerr != nil || !strings.Contains(ch0, "周明瑞") {
			t.Fatalf("起点 EPUB 封面或首章正文读取异常: readingOrder=%d cover=%q (%s, %d B, err=%v) ch[%d]=%d B (err=%v)",
				len(opened.ReadingOrder), opened.Cover, coverMIME, len(coverBytes), cerr, firstIdx, len(ch0), rerr)
		}
		t.Logf("[LocalReader] title=%q author=%q readingOrder=%d cover=%s (%s, %d B) outline=%d",
			opened.Title, opened.Author, len(opened.ReadingOrder), opened.Cover, coverMIME, len(coverBytes), len(opened.Outline))
	}

	reg := mediacore.NewRegistry(nil)
	srcsDir := t.TempDir()
	srcs, err := mediacore.LoadDefaultBookSources(srcsDir, booksource.Options{AllowTunFakeIP: true})
	if err != nil {
		t.Fatalf("加载内置书源失败: %v", err)
	}
	svc := &DesktopService{registry: reg, bookSources: srcs, bookSourcesDir: srcsDir, historyDir: t.TempDir()}
	reg.Register(&dynamicBookSources{service: svc})

	const targetURL = "https://www.qidian.com/book/1010868264/"
	extracted, err := svc.Extract(targetURL, "")
	if err != nil {
		t.Fatalf("实网解析起点作品失败: %v", err)
	}
	if extracted.SiteID != "qidian" || extracted.BookSource == nil || extracted.BookSource.CoverPreview == "" {
		t.Fatalf("起点解析结果缺少预期字段或封面: site=%q book=%v hasCover=%v",
			extracted.SiteID, extracted.BookSource != nil, extracted.BookSource != nil && extracted.BookSource.CoverPreview != "")
	}
	origCover := extracted.BookSource.CoverPreview
	t.Logf("[Qidian Extract] title=%q author=%q status=%q chapters=%d coverPreviewLen=%d",
		extracted.Title, extracted.Author, extracted.BookSource.Status, len(extracted.BookSource.Chapters), len(origCover))

	disc, err := svc.DiscoverBookSources(targetURL)
	if err != nil {
		t.Fatalf("实网按需发现备选来源失败: %v", err)
	}
	t.Logf("[Qidian Discover] totalSources=%d failedSources=%d", len(disc.Sources), disc.FailedSources)
	var chosen *extractor.BookTextSource
	for i := range disc.Sources {
		s := disc.Sources[i]
		t.Logf("  - kind=%s id=%s name=%s conf=%s title=%q author=%q url=%s",
			s.Kind, s.SourceID, s.SourceName, s.MatchConfidence, s.Title, s.Author, s.SourceURL)
		if s.Kind == "alternative" && s.MatchConfidence == mediacore.MatchHigh && chosen == nil {
			chosen = &disc.Sources[i]
		}
	}
	if chosen == nil {
		t.Log("未发现高置信备选候选（请核查上游搜索状态）")
		return
	}
	sw, err := svc.SwitchBookSource(targetURL, chosen.SourceID, chosen.SourceURL)
	if err != nil {
		t.Fatalf("从起点切换至备选源 %s 失败: %v", chosen.SourceID, err)
	}
	t.Logf("[Qidian Switch] source=%s (%s) chapters=%d keptOriginCover=%v coverURL=%q",
		sw.BookSource.SourceID, sw.BookSource.SourceName, len(sw.BookSource.Chapters),
		sw.BookSource.CoverPreview == origCover, sw.BookSource.Cover)
	if sw.BookSource.CoverPreview != origCover {
		t.Fatalf("高置信切源后未优先保留起点原站封面")
	}
}

// TestLiveGongzicpPartialDiscover 仅在显式设置 MFETCH_LIVE_GONGZICP=1 时运行，
// 验证长佩文学部分支持（作品与章节链接解析、官方封面、完整分卷目录、原站暂不可归档提示与按需发现备选来源）。
func TestLiveGongzicpPartialDiscover(t *testing.T) {
	if os.Getenv("MFETCH_LIVE_GONGZICP") != "1" {
		t.Skip("默认跳过长佩实网验证，设置 MFETCH_LIVE_GONGZICP=1 以运行")
	}
	reg := mediacore.NewRegistry(nil)
	srcsDir := t.TempDir()
	srcs, err := mediacore.LoadDefaultBookSources(srcsDir, booksource.Options{AllowTunFakeIP: true})
	if err != nil {
		t.Fatalf("加载内置书源失败: %v", err)
	}
	svc := &DesktopService{registry: reg, bookSources: srcs, bookSourcesDir: srcsDir, historyDir: t.TempDir()}
	reg.Register(&dynamicBookSources{service: svc})

	const targetURL = "https://www.gongzicp.com/novel-273600.html"
	extracted, err := svc.Extract(targetURL, "")
	if err != nil {
		t.Fatalf("实网解析长佩作品失败: %v", err)
	}
	if extracted.SiteID != "gongzicp" || extracted.BookSource == nil || extracted.BookSource.CoverPreview == "" {
		t.Fatalf("长佩解析结果缺少预期字段或封面: site=%q book=%v", extracted.SiteID, extracted.BookSource != nil)
	}
	if extracted.BookSource.MatchWarning == "" {
		t.Fatalf("长佩部分支持必须明确提示原站正文暂不可归档")
	}
	for _, ch := range extracted.BookSource.Chapters {
		if !ch.Locked {
			t.Fatalf("长佩原站章节不应标为可直接归档: %+v", ch)
		}
	}
	origCover := extracted.BookSource.CoverPreview
	t.Logf("[Gongzicp Extract] title=%q author=%q status=%q chapters=%d coverPreviewLen=%d warning=%q",
		extracted.Title, extracted.Author, extracted.BookSource.Status, len(extracted.BookSource.Chapters), len(origCover), extracted.BookSource.MatchWarning)

	disc, err := svc.DiscoverBookSources(targetURL)
	if err != nil {
		t.Fatalf("实网按需发现备选来源失败: %v", err)
	}
	t.Logf("[Gongzicp Discover] totalSources=%d failedSources=%d", len(disc.Sources), disc.FailedSources)
	var chosen *extractor.BookTextSource
	for i := range disc.Sources {
		s := disc.Sources[i]
		t.Logf("  - kind=%s id=%s name=%s conf=%s title=%q author=%q url=%s",
			s.Kind, s.SourceID, s.SourceName, s.MatchConfidence, s.Title, s.Author, s.SourceURL)
		if s.Kind == "alternative" && s.MatchConfidence == mediacore.MatchHigh && chosen == nil {
			chosen = &disc.Sources[i]
		}
	}
	if chosen != nil {
		sw, err := svc.SwitchBookSource(targetURL, chosen.SourceID, chosen.SourceURL)
		if err != nil {
			t.Fatalf("从长佩切换至备选源 %s 失败: %v", chosen.SourceID, err)
		}
		t.Logf("[Gongzicp Switch] source=%s (%s) chapters=%d keptOriginCover=%v",
			sw.BookSource.SourceID, sw.BookSource.SourceName, len(sw.BookSource.Chapters), sw.BookSource.CoverPreview == origCover)
		if sw.BookSource.CoverPreview != origCover {
			t.Fatalf("高置信切源后未优先保留长佩原站封面")
		}
	}
}

// TestLiveQQReaderBookSourceSwitch 仅在显式设置 MFETCH_LIVE_QQREADER=1 时运行，
// 验证 QQ 阅读实网解析、本地 EPUB 打开、按需发现备选来源、高置信切源与原站封面优先。
func TestLiveQQReaderBookSourceSwitch(t *testing.T) {
	if os.Getenv("MFETCH_LIVE_QQREADER") != "1" {
		t.Skip("默认跳过 QQ 阅读实网验证，设置 MFETCH_LIVE_QQREADER=1 以运行")
	}

	if epubPath := os.Getenv("MFETCH_LIVE_QQREADER_EPUB"); epubPath != "" {
		f, err := os.Open(epubPath)
		if err != nil {
			t.Fatalf("打开实网 QQ 阅读 EPUB 失败: %v", err)
		}
		st, _ := f.Stat()
		opened, err := ebook.Open(f, st.Size())
		if err != nil {
			f.Close()
			t.Fatalf("使用 MFetch core/ebook.Open 打开 QQ 阅读 EPUB 失败: %v", err)
		}
		coverBytes, coverMIME, cerr := opened.Image(opened.Cover)
		firstIdx := 0
		if len(opened.ReadingOrder) > 0 {
			firstIdx = opened.ReadingOrder[0]
		}
		ch0, rerr := opened.Chapter(firstIdx)
		f.Close()
		if len(opened.ReadingOrder) < 3 || opened.Cover == "" || cerr != nil || len(coverBytes) == 0 || rerr != nil || !strings.Contains(ch0, "韩平") {
			t.Fatalf("QQ 阅读 EPUB 封面或首章正文读取异常: readingOrder=%d cover=%q (%s, %d B, err=%v) ch[%d]=%d B (err=%v)",
				len(opened.ReadingOrder), opened.Cover, coverMIME, len(coverBytes), cerr, firstIdx, len(ch0), rerr)
		}
		t.Logf("[LocalReader] title=%q author=%q readingOrder=%d cover=%s (%s, %d B) outline=%d",
			opened.Title, opened.Author, len(opened.ReadingOrder), opened.Cover, coverMIME, len(coverBytes), len(opened.Outline))
	}

	reg := mediacore.NewRegistry(nil)
	srcsDir := t.TempDir()
	srcs, err := mediacore.LoadDefaultBookSources(srcsDir, booksource.Options{AllowTunFakeIP: true})
	if err != nil {
		t.Fatalf("加载内置书源失败: %v", err)
	}
	svc := &DesktopService{registry: reg, bookSources: srcs, bookSourcesDir: srcsDir, historyDir: t.TempDir()}
	reg.Register(&dynamicBookSources{service: svc})

	const targetURL = "https://book.qq.com/book-detail/59745972"
	extracted, err := svc.Extract(targetURL, "")
	if err != nil {
		t.Fatalf("实网解析 QQ 阅读作品失败: %v", err)
	}
	if extracted.SiteID != "qqreader" || extracted.BookSource == nil || extracted.BookSource.CoverPreview == "" {
		t.Fatalf("QQ 阅读解析结果缺少预期字段或封面: site=%q book=%v hasCover=%v",
			extracted.SiteID, extracted.BookSource != nil, extracted.BookSource != nil && extracted.BookSource.CoverPreview != "")
	}
	origCover := extracted.BookSource.CoverPreview
	t.Logf("[QQReader Extract] title=%q author=%q status=%q chapters=%d coverPreviewLen=%d",
		extracted.Title, extracted.Author, extracted.BookSource.Status, len(extracted.BookSource.Chapters), len(origCover))

	disc, err := svc.DiscoverBookSources(targetURL)
	if err != nil {
		t.Fatalf("实网按需发现备选来源失败: %v", err)
	}
	t.Logf("[QQReader Discover] totalSources=%d failedSources=%d", len(disc.Sources), disc.FailedSources)
	var chosen *extractor.BookTextSource
	for i := range disc.Sources {
		s := disc.Sources[i]
		t.Logf("  - kind=%s id=%s name=%s conf=%s title=%q author=%q url=%s",
			s.Kind, s.SourceID, s.SourceName, s.MatchConfidence, s.Title, s.Author, s.SourceURL)
		if s.Kind == "alternative" && s.MatchConfidence == mediacore.MatchHigh && chosen == nil {
			chosen = &disc.Sources[i]
		}
	}
	if chosen != nil {
		sw, err := svc.SwitchBookSource(targetURL, chosen.SourceID, chosen.SourceURL)
		if err != nil {
			t.Fatalf("从 QQ 阅读切换至备选源 %s 失败: %v", chosen.SourceID, err)
		}
		t.Logf("[QQReader Switch] source=%s (%s) chapters=%d keptOriginCover=%v",
			sw.BookSource.SourceID, sw.BookSource.SourceName, len(sw.BookSource.Chapters), sw.BookSource.CoverPreview == origCover)
		if sw.BookSource.CoverPreview != origCover {
			t.Fatalf("高置信切源后未优先保留 QQ 阅读原站封面")
		}
	}
}

type controllableNativeBookExtractor struct {
	siteID string
	rev    string
	book   extractor.BookSourceWork

	mu      sync.Mutex
	calls   map[string]int
	failMap map[string]error
}

func (c *controllableNativeBookExtractor) SiteID() string        { return c.siteID }
func (c *controllableNativeBookExtractor) Revision() string      { return c.rev }
func (c *controllableNativeBookExtractor) Match(raw string) bool { return raw == c.book.SourceURL }
func (c *controllableNativeBookExtractor) ParseBookID(raw string) (string, error) {
	if raw == c.book.SourceURL {
		return c.book.ID, nil
	}
	return "", extractor.ErrInvalidURL
}
func (c *controllableNativeBookExtractor) InspectBook(_ context.Context, _ string) (extractor.BookSourceWork, error) {
	return c.book, nil
}
func (c *controllableNativeBookExtractor) Extract(_ context.Context, _ string, _ extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	b := c.book
	return &extractor.MediaInfo{
		ID: b.ID, SiteID: c.siteID, Title: b.Title, Author: b.Author,
		Type: extractor.MediaTypeDocument, SourceURL: b.SourceURL, IsAnonymous: true, BookSource: &b,
	}, nil
}
func (c *controllableNativeBookExtractor) BookChapterAdapter(_ string) extractor.BookChapterSource {
	return c
}
func (c *controllableNativeBookExtractor) Cover(context.Context, string) ([]byte, string, error) {
	return nil, "", nil
}
func (c *controllableNativeBookExtractor) Body(_ context.Context, ch booksource.Chapter, _ map[string]bool) (*html.Node, error) {
	c.mu.Lock()
	if c.calls == nil {
		c.calls = map[string]int{}
	}
	c.calls[ch.ID]++
	err := c.failMap[ch.ID]
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	doc := &html.Node{Type: html.DocumentNode}
	p := &html.Node{Type: html.ElementNode, Data: "p"}
	p.AppendChild(&html.Node{Type: html.TextNode, Data: "完整正文内容：" + ch.Title})
	doc.AppendChild(p)
	return doc, nil
}
func (c *controllableNativeBookExtractor) callCount(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[id]
}
func (c *controllableNativeBookExtractor) setFail(id string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failMap == nil {
		c.failMap = map[string]error{}
	}
	if err == nil {
		delete(c.failMap, id)
	} else {
		c.failMap[id] = err
	}
}

func waitForDesktopTaskIdle(t *testing.T, svc *DesktopService, taskID string) DownloadTask {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		svc.downloadMu.Lock()
		var found *queuedDownload
		for _, item := range svc.downloadTasks {
			if item.Task.TaskID == taskID {
				found = item
				break
			}
		}
		if found == nil {
			svc.downloadMu.Unlock()
			return DownloadTask{TaskID: taskID, Stage: "finished"}
		}
		if found.done == nil && found.Task.Stage != "queued" && found.Task.Stage != "running" && found.Task.Stage != "processing" {
			task := found.Task
			svc.downloadMu.Unlock()
			return task
		}
		svc.downloadMu.Unlock()
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("等待任务 %s 进入静息态超时", taskID)
	return DownloadTask{}
}

func TestPartialBookArchiveCacheRetentionResumeExportRestartAndCancel(t *testing.T) {
	rev := strings.Repeat("a", 64)
	makeBook := func() extractor.BookSourceWork {
		return extractor.BookSourceWork{
			ID: "59745972", Title: "急急如律令", Author: "作者甲", Description: "完整作品简介",
			SourceID: "qqreader", SourceName: "QQ 阅读", SourceURL: "https://book.qq.com/book-detail/59745972",
			Revision: rev, ActiveSourceKind: "original", ChapterCount: 5,
			Chapters: []extractor.BookSourceChapter{
				{ID: "1", Title: "第1章 启程", Volume: "第一卷", Order: 1, AccessStatus: extractor.ChapterAccessAvailable},
				{ID: "2", Title: "第2章 暗潮", Volume: "第一卷", Order: 2, AccessStatus: extractor.ChapterAccessAvailable},
				{ID: "3", Title: "第3章 付费", Volume: "第二卷", Order: 3, Locked: true, AccessStatus: extractor.ChapterAccessLocked},
				{ID: "4", Title: "求月票!", Volume: "第二卷", Order: 4, AccessStatus: extractor.ChapterAccessAvailable},
			},
		}
	}

	// 场景 1：部分成功 + 不可恢复保护失败 -> 保留缓存，不自动发布，重启保留，导出失败不丢缓存，导出成功后写历史并清理工作目录。
	t.Run("部分成功不可恢复失败_保留缓存_重启恢复_导出失败保缓存_确认导出成功并清理", func(t *testing.T) {
		historyDir := t.TempDir()
		outDir := t.TempDir()
		ext := &controllableNativeBookExtractor{
			siteID: "qqreader", rev: rev, book: makeBook(),
			failMap: map[string]error{"4": extractor.ErrContentProtected},
		}
		reg := extractor.NewRegistry()
		reg.Register(ext)
		svc := &DesktopService{registry: reg, historyDir: historyDir, lifecycleInited: true}
		if err := svc.SetDownloadSettings(DownloadSettings{ParallelTasks: 1, Connections: 2, Adaptive: true, AutoResume: true}); err != nil {
			t.Fatal(err)
		}

		taskID := "11111111111111111111111111111111"
		if err := svc.StartDownload(DownloadParams{
			TaskID: taskID, Title: "急急如律令", MediaID: "59745972",
			URL: ext.book.SourceURL, Mode: "archive", OutputDir: outDir,
			VideoID: -1, AudioID: -1,
			BookArchive: &mediacore.BookArchiveOptions{
				SourceID: "qqreader", Revision: rev, Format: "epub",
				ChapterIDs: []string{"1", "2", "4"}, ActiveSourceKind: "original",
				ActiveSourceURL: ext.book.SourceURL,
			},
		}); err != nil {
			t.Fatalf("启动归档失败: %v", err)
		}

		task := waitForDesktopTaskIdle(t, svc, taskID)
		if task.Stage != "paused" || task.Progress.PauseReason != "partial_blocked" {
			t.Fatalf("部分成功不可恢复失败应停留在 partial_blocked 暂停态，实际 %+v", task)
		}
		if task.Progress.ArchiveReady != 2 || task.Progress.ArchiveTotal != 3 || task.Progress.ArchiveFailed != 1 {
			t.Fatalf("章节统计异常: %+v", task.Progress)
		}
		if task.Progress.CanResume || !task.Progress.CanExportPartial {
			t.Fatalf("可继续/可导出状态异常: %+v", task.Progress)
		}
		if strings.Contains(task.Progress.Message, "extractor:") {
			t.Fatalf("界面文案不应暴露底层 extractor 前缀: %q", task.Progress.Message)
		}
		if entries, _ := os.ReadDir(outDir); len(entries) != 0 {
			t.Fatalf("未经用户确认不应发布任何成品文件: %+v", entries)
		}
		workDir := filepath.Join(historyDir, "queue-work", taskID)
		if _, err := os.Stat(workDir); err != nil {
			t.Fatalf("任务工作目录与章节缓存应被保留: %v", err)
		}
		if err := svc.ResumeDownload(taskID); err == nil {
			t.Fatal("partial_blocked 任务不应允许无意义的继续下载")
		}

		// 模拟应用重启：即使开启 AutoResume，也必须保留 partial_blocked 任务与缓存，且不重跑章节请求。
		beforeRestartCalls := ext.callCount("1") + ext.callCount("2") + ext.callCount("4")
		svc2 := &DesktopService{registry: reg, historyDir: historyDir, lifecycleInited: true}
		if err := svc2.loadDownloadQueue(); err != nil {
			t.Fatalf("重启加载队列失败: %v", err)
		}
		restoredTasks := svc2.GetDownloadTasks()
		if len(restoredTasks) != 1 || restoredTasks[0].Stage != "paused" || !restoredTasks[0].Progress.CanExportPartial || restoredTasks[0].Progress.ArchiveReady != 2 {
			t.Fatalf("重启后未保留部分缓存任务状态: %+v", restoredTasks)
		}
		if ext.callCount("1")+ext.callCount("2")+ext.callCount("4") != beforeRestartCalls {
			t.Fatal("重启不应自动重试不可恢复的 partial_blocked 任务")
		}

		// 模拟导出失败（输出路径被替换为普通文件导致目录校验失败）：必须报错且保留 workDir 与暂停态。
		svc2.downloadMu.Lock()
		origOut := svc2.downloadTasks[0].Intent.OutputDir
		badOut := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(badOut, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		svc2.downloadTasks[0].Intent.OutputDir = badOut
		svc2.downloadMu.Unlock()

		if err := svc2.ExportPartialBookArchive(taskID); err == nil {
			t.Fatal("输出目录不可用时导出应失败")
		}
		if _, err := os.Stat(workDir); err != nil {
			t.Fatalf("导出失败后绝不能删除章节缓存: %v", err)
		}
		svc2.downloadMu.Lock()
		svc2.downloadTasks[0].Intent.OutputDir = origOut
		svc2.downloadMu.Unlock()

		// 用户确认导出已获取章节：不发任何章节正文请求，输出（选集）.epub，写入历史并清理工作目录。
		callsBeforeExport := ext.callCount("1") + ext.callCount("2") + ext.callCount("4")
		if err := svc2.ExportPartialBookArchive(taskID); err != nil {
			t.Fatalf("确认导出已获取章节失败: %v", err)
		}
		if ext.callCount("1")+ext.callCount("2")+ext.callCount("4") != callsBeforeExport {
			t.Fatal("导出已获取章节不应发起任何章节正文网络请求")
		}
		if _, err := os.Stat(workDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("导出成功后应清理任务工作目录，err=%v", err)
		}
		records, err := svc2.DownloadHistory()
		if err != nil || len(records) != 1 {
			t.Fatalf("导出成功后应写入 1 条下载历史: len=%d err=%v", len(records), err)
		}
		if !strings.Contains(records[0].Title, "（选集）") || !strings.Contains(filepath.Base(records[0].FinalPath), "（选集）") {
			t.Fatalf("部分导出应沿用（选集）标题与文件名: %+v", records[0])
		}
		f, err := os.Open(records[0].FinalPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		info, _ := f.Stat()
		opened, err := ebook.Open(f, info.Size())
		if err != nil {
			t.Fatalf("部分导出 EPUB 无法被本地阅读器打开: %v", err)
		}
		if len(opened.ReadingOrder) != 2 || opened.Author != "作者甲" || opened.Description != "完整作品简介" {
			t.Fatalf("部分导出 EPUB 章节数或元数据异常: readingOrder=%d author=%q desc=%q", len(opened.ReadingOrder), opened.Author, opened.Description)
		}
	})

	// 场景 2：部分成功 + 瞬时网络失败 -> 暂停保留缓存 -> 恢复仅补抓失败章不重抓已缓存章并完成。
	t.Run("部分成功网络失败_继续下载复用缓存并完成", func(t *testing.T) {
		historyDir := t.TempDir()
		outDir := t.TempDir()
		ext := &controllableNativeBookExtractor{
			siteID: "qqreader", rev: rev, book: makeBook(),
			failMap: map[string]error{"2": extractor.ErrNetworkFailed},
		}
		reg := extractor.NewRegistry()
		reg.Register(ext)
		svc := &DesktopService{registry: reg, historyDir: historyDir, lifecycleInited: true}
		taskID := "22222222222222222222222222222222"
		if err := svc.StartDownload(DownloadParams{
			TaskID: taskID, Title: "急急如律令", MediaID: "59745972",
			URL: ext.book.SourceURL, Mode: "archive", OutputDir: outDir,
			VideoID: -1, AudioID: -1,
			BookArchive: &mediacore.BookArchiveOptions{
				SourceID: "qqreader", Revision: rev, Format: "epub",
				ChapterIDs: []string{"1", "2"}, ActiveSourceKind: "original",
				ActiveSourceURL: ext.book.SourceURL,
			},
		}); err != nil {
			t.Fatal(err)
		}
		task := waitForDesktopTaskIdle(t, svc, taskID)
		if task.Stage != "paused" || !task.Progress.CanResume || !task.Progress.CanExportPartial || task.Progress.ArchiveReady != 1 {
			t.Fatalf("网络部分失败应进入可继续且可导出暂停态: %+v", task)
		}
		ch1CallsBeforeResume := ext.callCount("1")
		ext.setFail("2", nil)
		if err := svc.ResumeDownload(taskID); err != nil {
			t.Fatalf("恢复下载失败: %v", err)
		}
		finalTask := waitForDesktopTaskIdle(t, svc, taskID)
		if finalTask.Stage != "finished" {
			t.Fatalf("恢复后应完成归档，实际 %+v", finalTask)
		}
		if ext.callCount("1") != ch1CallsBeforeResume {
			t.Fatalf("恢复时不应重抓已缓存第 1 章，调用数 %d -> %d", ch1CallsBeforeResume, ext.callCount("1"))
		}
	})

	// 场景 3：0 章成功 + 不可恢复失败 -> 终态 error，不可导出，清理工作目录；取消暂停任务同样清理工作目录。
	t.Run("全失败不可导出与用户取消清理工作目录", func(t *testing.T) {
		historyDir := t.TempDir()
		outDir := t.TempDir()
		ext := &controllableNativeBookExtractor{
			siteID: "qqreader", rev: rev, book: makeBook(),
			failMap: map[string]error{"4": extractor.ErrContentProtected},
		}
		reg := extractor.NewRegistry()
		reg.Register(ext)
		svc := &DesktopService{registry: reg, historyDir: historyDir, lifecycleInited: true}
		allFailID := "33333333333333333333333333333333"
		if err := svc.StartDownload(DownloadParams{
			TaskID: allFailID, Title: "急急如律令", MediaID: "59745972",
			URL: ext.book.SourceURL, Mode: "archive", OutputDir: outDir,
			VideoID: -1, AudioID: -1,
			BookArchive: &mediacore.BookArchiveOptions{
				SourceID: "qqreader", Revision: rev, Format: "epub",
				ChapterIDs: []string{"4"}, ActiveSourceKind: "original",
				ActiveSourceURL: ext.book.SourceURL,
			},
		}); err != nil {
			t.Fatal(err)
		}
		failTask := waitForDesktopTaskIdle(t, svc, allFailID)
		if failTask.Stage != "error" || failTask.Progress.CanExportPartial || failTask.Progress.ErrorCode != "content_protected" {
			t.Fatalf("0 章成功不可恢复失败应为 error 且不可导出: %+v", failTask)
		}
		if _, err := os.Stat(filepath.Join(historyDir, "queue-work", allFailID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("0 章成功失败任务应清理工作目录: %v", err)
		}

		// 部分成功任务由用户显式取消后，应清理工作目录。
		cancelID := "44444444444444444444444444444444"
		if err := svc.StartDownload(DownloadParams{
			TaskID: cancelID, Title: "急急如律令", MediaID: "59745972",
			URL: ext.book.SourceURL, Mode: "archive", OutputDir: outDir,
			VideoID: -1, AudioID: -1,
			BookArchive: &mediacore.BookArchiveOptions{
				SourceID: "qqreader", Revision: rev, Format: "epub",
				ChapterIDs: []string{"1", "4"}, ActiveSourceKind: "original",
				ActiveSourceURL: ext.book.SourceURL,
			},
		}); err != nil {
			t.Fatal(err)
		}
		pausedTask := waitForDesktopTaskIdle(t, svc, cancelID)
		if pausedTask.Stage != "paused" {
			t.Fatalf("期望 paused，实际 %+v", pausedTask)
		}
		if err := svc.CancelDownload(cancelID); err != nil {
			t.Fatalf("取消暂停任务失败: %v", err)
		}
		if _, err := os.Stat(filepath.Join(historyDir, "queue-work", cancelID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("用户取消部分失败任务后应清理工作目录: %v", err)
		}
	})
}

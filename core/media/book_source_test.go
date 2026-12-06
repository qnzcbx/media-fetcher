package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

type mockRoundTripper func(*http.Request) (*http.Response, error)

func (f mockRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockHTTPResponse(req *http.Request, status int, ct, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{ct}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func TestClassifyWorkMatchAndNormalization(t *testing.T) {
	origin := extractor.BookWorkOrigin{Title: "戏神", Author: "三九音域"}
	if conf, _ := ClassifyWorkMatch(origin, "戏神", "三九音域"); conf != MatchHigh {
		t.Fatalf("同名同作者应为 high，实际 %q", conf)
	}
	if conf, _ := ClassifyWorkMatch(origin, "戏神（精校版）", "三九音域"); conf != MatchHigh {
		t.Fatalf("带版本后缀同作者应为 high，实际 %q", conf)
	}
	if conf, note := ClassifyWorkMatch(origin, "戏神", "他人作者"); conf != MatchMismatch || !strings.Contains(note, "作者不同") {
		t.Fatalf("同名异作者应为 mismatch，实际 %q %q", conf, note)
	}
	if conf, note := ClassifyWorkMatch(origin, "戏神", ""); conf != MatchInsufficient || !strings.Contains(note, "缺少作者") {
		t.Fatalf("缺少作者应为 insufficient，实际 %q %q", conf, note)
	}
	if conf, _ := ClassifyWorkMatch(origin, "完全无关作品", "三九音域"); conf != MatchUnrelated {
		t.Fatalf("无关书名应为 unrelated，实际 %q", conf)
	}
}

func TestDiscoverAlternativesIsolationAndInspectAlternate(t *testing.T) {
	dir := t.TempDir()
	spaRule := `{
		"id":"spa-good","name":"开放动态源","edition":"公开版",
		"base":"https://spa.example","bookPath":"/","bookFragment":"^/book/(?P<bookId>[0-9]+)/?$",
		"dataFormat":"json","bookApi":"/api/book/{bookId}","tocApi":"/api/toc/{bookId}","chapterApi":"/api/ch/{bookId}/{chapterId}",
		"title":"book.title","author":"book.author","entries":"chapters","chapterId":"id","chapterTitle":"title","body":"content",
		"search":{"url":"/api/search?q={query}","format":"json","results":"items","title":"title","author":"author","id":"id","urlTemplate":"/#/book/{id}/"}
	}`
	failRule := `{
		"id":"fail-src","name":"故障书源","base":"https://fail.example","bookPath":"/b/[0-9]+",
		"title":"h1","entries":"li","chapterLink":"a","body":"article",
		"search":{"url":"/search?q={query}","format":"json","results":"items","title":"title","link":"url"}
	}`
	disabledRule := `{
		"id":"disabled-src","name":"已停用书源","base":"https://off.example","bookPath":"/b/[0-9]+",
		"title":"h1","entries":"li","chapterLink":"a","body":"article",
		"search":{"url":"/search?q={query}","format":"json","results":"items","title":"title","link":"url"}
	}`
	for name, content := range map[string]string{
		"spa-good.json":     spaRule,
		"fail-src.json":     failRule,
		"disabled-src.json": disabledRule,
		".state.json":       `{"disabled":["disabled-src"]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	disabledHit := false
	rt := mockRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "off.example":
			disabledHit = true
			return mockHTTPResponse(req, 200, "application/json", `{"items":[]}`), nil
		case "fail.example":
			return mockHTTPResponse(req, 500, "text/plain", "boom"), nil
		case "spa.example":
			switch req.URL.Path {
			case "/api/search":
				return mockHTTPResponse(req, 200, "application/json", `{"items":[
					{"id":"202","title":"星海纪元","author":"另一作者"},
					{"id":"101","title":"星海纪元","author":"甲乙"},
					{"id":"303","title":"毫不相干","author":"甲乙"}
				]}`), nil
			case "/api/book/101":
				return mockHTTPResponse(req, 200, "application/json", `{"book":{"title":"星海纪元","author":"甲乙"}}`), nil
			case "/api/toc/101":
				return mockHTTPResponse(req, 200, "application/json", `{"chapters":[{"id":"1","title":"第一章 启航"},{"id":"2","title":"第二章 跃迁"}]}`), nil
			case "/api/book/202":
				return mockHTTPResponse(req, 200, "application/json", `{"book":{"title":"星海纪元","author":"另一作者"}}`), nil
			case "/api/toc/202":
				return mockHTTPResponse(req, 200, "application/json", `{"chapters":[{"id":"9","title":"异版本第一章"}]}`), nil
			}
		}
		return mockHTTPResponse(req, 404, "text/plain", "not found"), nil
	})

	srcs, err := LoadBookSourcesWithOptions(dir, booksource.Options{Transport: rt})
	if err != nil {
		t.Fatal(err)
	}
	if !srcs.HasSearchable("fanqie") {
		t.Fatal("存在启用的可搜索书源时 HasSearchable 应为 true")
	}
	if srcs.Match("https://off.example/b/1") {
		t.Fatal("已停用书源不应参与链接匹配")
	}

	origin := extractor.BookWorkOrigin{
		SiteID: "fanqie", WorkID: "999", Title: "星海纪元", Author: "甲乙",
		SourceURL: "https://fanqienovel.com/page/999", SourceName: "番茄小说", ChapterCount: 5,
	}
	found, failed := srcs.DiscoverAlternatives(t.Context(), origin, "fanqie")
	if disabledHit {
		t.Fatal("已停用书源不应被查询")
	}
	if failed != 1 {
		t.Fatalf("应统计 1 个失败书源，实际 %d", failed)
	}
	if len(found) != 2 {
		t.Fatalf("应返回 2 个候选（过滤无关结果），实际 %+v", found)
	}
	if found[0].MatchConfidence != MatchHigh || found[0].SourceURL != "https://spa.example/#/book/101/" {
		t.Fatalf("高置信候选应排在首位: %+v", found[0])
	}
	if found[1].MatchConfidence != MatchMismatch || found[1].SourceURL != "https://spa.example/#/book/202/" {
		t.Fatalf("同名异作者应标为 mismatch: %+v", found[1])
	}

	// 切换至发现的高置信候选，必须重新加载该书源真实目录。
	switched, err := srcs.InspectAlternate(t.Context(), origin, "fanqie", strings.Repeat("1", 64), "spa-good", "https://spa.example/#/book/101/")
	if err != nil {
		t.Fatalf("切换至发现的备选源失败: %v", err)
	}
	if len(switched.Chapters) != 2 || switched.Chapters[0].Title != "第一章 启航" || switched.MatchWarning != "" {
		t.Fatalf("切换后目录或警告异常: %+v", switched)
	}

	// 切换至同名异作者候选，必须给出显式差异提示。
	diffSwitched, err := srcs.InspectAlternate(t.Context(), origin, "fanqie", strings.Repeat("1", 64), "spa-good", "https://spa.example/#/book/202/")
	if err != nil {
		t.Fatalf("切换至异作者候选失败: %v", err)
	}
	if !strings.Contains(diffSwitched.MatchWarning, "作者与原始平台不一致") {
		t.Fatalf("切换至同名异作者时缺少差异告警: %q", diffSwitched.MatchWarning)
	}

	// 停用书源拒绝切换。
	if _, err := srcs.InspectAlternate(t.Context(), origin, "fanqie", strings.Repeat("1", 64), "disabled-src", "https://off.example/b/1"); err == nil {
		t.Fatal("已停用书源不应允许切换")
	}

	// 已取消的上下文应立即结束发现，不发多余请求。
	cctx, cancel := context.WithCancel(t.Context())
	cancel()
	cancelledFound, _ := srcs.DiscoverAlternatives(cctx, origin, "fanqie")
	if len(cancelledFound) != 0 {
		t.Fatalf("取消后不应返回候选: %+v", cancelledFound)
	}
}

type concurrentStubBook struct {
	revision string
	mu       sync.Mutex
	calls    []string
	failMap  map[string]error
	delayMap map[string]time.Duration
}

func (s *concurrentStubBook) Revision() string        { return s.revision }
func (s *concurrentStubBook) ArchiveConcurrency() int { return 3 }
func (s *concurrentStubBook) Cover(context.Context, string) ([]byte, string, error) {
	return nil, "", nil
}
func (s *concurrentStubBook) Body(_ context.Context, ch booksource.Chapter, _ map[string]bool) (*html.Node, error) {
	if d := s.delayMap[ch.ID]; d > 0 {
		time.Sleep(d)
	}
	s.mu.Lock()
	s.calls = append(s.calls, ch.ID)
	s.mu.Unlock()
	if err := s.failMap[ch.ID]; err != nil {
		return nil, err
	}
	node := &html.Node{Type: html.DocumentNode}
	node.AppendChild(&html.Node{Type: html.TextNode, Data: "正文内容：" + ch.Title})
	return node, nil
}

func TestArchiveBookNonContiguousSelectionAndRealCatalogFailureOrder(t *testing.T) {
	book := booksource.Book{
		ID: "qq-59745972", SourceID: "qqreader", SourceURL: "https://book.qq.com/book-detail/59745972",
		Title: "急急如律令", Author: "作者甲", Description: "示例简介", ChapterCount: 6,
		Chapters: []booksource.Chapter{
			{ID: "1", Title: "第1章 开端", Volume: "第一卷", Order: 1, AccessStatus: extractor.ChapterAccessAvailable},
			{ID: "2", Title: "第2章 付费", Volume: "第一卷", Order: 2, Locked: true, AccessStatus: extractor.ChapterAccessLocked},
			{ID: "3", Title: "第3章 免费续章", Volume: "第一卷", Order: 3, AccessStatus: extractor.ChapterAccessAvailable},
			{ID: "4", Title: "求月票!", Volume: "第二卷", Order: 65, AccessStatus: extractor.ChapterAccessAvailable},
			{ID: "5", Title: "第5章 付费二", Volume: "第二卷", Order: 66, Locked: true, AccessStatus: extractor.ChapterAccessLocked},
			{ID: "6", Title: "抱歉，请假睡觉。", Volume: "第二卷", Order: 70, AccessStatus: extractor.ChapterAccessAvailable},
		},
	}

	// 1. 非连续选章（1, 3）：请求真实章节 ID 并按原目录顺序归档为选集。
	okSrc := &concurrentStubBook{revision: "r1"}
	out := t.TempDir()
	path, err := ArchiveBookSource(t.Context(), okSrc, book, []string{"1", "3"}, out, "epub", nil)
	if err != nil {
		t.Fatalf("非连续选章归档失败: %v", err)
	}
	if !strings.Contains(filepath.Base(path), "（选集）") {
		t.Fatalf("非全本选章应生成（选集）文件名，实际 %q", filepath.Base(path))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := ebook.Open(strings.NewReader(string(raw)), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded.Outline) != 3 ||
		decoded.Outline[0].Title != "第一卷" || decoded.Outline[0].Level != 1 ||
		decoded.Outline[1].Title != "第1章 开端" || decoded.Outline[2].Title != "第3章 免费续章" {
		t.Fatalf("非连续选章顺序或卷结构异常: %+v", decoded.Outline)
	}

	// 2. 并发失败乱序返回时：仍应报告目录顺序最早的失败章节（order=65《求月票!》），
	// 且绝不伪造「第 3 章《求月票!》」或「第 65 章《求月票!》」。
	failSrc := &concurrentStubBook{
		revision: "r1",
		failMap: map[string]error{
			"4": extractor.ErrContentProtected,
			"6": extractor.ErrContentProtected,
		},
		delayMap: map[string]time.Duration{
			"4": 40 * time.Millisecond,
			"6": 0,
		},
	}
	workDir := t.TempDir()
	ctx := downloader.WithWorkspace(t.Context(), workDir)
	published, err := ArchiveBookSource(ctx, failSrc, book, []string{"1", "3", "4", "6"}, out, "epub", nil)
	if err == nil || published != "" {
		t.Fatalf("存在失败章节时不应直接发布成品: path=%q err=%v", published, err)
	}
	var bf *BookArchiveFailure
	if !errors.As(err, &bf) {
		t.Fatalf("期望 *BookArchiveFailure，实际 %T: %v", err, err)
	}
	if bf.Ready != 2 || bf.Total != 4 || bf.Failed != 2 || bf.UnrecoverableCount != 2 || bf.Retryable {
		t.Fatalf("失败统计异常: %+v", bf)
	}
	if bf.FirstChapterOrder != 65 || bf.FirstChapterTitle != "求月票!" {
		t.Fatalf("首个失败章节应为目录第 65 项《求月票!》，实际 order=%d title=%q", bf.FirstChapterOrder, bf.FirstChapterTitle)
	}
	if strings.Contains(bf.Error(), "第 3 章") || strings.Contains(bf.Error(), "第 65 章") {
		t.Fatalf("错误文案不应为公告虚构「第 X 章」前缀: %s", bf.Error())
	}
	if !strings.Contains(bf.UserMessage(), "已获取 2 / 4 章") || strings.Contains(bf.UserMessage(), "extractor:") {
		t.Fatalf("用户文案应简洁可读且无底层前缀: %q", bf.UserMessage())
	}

	// 3. 显式调用 ExportCachedBookArchive：不发任何章节正文请求，仅输出已缓存的 2 章且保留原顺序与卷结构。
	callsBeforeExport := len(failSrc.calls)
	exportedPath, exportedCount, err := ExportCachedBookArchive(ctx, failSrc, book, []string{"1", "3", "4", "6"}, out, "epub", nil)
	if err != nil {
		t.Fatalf("导出已获取章节失败: %v", err)
	}
	if exportedCount != 2 {
		t.Fatalf("应导出 2 章，实际 %d", exportedCount)
	}
	if len(failSrc.calls) != callsBeforeExport {
		t.Fatalf("导出已获取章节不应触发任何章节正文网络请求，调用从 %d 增至 %d", callsBeforeExport, len(failSrc.calls))
	}
	if !strings.Contains(filepath.Base(exportedPath), "（选集）") {
		t.Fatalf("部分导出应使用（选集）命名: %q", filepath.Base(exportedPath))
	}
	expRaw, err := os.ReadFile(exportedPath)
	if err != nil {
		t.Fatal(err)
	}
	expBook, err := ebook.Open(strings.NewReader(string(expRaw)), int64(len(expRaw)))
	if err != nil {
		t.Fatalf("部分导出 EPUB 无法被阅读器打开: %v", err)
	}
	if len(expBook.Outline) != 3 ||
		expBook.Outline[0].Title != "第一卷" || expBook.Outline[0].Level != 1 ||
		expBook.Outline[1].Title != "第1章 开端" || expBook.Outline[2].Title != "第3章 免费续章" {
		t.Fatalf("部分导出目录应仅含已获取章节并保序与分卷: %+v", expBook.Outline)
	}
	if expBook.Description != "示例简介" || expBook.Author != "作者甲" {
		t.Fatalf("部分导出应保留原简介与作者: %+v", expBook)
	}
}

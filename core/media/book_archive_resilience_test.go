package media

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/html"

	"media-fetcher/core/booksource"
	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
)

type faultStubSource struct {
	revision    string
	concurrency int
	mu          sync.Mutex
	calls       map[string]int
	handler     func(ctx context.Context, ch booksource.Chapter, attempt int) (*html.Node, error)
}

func (s *faultStubSource) Revision() string        { return s.revision }
func (s *faultStubSource) ArchiveConcurrency() int { return s.concurrency }
func (s *faultStubSource) Cover(context.Context, string) ([]byte, string, error) {
	return nil, "", nil
}
func (s *faultStubSource) Body(ctx context.Context, ch booksource.Chapter, _ map[string]bool) (*html.Node, error) {
	s.mu.Lock()
	if s.calls == nil {
		s.calls = make(map[string]int)
	}
	s.calls[ch.ID]++
	n := s.calls[ch.ID]
	s.mu.Unlock()
	if s.handler != nil {
		return s.handler(ctx, ch, n)
	}
	return buildParagraphDoc([]string{"正文内容：" + ch.Title}), nil
}
func (s *faultStubSource) callCount(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[id]
}

func makeTestBook(n int) (booksource.Book, []string) {
	chapters := make([]booksource.Chapter, n)
	ids := make([]string, n)
	for i := range n {
		id := fmt.Sprintf("ch_%04d", i+1)
		ids[i] = id
		chapters[i] = booksource.Chapter{
			ID:           id,
			Title:        fmt.Sprintf("第%d章 测试标题", i+1),
			Volume:       fmt.Sprintf("第%d卷", i/500+1),
			Order:        i + 1,
			AccessStatus: extractor.ChapterAccessAvailable,
		}
	}
	return booksource.Book{
		ID:           "work-fault",
		Title:        "故障注入测试作品",
		Author:       "测试作者",
		SourceID:     "test-src",
		SourceName:   "可控测试源",
		SourceURL:    "https://test.example/book/1",
		Language:     "zh-CN",
		ChapterCount: n,
		Chapters:     chapters,
	}, ids
}

// TestBookArchiveFaultInjectionSuite 覆盖瞬时重试、局部失败隔离、断网熔断、Retry-After、取消、缓存损坏与目录/文件名冲突。
func TestBookArchiveFaultInjectionSuite(t *testing.T) {
	t.Run("单章首次失败重试后恢复完成", func(t *testing.T) {
		book, ids := makeTestBook(6)
		src := &faultStubSource{
			revision:    strings.Repeat("1", 64),
			concurrency: 2,
			handler: func(_ context.Context, ch booksource.Chapter, attempt int) (*html.Node, error) {
				if ch.ID == "ch_0003" && attempt == 1 {
					return nil, fmt.Errorf("%w: transient reset", extractor.ErrNetworkFailed)
				}
				return buildParagraphDoc([]string{"内容:" + ch.ID}), nil
			},
		}
		ctx := downloader.WithWorkspace(t.Context(), t.TempDir())
		out := t.TempDir()
		path, err := ArchiveBookSource(ctx, src, book, ids, out, "epub", nil)
		if err != nil || path == "" {
			t.Fatalf("预期重试后完整归档成功，实际: %v", err)
		}
		if src.callCount("ch_0003") != 2 {
			t.Fatalf("第 3 章应调用 2 次（初试+1次重试），实际 %d", src.callCount("ch_0003"))
		}
	})

	t.Run("单章持续失败不阻塞其他章且恢复仅补抓失败章", func(t *testing.T) {
		book, ids := makeTestBook(8)
		failCh3 := true
		src := &faultStubSource{
			revision:    strings.Repeat("2", 64),
			concurrency: 2,
			handler: func(_ context.Context, ch booksource.Chapter, _ int) (*html.Node, error) {
				if ch.ID == "ch_0003" && failCh3 {
					return nil, fmt.Errorf("%w: persistent 502", extractor.ErrNetworkFailed)
				}
				return buildParagraphDoc([]string{"完整正文:" + ch.ID}), nil
			},
		}
		work := t.TempDir()
		out := t.TempDir()
		ctx := downloader.WithWorkspace(t.Context(), work)
		path, err := ArchiveBookSource(ctx, src, book, ids, out, "epub", nil)
		if err == nil || path != "" {
			t.Fatal("存在失败章时绝不应发布残缺 EPUB")
		}
		var bf *BookArchiveFailure
		if !errors.As(err, &bf) || bf.Ready != 7 || bf.Failed != 1 || !bf.Retryable || !errors.Is(err, ErrBookArchivePending) {
			t.Fatalf("失败统计或错误类型异常: %v (%+v)", err, bf)
		}
		// 恢复后仅重抓 ch_0003，其余 7 章直接复用持久化缓存。
		failCh3 = false
		path, err = ArchiveBookSource(ctx, src, book, ids, out, "epub", nil)
		if err != nil || path == "" {
			t.Fatalf("恢复后应完整归档，实际: %v", err)
		}
		for _, id := range ids {
			if id == "ch_0003" {
				if src.callCount(id) != 4 { // 前轮 3 次 + 恢复 1 次
					t.Fatalf("ch_0003 调用次数异常: %d", src.callCount(id))
				}
			} else if src.callCount(id) != 1 {
				t.Fatalf("已成功章节 %s 不应重复请求，实际 %d", id, src.callCount(id))
			}
		}
	})

	t.Run("整体网络中断触发熔断不空打剩余章节", func(t *testing.T) {
		book, ids := makeTestBook(40)
		var totalCalls atomic.Int32
		src := &faultStubSource{
			revision:    strings.Repeat("3", 64),
			concurrency: 2,
			handler: func(_ context.Context, _ booksource.Chapter, _ int) (*html.Node, error) {
				totalCalls.Add(1)
				return nil, fmt.Errorf("%w: network unreachable", extractor.ErrNetworkFailed)
			},
		}
		ctx := downloader.WithWorkspace(t.Context(), t.TempDir())
		_, err := ArchiveBookSource(ctx, src, book, ids, t.TempDir(), "epub", nil)
		var bf *BookArchiveFailure
		if !errors.As(err, &bf) || !bf.CircuitBroken {
			t.Fatalf("预期触发连续故障熔断，实际: %v", err)
		}
		// 40 章若不熔断需 120 次请求；熔断后应远少于 40 章全打。
		if got := totalCalls.Load(); got > 25 {
			t.Fatalf("断网后未及时熔断，发送了过多请求: %d", got)
		}
	})

	t.Run("合法Retry-After等待与服务503恢复及取消打断", func(t *testing.T) {
		book, ids := makeTestBook(2)
		src := &faultStubSource{
			revision:    strings.Repeat("4", 64),
			concurrency: 1,
			handler: func(_ context.Context, ch booksource.Chapter, attempt int) (*html.Node, error) {
				if ch.ID == "ch_0001" && attempt == 1 {
					return nil, &RateLimitError{StatusCode: 503, RetryAfter: 150 * time.Millisecond}
				}
				return buildParagraphDoc([]string{"恢复后正文:" + ch.ID}), nil
			},
		}
		if _, err := ArchiveBookSource(downloader.WithWorkspace(t.Context(), t.TempDir()), src, book, ids, t.TempDir(), "epub", nil); err != nil {
			t.Fatalf("503+Retry-After 后应恢复成功: %v", err)
		}

		// 验证等待 Retry-After 时可被取消迅速打断。
		cctx, cancel := context.WithCancel(downloader.WithWorkspace(t.Context(), t.TempDir()))
		slowRL := &faultStubSource{
			revision:    strings.Repeat("5", 64),
			concurrency: 1,
			handler: func(_ context.Context, _ booksource.Chapter, _ int) (*html.Node, error) {
				go func() {
					time.Sleep(60 * time.Millisecond)
					cancel()
				}()
				return nil, &RateLimitError{StatusCode: 429, RetryAfter: 8 * time.Second}
			},
		}
		t0 := time.Now()
		_, err := ArchiveBookSource(cctx, slowRL, book, ids, t.TempDir(), "epub", nil)
		if !errors.Is(err, context.Canceled) || time.Since(t0) > 2*time.Second {
			t.Fatalf("取消退避等待异常: err=%v elapsed=%v", err, time.Since(t0))
		}
	})

	t.Run("损坏章节缓存自动重取且文件名冲突安全顺延", func(t *testing.T) {
		book, ids := makeTestBook(2)
		work := t.TempDir()
		out := t.TempDir()
		ctx := downloader.WithWorkspace(t.Context(), work)
		src := &faultStubSource{revision: strings.Repeat("6", 64), concurrency: 1}
		first, err := ArchiveBookSource(ctx, src, book, ids, out, "epub", nil)
		if err != nil {
			t.Fatal(err)
		}
		// 篡改第 1 章检查点，验证恢复时自动失效重取且同名文件顺延发布。
		key1 := src.revision + ":" + book.SourceID + ":" + book.ID + ":" + ids[0]
		cdir, _, err := downloader.ResourceWorkspace(ctx, "booksource-chapter:"+key1)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cdir, "chapter.json"), []byte(`{"corrupted":true}`), 0600); err != nil {
			t.Fatal(err)
		}
		second, err := ArchiveBookSource(ctx, src, book, ids, out, "epub", nil)
		if err != nil || second == first {
			t.Fatalf("损坏缓存重取或冲突顺延失败: first=%s second=%s err=%v", first, second, err)
		}
		if src.callCount(ids[0]) != 2 || src.callCount(ids[1]) != 1 {
			t.Fatalf("预期仅重取损坏的第 1 章，实际 calls=%v", src.calls)
		}
	})

	t.Run("输出目录不可用明确报错", func(t *testing.T) {
		book, ids := makeTestBook(1)
		src := &faultStubSource{revision: strings.Repeat("7", 64), concurrency: 1}
		notDir := filepath.Join(t.TempDir(), "file-not-dir")
		_ = os.WriteFile(notDir, []byte("x"), 0600)
		if _, err := ArchiveBookSource(t.Context(), src, book, ids, notDir, "txt", nil); err == nil {
			t.Fatal("无效输出目录应当报错")
		}
	})
}

// TestBuiltinPagedIntegrityAndLimits 覆盖分页正文第 2 页失败、重复返回第 1 页、超过 16 页上限、目录分页失败与超限拒绝。
func TestBuiltinPagedIntegrityAndLimits(t *testing.T) {
	t.Run("分页正文第二页失败绝不返回残缺正文", func(t *testing.T) {
		rt := mockRoundTripper(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/0_1/10.html":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body><article>第一页正文</article><a href="/0_1/10_2.html">下一页</a></body></html>`), nil
			case "/0_1/10_2.html":
				return mockHTTPResponse(req, 502, "text/html", "bad gateway"), nil
			}
			return mockHTTPResponse(req, 404, "text/html", "not found"), nil
		})
		p := newBiqugePagedProvider("biquge5", "biquge5", "https://www.biquge5.com", "", booksource.Options{Transport: rt})
		u := "https://www.biquge5.com/0_1/10.html"
		if _, err := p.Body(t.Context(), booksource.Chapter{ID: sha256Hex(u), URL: u, Title: "第一章"}, nil); err == nil {
			t.Fatal("第二页失败时绝不能返回部分正文为成功")
		}
	})

	t.Run("分页正文重复返回首页正文被拒绝", func(t *testing.T) {
		rt := mockRoundTripper(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/0_1/11.html":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body><article>同一段内容</article><a href="/0_1/11_2.html">下一页</a></body></html>`), nil
			case "/0_1/11_2.html":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body><article>同一段内容</article></body></html>`), nil
			}
			return mockHTTPResponse(req, 404, "text/html", "not found"), nil
		})
		p := newBiqugePagedProvider("biquge5", "biquge5", "https://www.biquge5.com", "", booksource.Options{Transport: rt})
		u := "https://www.biquge5.com/0_1/11.html"
		if _, err := p.Body(t.Context(), booksource.Chapter{ID: sha256Hex(u), URL: u, Title: "第一章"}, nil); err == nil || !strings.Contains(err.Error(), "重复") {
			t.Fatalf("重复分页正文未被拦截: %v", err)
		}
	})

	t.Run("分页目录第2页失败与目录超限拒绝静默截断", func(t *testing.T) {
		rtFail := mockRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/0_2/" {
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><head><meta property="og:novel:book_name" content="书"/></head><body><div class="book_list2"><a href="/0_2/1.html">一</a></div><a class="page-link" href="/0_2/index_2.html">2</a></body></html>`), nil
			}
			return mockHTTPResponse(req, 500, "text/html", "err"), nil
		})
		p1 := newBiqugePagedProvider("biquge5", "biquge5", "https://www.biquge5.com", "", booksource.Options{Transport: rtFail})
		if _, err := p1.Inspect(t.Context(), "https://www.biquge5.com/0_2/"); err == nil {
			t.Fatal("目录第 2 页失败时绝不应返回残缺目录")
		}

		rtOver := mockRoundTripper(func(req *http.Request) (*http.Response, error) {
			return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><head><meta property="og:novel:book_name" content="超长书"/></head><body><div class="book_list2"><a href="/0_3/1.html">一</a></div><a class="page-link" href="/0_3/index_150.html">150</a></body></html>`), nil
		})
		p2 := newBiqugePagedProvider("biquge5", "biquge5", "https://www.biquge5.com", "", booksource.Options{Transport: rtOver})
		if _, err := p2.Inspect(t.Context(), "https://www.biquge5.com/0_3/"); err == nil || !strings.Contains(err.Error(), "超过上限") {
			t.Fatalf("目录分页超限应明确报错，实际: %v", err)
		}
	})
}

func TestCandidateFilteringRejectsEncyclopediaAndLooseAuthor(t *testing.T) {
	origin := extractor.BookWorkOrigin{Title: "我在精神病院学斩神", Author: "三九音域"}
	if conf, _ := ClassifyWorkMatch(origin, "我在精神病院学斩神百度百科", "三九音域"); conf != MatchUnrelated {
		t.Fatalf("百度百科条目不应进入候选列表，实际 %q", conf)
	}
	if conf, _ := ClassifyWorkMatch(origin, "我在精神病院学斩神", "三九"); conf != MatchMismatch {
		t.Fatalf("宽松作者子串不应产生高置信匹配，实际 %q", conf)
	}
	if conf, _ := ClassifyWorkMatch(origin, "[都市]我在精神病院学斩神", "三九音域"); conf != MatchHigh {
		t.Fatalf("严格同名同作者应为 high，实际 %q", conf)
	}
}

// TestLargeScale2000ChapterArchiveAnd5000Limit 验证千章/2000 章长篇流式 EPUB/TXT/MD 归档、顺序、可读性与 5000 章边界。
func TestLargeScale2000ChapterArchiveAnd5000Limit(t *testing.T) {
	const totalChapters = 2000
	book, ids := makeTestBook(totalChapters)
	paraChunk := strings.Repeat("这是用于检验千章级长篇电子书流式归档与内存峰值的真实规模中文段落内容。", 12) // ~450 字节/段，每章 4 段 ~1.8 KB，2000 章 ~3.6 MB

	src := &faultStubSource{
		revision:    strings.Repeat("9", 64),
		concurrency: 2,
		handler: func(_ context.Context, ch booksource.Chapter, _ int) (*html.Node, error) {
			return buildParagraphDoc([]string{
				"章节校验标记：" + ch.ID + " " + ch.Title,
				paraChunk,
				paraChunk,
				paraChunk,
			}), nil
		},
	}

	work := t.TempDir()
	out := t.TempDir()
	ctx := downloader.WithWorkspace(t.Context(), work)

	var memBefore, memAfter runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&memBefore)

	t0 := time.Now()
	epubPath, err := ArchiveBookSource(ctx, src, book, ids, out, "epub", nil)
	if err != nil {
		t.Fatalf("2000 章 EPUB 归档失败: %v", err)
	}
	elapsed := time.Since(t0)
	runtime.ReadMemStats(&memAfter)

	f, err := os.Open(epubPath)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := f.Stat()
	opened, err := ebook.Open(f, st.Size())
	if err != nil {
		f.Close()
		t.Fatalf("本地阅读器无法打开 2000 章 EPUB: %v", err)
	}
	if len(opened.Chapters) != totalChapters {
		f.Close()
		t.Fatalf("2000 章 EPUB 章节数不匹配: got %d", len(opened.Chapters))
	}
	// 抽样校验首章、第 1000 章、第 2000 章顺序与正文完整性。
	for _, idx := range []int{0, 999, 1999} {
		chHTML, rerr := opened.Chapter(idx)
		if rerr != nil {
			f.Close()
			t.Fatalf("读取第 %d 章失败: %v", idx+1, rerr)
		}
		wantMark := "ch_" + fmt.Sprintf("%04d", idx+1)
		if !strings.Contains(chHTML, wantMark) {
			f.Close()
			t.Fatalf("第 %d 章正文标记缺失，顺序可能错乱", idx+1)
		}
	}
	f.Close()

	// 复用已验证的 2000 章缓存导出 TXT 与 Markdown，确认零重复抓取且文件完整。
	txtPath, err := ArchiveBookSource(ctx, src, book, ids, out, "txt", nil)
	if err != nil {
		t.Fatalf("2000 章缓存导出 TXT 失败: %v", err)
	}
	mdPath, err := ArchiveBookSource(ctx, src, book, ids, out, "md", nil)
	if err != nil {
		t.Fatalf("2000 章缓存导出 Markdown 失败: %v", err)
	}
	// 复用缓存测试 200 章大 DOCX 导出。
	docxPath, err := ArchiveBookSource(ctx, src, book, ids[:200], out, "docx", nil)
	if err != nil {
		t.Fatalf("200 章缓存导出 DOCX 失败: %v", err)
	}
	if src.callCount("ch_0001") != 1 || src.callCount("ch_2000") != 1 {
		t.Fatalf("复用缓存导出其他格式时发生了重复抓取: ch1=%d ch2000=%d", src.callCount("ch_0001"), src.callCount("ch_2000"))
	}
	txtInfo, _ := os.Stat(txtPath)
	mdInfo, _ := os.Stat(mdPath)
	docxInfo, _ := os.Stat(docxPath)
	t.Logf("2000章归档实测: elapsed=%v epub=%dB txt=%dB md=%dB docx200=%dB heapAllocAfter=%.1fMiB",
		elapsed.Round(time.Millisecond), st.Size(), txtInfo.Size(), mdInfo.Size(), docxInfo.Size(), float64(memAfter.HeapAlloc)/(1<<20))

	// 验证 5000 章边界：5000 允许，5001 拒绝。
	ids5000 := make([]string, 5000)
	for i := range ids5000 {
		ids5000[i] = "c" + strconv.Itoa(i+1)
	}
	if err := ValidateBookArchive(BookArchiveOptions{SourceID: "biquge5", Revision: strings.Repeat("a", 64), Format: "epub", ChapterIDs: ids5000}); err != nil {
		t.Fatalf("5000 章边界应合法: %v", err)
	}
	if err := ValidateBookArchive(BookArchiveOptions{SourceID: "biquge5", Revision: strings.Repeat("a", 64), Format: "epub", ChapterIDs: append(ids5000, "c5001")}); err == nil {
		t.Fatal("5001 章应被拒绝")
	}
}

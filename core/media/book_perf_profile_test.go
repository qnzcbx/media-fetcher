package media

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/html"

	"media-fetcher/core/booksource"
	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
)

// TestBookArchiveStageProfile 在本地可控 TLS 服务器上量测全链路分阶段耗时与连接复用（仅用于性能基线和前后对比）。
func TestBookArchiveStageProfile(t *testing.T) {
	if os.Getenv("MFETCH_RUN_PERF_PROFILE") == "" {
		t.Skip("设置 MFETCH_RUN_PERF_PROFILE=1 运行分阶段性能剖析")
	}

	para := strings.Repeat("这是一段用于模拟真实中文网文章节正文的测试文字，用来评估解析、检查点写入与 EPUB 归档性能。", 20)
	sampleHTML := fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><title>测试章</title></head><body><div class="nav"><a href="/">首页</a></div><div id="txt"><p>%s</p><p>%s</p><p>%s</p><p>一秒记住 xbiquge345.com</p></div></body></html>`, para, para, para)

	var serverDelay atomic.Int64
	serverDelay.Store(int64(25 * time.Millisecond))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d := time.Duration(serverDelay.Load()); d > 0 {
			time.Sleep(d)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(sampleHTML))
	}))
	defer srv.Close()

	// 1. 纯本地分阶段耗时（200 章）：HTML 解析、CheckpointChapter(含 f.Sync)、RestoreChapter、ebook.Write、checkExportedEPUB
	t.Run("本地200章分阶段耗时", func(t *testing.T) {
		const n = 200
		raw := []byte(sampleHTML)
		tParseStart := time.Now()
		var parsedDoc *html.Node
		for range n {
			doc, _, _, err := parseBoundedHTML(raw, "text/html; charset=utf-8", nil)
			if err != nil {
				t.Fatal(err)
			}
			parsedDoc = doc
		}
		dParse := time.Since(tParseStart)

		var container *html.Node
		for node := range parsedDoc.Descendants() {
			if node.Type == html.ElementNode && domAttr(node, "id") == "txt" {
				container = node
				break
			}
		}
		lines := domLines(container)
		bodyDoc := buildParagraphDoc(lines)

		work := t.TempDir()
		ctx := downloader.WithWorkspace(t.Context(), work)
		keys := make([]string, n)
		dirs := make([]string, n)

		tWsStart := time.Now()
		for i := range n {
			keys[i] = fmt.Sprintf("rev:src:book:ch_%04d", i+1)
			cdir, _, err := downloader.ResourceWorkspace(ctx, "booksource-chapter:"+keys[i])
			if err != nil {
				t.Fatal(err)
			}
			dirs[i] = cdir
		}
		dWs := time.Since(tWsStart)

		tCkptStart := time.Now()
		for i := range n {
			ch := ebook.Chapter{ID: fmt.Sprintf("ch_%04d", i+1), Title: fmt.Sprintf("第%d章", i+1), Body: bodyDoc}
			if err := ebook.CheckpointChapter(ctx, dirs[i], keys[i], ch, nil); err != nil {
				t.Fatal(err)
			}
		}
		dCkpt := time.Since(tCkptStart)

		tRestoreStart := time.Now()
		for i := range n {
			if _, _, ok := ebook.RestoreChapter(ctx, dirs[i], keys[i]); !ok {
				t.Fatalf("restore %d failed", i)
			}
		}
		dRestore := time.Since(tRestoreStart)

		epubPath := filepath.Join(t.TempDir(), "out.epub")
		chapters := make([]ebook.Chapter, n)
		for i := range n {
			chapters[i] = ebook.Chapter{ID: fmt.Sprintf("ch_%04d", i+1), Title: fmt.Sprintf("第%d章", i+1)}
		}
		tWriteStart := time.Now()
		err := ebook.Write(ctx, epubPath, ebook.Work{
			ID: "urn:mfetch:perf:1", Title: "性能测试", Author: "作者", Language: "zh-CN",
			Chapters: chapters,
			ChapterLoader: func(index int) (ebook.Chapter, error) {
				ch, _, ok := ebook.RestoreChapter(ctx, dirs[index], keys[index])
				if !ok {
					return ebook.Chapter{}, fmt.Errorf("missing %d", index)
				}
				return ch, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		dWrite := time.Since(tWriteStart)

		tCheckStart := time.Now()
		if err := checkExportedEPUB(epubPath); err != nil {
			t.Fatal(err)
		}
		dCheck := time.Since(tCheckStart)

		t.Logf("[本地200章] parseHTML=%v (%.2fms/ch) | ResourceWorkspace=%v (%.2fms/ch) | Checkpoint(f.Sync)=%v (%.2fms/ch) | Restore=%v (%.2fms/ch) | EPUBWrite(含Restore)=%v | CheckEPUB=%v",
			dParse.Round(time.Millisecond), float64(dParse.Microseconds())/1000/n,
			dWs.Round(time.Millisecond), float64(dWs.Microseconds())/1000/n,
			dCkpt.Round(time.Millisecond), float64(dCkpt.Microseconds())/1000/n,
			dRestore.Round(time.Millisecond), float64(dRestore.Microseconds())/1000/n,
			dWrite.Round(time.Millisecond),
			dCheck.Round(time.Millisecond),
		)
	})

	// 2. 端到端 TLS + HTTP/1.1 Keep-Alive + 并发度对比 (1 vs 2 vs 4 workers, 80 章 x 25ms RTT 与 40 章 x 120ms RTT)
	for _, tc := range []struct {
		name           string
		chapters       int
		delay          time.Duration
		workers        int
		maxIdlePerHost int
		minSpacing     time.Duration
	}{
		{"rtt25_w1_idle2_sp80", 80, 25 * time.Millisecond, 1, 2, 80 * time.Millisecond},
		{"rtt25_w2_idle2_sp80", 80, 25 * time.Millisecond, 2, 2, 80 * time.Millisecond},
		{"rtt25_w4_idle8_sp35", 80, 25 * time.Millisecond, 4, 8, 35 * time.Millisecond},
		{"rtt120_w1_idle2_sp80", 32, 120 * time.Millisecond, 1, 2, 80 * time.Millisecond},
		{"rtt120_w2_idle2_sp80", 32, 120 * time.Millisecond, 2, 2, 80 * time.Millisecond},
		{"rtt120_w4_idle2_sp35", 32, 120 * time.Millisecond, 4, 2, 35 * time.Millisecond},
		{"rtt120_w4_idle8_sp35", 32, 120 * time.Millisecond, 4, 8, 35 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serverDelay.Store(int64(tc.delay))
			n := tc.chapters
			var newConns, reusedConns, tlsHandshakes atomic.Int64
			tr := &http.Transport{
				TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
				MaxIdleConns:        32,
				MaxIdleConnsPerHost: tc.maxIdlePerHost,
				DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			}
			defer tr.CloseIdleConnections()

			client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
			gate := make(chan struct{}, tc.workers)
			book, ids := makeTestBook(n)
			for i := range book.Chapters {
				book.Chapters[i].URL = fmt.Sprintf("%s/chapter/1/%d.html", srv.URL, i+1)
			}

			var spacingMu = make(chan struct{}, 1)
			var lastStart time.Time
			src := &perfHTTPStubSource{
				rev:     strings.Repeat("p", 64),
				workers: tc.workers,
				fetch: func(ctx context.Context, ch booksource.Chapter) (*html.Node, error) {
					gate <- struct{}{}
					defer func() { <-gate }()
					if tc.minSpacing > 0 {
						spacingMu <- struct{}{}
						wait := time.Until(lastStart.Add(tc.minSpacing))
						if wait > 0 {
							lastStart = lastStart.Add(tc.minSpacing)
						} else {
							lastStart = time.Now()
						}
						<-spacingMu
						if wait > 0 {
							time.Sleep(wait)
						}
					}
					tctx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
						GotConn: func(info httptrace.GotConnInfo) {
							if info.Reused {
								reusedConns.Add(1)
							} else {
								newConns.Add(1)
							}
						},
						TLSHandshakeStart: func() { tlsHandshakes.Add(1) },
					})
					req, _ := http.NewRequestWithContext(tctx, http.MethodGet, ch.URL, nil)
					resp, err := downloader.Do(client, req)
					if err != nil {
						return nil, err
					}
					defer resp.Body.Close()
					var buf bytes.Buffer
					_, _ = buf.ReadFrom(resp.Body)
					doc, _, _, err := parseBoundedHTML(buf.Bytes(), resp.Header.Get("Content-Type"), resp.Request.URL)
					if err != nil {
						return nil, err
					}
					for node := range doc.Descendants() {
						if node.Type == html.ElementNode && domAttr(node, "id") == "txt" {
							return buildParagraphDoc(domLines(node)), nil
						}
					}
					return nil, extractor.ErrUnsupportedMedia
				},
			}

			budget := downloader.NewBudget(0)
			ctx := budget.Task(downloader.WithWorkspace(t.Context(), t.TempDir()), downloader.MaxTaskConnections, true, 0)
			t0 := time.Now()
			_, err := ArchiveBookSource(ctx, src, book, ids, t.TempDir(), "epub", nil)
			if err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(t0)
			t.Logf("[%s] %d章总耗时=%v (%.1f ch/s) | newConns=%d reusedConns=%d tlsHandshakes=%d",
				tc.name, n, elapsed.Round(time.Millisecond), float64(n)/elapsed.Seconds(),
				newConns.Load(), reusedConns.Load(), tlsHandshakes.Load())
		})
	}
}

type perfHTTPStubSource struct {
	rev     string
	workers int
	fetch   func(ctx context.Context, ch booksource.Chapter) (*html.Node, error)
}

func (s *perfHTTPStubSource) Revision() string        { return s.rev }
func (s *perfHTTPStubSource) ArchiveConcurrency() int { return s.workers }
func (s *perfHTTPStubSource) Cover(context.Context, string) ([]byte, string, error) {
	return nil, "", nil
}
func (s *perfHTTPStubSource) Body(ctx context.Context, ch booksource.Chapter, _ map[string]bool) (*html.Node, error) {
	return s.fetch(ctx, ch)
}

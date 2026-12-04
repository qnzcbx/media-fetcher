package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// 设置 MFETCH_RANGE_BENCH=1，再运行 go test -run '^TestRangePerformance$' -v。
func TestRangePerformance(t *testing.T) {
	if os.Getenv("MFETCH_RANGE_BENCH") == "" {
		t.Skip("显式启用性能基准")
	}
	cases := []struct {
		name            string
		mib             int64
		delay           time.Duration
		slow, contended bool
		limit           int64
	}{
		{name: "loopback-50", mib: 50},
		{name: "loopback-200", mib: 200},
		{name: "loopback-1024", mib: 1024},
		{name: "paced-50", mib: 50, delay: 3 * time.Millisecond},
		{name: "slow-first-50", mib: 50, delay: 2 * time.Millisecond, slow: true},
		{name: "global-limit-16", mib: 16, limit: 8 << 20},
		{name: "host-contention-50", mib: 50, delay: 3 * time.Millisecond, contended: true},
	}
	for _, tc := range cases {
		for _, mode := range []struct {
			name     string
			workers  int
			adaptive bool
			maxChunk int64
		}{
			{"single", 1, false, 10 << 20},
			{"fixed", 4, false, 10 << 20},
			{"adaptive", 4, true, 10 << 20},
			{"adaptive-2MiB", 4, true, 2 << 20},
		} {
			if mode.maxChunk == 2<<20 && tc.mib != 1024 {
				continue
			}
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				size := tc.mib << 20
				fixture := newRangeBenchmarkServer(t, size, tc.delay, tc.slow)
				budget := NewBudget(tc.limit)
				if tc.contended {
					other := budget.Task(t.Context(), 4, false, 0)
					for range 4 {
						req, err := http.NewRequestWithContext(other, http.MethodGet, fixture.server.URL+"/hold", nil)
						if err != nil {
							t.Fatal(err)
						}
						resp, err := openResponse(fixture.server.Client(), req)
						if err != nil {
							t.Fatal(err)
						}
						defer resp.Body.Close()
					}
				}
				ctx := budget.Task(WithWorkspace(t.Context(), t.TempDir()), mode.workers, mode.adaptive, 0)
				dir, cleanup, err := ResourceWorkspace(ctx, "media")
				if err != nil {
					t.Fatal(err)
				}
				defer cleanup()
				var saves int
				var checkpointTime time.Duration
				opts := DownloadOptions{OutputDir: dir, Filename: "benchmark.dat", ChunkSize: mode.maxChunk,
					ExpectedSize: size, Resume: PersistentWorkspace(ctx), onCheckpoint: func(d time.Duration) { saves++; checkpointTime += d }}
				start := time.Now()
				path, err := New(fixture.server.Client()).Download(ctx, nil, fixture.server.URL, opts)
				elapsed := time.Since(start)
				if err != nil {
					t.Fatal(err)
				}
				fixture.verify(t, path, size)
				meta, err := os.Stat(path + ".range.json")
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("wall=%s throughput=%.1f MiB/s peak=%d requests=%d extra=%d checkpoints=%d checkpointWall=%s metadata=%d",
					elapsed.Round(time.Millisecond), float64(tc.mib)/elapsed.Seconds(), fixture.peak.Load(), fixture.requests.Load(),
					NetworkBytes(ctx)-size, saves, checkpointTime.Round(time.Millisecond), meta.Size())
			})
		}
	}

	t.Run("resume-50", func(t *testing.T) {
		const size int64 = 50 << 20
		fixture := newRangeBenchmarkServer(t, size, 2*time.Millisecond, false)
		workspace := t.TempDir()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ctx = NewBudget(0).Task(WithWorkspace(ctx, workspace), 2, false, 0)
		dir, cleanup, err := ResourceWorkspace(ctx, "media")
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		var requested time.Time
		opts := DownloadOptions{OutputDir: dir, Filename: "benchmark.dat", ChunkSize: 10 << 20, ExpectedSize: size, Resume: true,
			OnProgress: func(n, _ int64) {
				if n >= 16<<20 && requested.IsZero() {
					requested = time.Now()
					cancel()
				}
			}}
		if _, err := New(fixture.server.Client()).Download(ctx, nil, fixture.server.URL, opts); err == nil || requested.IsZero() {
			t.Fatal("暂停未成功")
		}
		pause := time.Since(requested)
		raw, err := os.ReadFile(filepath.Join(dir, "benchmark.dat.range.json"))
		if err != nil {
			t.Fatal(err)
		}
		var checkpoint rangeCheckpoint
		if err = json.Unmarshal(raw, &checkpoint); err != nil {
			t.Fatal(err)
		}
		var saved int64
		for _, piece := range checkpoint.Pieces {
			saved += piece.End - piece.Start
		}
		restarted := NewBudget(0).Task(WithWorkspace(t.Context(), workspace), 4, true, 0)
		opts.OnProgress = nil
		path, err := New(fixture.server.Client()).Download(restarted, nil, fixture.server.URL, opts)
		if err != nil {
			t.Fatal(err)
		}
		fixture.verify(t, path, size)
		if got := NetworkBytes(restarted); got != size-saved+1 {
			t.Fatalf("续传接收 %d，期望 %d", got, size-saved+1)
		}
		t.Logf("pause=%s resumed=%d bytes saved=%d bytes", pause.Round(time.Millisecond), NetworkBytes(restarted), saved)
	})
}

type rangeBenchmarkServer struct {
	server                 *httptest.Server
	block                  []byte
	requests, active, peak atomic.Int64
}

func newRangeBenchmarkServer(t *testing.T, size int64, delay time.Duration, slow bool) *rangeBenchmarkServer {
	t.Helper()
	fixture := &rangeBenchmarkServer{block: bytes.Repeat([]byte("mfetch-range-fixture-01234567890!"), 2048)}
	fixture.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hold" {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		start, end, ok := parseTestRangeHeader(r.Header.Get("Range"))
		if !ok || start < 0 || end >= size || start > end {
			t.Errorf("无有效 Range")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fixture.requests.Add(1)
		n := fixture.active.Add(1)
		defer fixture.active.Add(-1)
		for peak := fixture.peak.Load(); n > peak && !fixture.peak.CompareAndSwap(peak, n); peak = fixture.peak.Load() {
		}
		w.Header().Set("ETag", "\"benchmark-fixture\"")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		pause := delay
		if slow && start == 0 {
			pause *= 3
		}
		for pos := start; pos <= end; {
			offset := pos % int64(len(fixture.block))
			payload := fixture.block[offset : offset+min(int64(len(fixture.block))-offset, end-pos+1)]
			n, err := w.Write(payload)
			if err != nil {
				return
			}
			pos += int64(n)
			if pause > 0 && pos <= end {
				time.Sleep(pause)
			}
		}
	}))
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (f *rangeBenchmarkServer) verify(t *testing.T, path string, size int64) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	actual, expected := sha256.New(), sha256.New()
	count, readErr := io.Copy(actual, file)
	file.Close()
	for n := size; n > 0; n -= int64(len(f.block)) {
		expected.Write(f.block[:min(int64(len(f.block)), n)])
	}
	if readErr != nil || count != size || !bytes.Equal(actual.Sum(nil), expected.Sum(nil)) {
		t.Fatalf("产物 SHA-256 校验失败: %v", readErr)
	}
}

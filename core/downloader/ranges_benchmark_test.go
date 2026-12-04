package downloader

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// 启动方式：设置 MFETCH_RANGE_BENCH=1 后执行 go test -run TestRangePerformance -v。
func TestRangePerformance(t *testing.T) {
	if os.Getenv("MFETCH_RANGE_BENCH") == "" {
		t.Skip("显式启用性能基准")
	}
	block := bytes.Repeat([]byte("mfetch-range-fixture\x00"), 4096)
	for _, tc := range []struct {
		mib   int64
		delay time.Duration
		slow  bool
	}{
		{5, 0, false},
		{50, 0, false},
		{200, 0, false},
		{1024, 0, false},
		{50, 1 * time.Millisecond, false},
		{50, 2 * time.Millisecond, true},
	} {
		for _, mode := range []struct {
			name     string
			workers  int
			adaptive bool
		}{{"single", 1, false}, {"fixed", 4, false}, {"adaptive", 4, true}} {
			t.Run(fmt.Sprintf("%dMiB_%v_%t/%s", tc.mib, tc.delay, tc.slow, mode.name), func(t *testing.T) {
				size := tc.mib << 20
				var requests, active, peak, sent atomic.Int64
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					start, end, ok := parseTestRangeHeader(r.Header.Get("Range"))
					if !ok {
						t.Errorf("无有效 Range")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					requests.Add(1)
					n := active.Add(1)
					defer active.Add(-1)
					for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
					}
					w.Header().Set("ETag", `"benchmark-fixture"`)
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
					w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
					w.WriteHeader(http.StatusPartialContent)
					delay := tc.delay
					if tc.slow && start == 0 {
						delay *= 3
					}
					for pos := start; pos <= end; {
						offset := pos % int64(len(block))
						chunk := block[offset : offset+min(int64(len(block))-offset, end-pos+1)]
						n, err := w.Write(chunk)
						sent.Add(int64(n))
						if err != nil {
							return
						}
						pos += int64(n)
						if delay > 0 && pos <= end {
							time.Sleep(delay)
						}
					}
				}))
				defer server.Close()
				dir := t.TempDir()
				var startAlloc, endAlloc runtime.MemStats
				runtime.ReadMemStats(&startAlloc)
				start := time.Now()
				path, err := New(nil).Download(t.Context(), nil, server.URL, DownloadOptions{
					OutputDir: dir, Filename: "benchmark.dat", ChunkSize: 10 << 20,
					ExpectedSize: size, Connections: mode.workers, Adaptive: mode.adaptive,
				})
				elapsed := time.Since(start)
				runtime.ReadMemStats(&endAlloc)
				if err != nil {
					t.Fatal(err)
				}
				f, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				actual, expected := sha256.New(), sha256.New()
				count, readErr := io.Copy(actual, f)
				f.Close()
				for n := size; n > 0; n -= int64(len(block)) {
					expected.Write(block[:min(int64(len(block)), n)])
				}
				if readErr != nil || count != size || !bytes.Equal(actual.Sum(nil), expected.Sum(nil)) {
					t.Fatalf("基准产物校验失败: %v", readErr)
				}
				t.Logf("wall=%s throughput=%.1f MiB/s peak=%d requests=%d extra=%d alloc=%.1f MiB temp=%d",
					elapsed.Round(time.Millisecond), float64(tc.mib)/elapsed.Seconds(), peak.Load(), requests.Load(),
					sent.Load()-size, float64(endAlloc.TotalAlloc-startAlloc.TotalAlloc)/(1<<20), size)
			})
		}
	}
}

package downloader

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRangeResumesVerifiedBytes(t *testing.T) {
	data := bytes.Repeat([]byte("01234567"), 4096)
	var downloaded atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, end, ok := parseTestRangeHeader(r.Header.Get("Range"))
		if !ok {
			t.Error("预期 Range 请求")
			return
		}
		w.Header().Set("ETag", `"same"`)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.WriteHeader(http.StatusPartialContent)
		n, _ := w.Write(data[start : end+1])
		downloaded.Add(int64(n))
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	opts := DownloadOptions{OutputDir: t.TempDir(), Filename: "resume.dat", ChunkSize: 4096, Resume: true}
	began := time.Now()
	opts.OnProgress = func(n, _ int64) {
		if n >= 8192 {
			cancel()
		}
	}
	if _, err := New(nil).Download(ctx, nil, server.URL, opts); err == nil {
		t.Fatal("暂停仍然发布了文件")
	}
	pausedAfter := time.Since(began)
	downloaded.Store(0)
	opts.OnProgress = nil
	path, err := New(nil).Download(t.Context(), nil, server.URL, opts)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("恢复得到错误数据: %v", err)
	}
	if downloaded.Load() > int64(len(data))-8192+1 {
		t.Fatalf("重复下载已确认的区间: %d", downloaded.Load())
	}
	t.Logf("暂停含首批下载耗时 %v，后续少传输 %d 字节", pausedAfter, int64(len(data))+1-downloaded.Load())
}

func TestRangeIgnoredFallsBackSafely(t *testing.T) {
	const data = "0123456789"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, data)
	}))
	defer server.Close()
	ctx := NewBudget(0).Task(t.Context(), 4, true, 0)
	path, err := New(nil).Download(ctx, nil, server.URL, DownloadOptions{
		OutputDir: t.TempDir(), Filename: "ignore.dat", ChunkSize: 4, ExpectedSize: int64(len(data)),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(got)) != data {
		t.Fatalf("错误回退: %q %v", got, err)
	}
}

func TestRangeChangedETagDoesNotReusePreviousBytes(t *testing.T) {
	var version atomic.Int32
	version.Store(1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, end, _ := parseTestRangeHeader(r.Header.Get("Range"))
		current := version.Load()
		w.Header().Set("ETag", fmt.Sprintf("%q", fmt.Sprint(current)))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/32768", start, end))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(bytes.Repeat([]byte{byte(current)}, int(end-start+1)))
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := DownloadOptions{OutputDir: t.TempDir(), Filename: "changed.dat", ChunkSize: 4096, Resume: true}
	opts.OnProgress = func(n, _ int64) {
		if n >= 8192 {
			cancel()
		}
	}
	if _, err := New(nil).Download(ctx, nil, server.URL, opts); err == nil {
		t.Fatal("暂停仍然发布了文件")
	}
	version.Store(2)
	opts.OnProgress = nil
	path, err := New(nil).Download(t.Context(), nil, server.URL, opts)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, bytes.Repeat([]byte{2}, 32768)) {
		t.Fatalf("混入旧版本数据: %v", err)
	}
}

func TestGlobalAndTaskLimitsApplyToNetworkReads(t *testing.T) {
	data := bytes.Repeat([]byte{1}, 128<<10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Write(data)
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 50 * time.Millisecond
	for _, tc := range []struct{ global, task int64 }{{256 << 10, 0}, {0, 128 << 10}} {
		budget := NewBudget(tc.global)
		var workers sync.WaitGroup
		start := time.Now()
		for i := range 2 {
			dir := t.TempDir()
			workers.Go(func() {
				ctx := budget.Task(t.Context(), 4, false, tc.task)
				_, err := New(client).Download(ctx, nil, server.URL, DownloadOptions{
					OutputDir: dir, Filename: fmt.Sprintf("%d.dat", i),
				})
				if err != nil || NetworkBytes(ctx) != int64(len(data)) {
					t.Errorf("读取字节数错误: %d, %v", NetworkBytes(ctx), err)
				}
			})
		}
		workers.Wait()
		if elapsed := time.Since(start); elapsed < 950*time.Millisecond {
			t.Fatalf("全局或任务限速未生效: %+v %v", tc, elapsed)
		}
	}
}

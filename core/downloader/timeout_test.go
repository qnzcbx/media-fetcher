package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStreamingSlowSteadyBriefPauseStallHeaderAndCancel(t *testing.T) {
	chunk := bytes.Repeat([]byte("SLOW-STEADY-DATA"), 1024) // 16 KiB
	totalChunks := 10
	expected := bytes.Repeat(chunk, totalChunks)
	expectedSum := sha256.Sum256(expected)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		switch r.URL.Path {
		case "/slow-steady":
			w.Header().Set("Content-Length", strconv.Itoa(len(expected)))
			w.WriteHeader(http.StatusOK)
			for i := 0; i < totalChunks; i++ {
				if _, err := w.Write(chunk); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
				time.Sleep(45 * time.Millisecond) // 总耗时 ~450ms，远超 API client.Timeout(120ms)
			}
		case "/brief-pause":
			w.Header().Set("Content-Length", strconv.Itoa(len(expected)))
			w.WriteHeader(http.StatusOK)
			for i := 0; i < totalChunks; i++ {
				if i == 4 {
					time.Sleep(110 * time.Millisecond) // 短暂停顿 < IdleTimeout(250ms)
				}
				if _, err := w.Write(chunk); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			}
		case "/real-stall":
			w.Header().Set("Content-Length", strconv.Itoa(len(expected)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(chunk)
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		case "/slow-header":
			select {
			case <-r.Context().Done():
				return
			case <-time.After(2 * time.Second):
				w.WriteHeader(http.StatusOK)
			}
		case "/cancel-stream":
			w.Header().Set("Content-Length", strconv.Itoa(len(expected)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(chunk)
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 故意传入带 120ms 总超时的 http.Client，验证流式下载即使在无 Budget 上下文中也绝不会被总耗时超时误杀。
	apiStyleClient := &http.Client{Timeout: 120 * time.Millisecond}
	dl := New(apiStyleClient)

	t.Run("slow_steady_without_budget", func(t *testing.T) {
		out, err := dl.Download(context.Background(), apiStyleClient, srv.URL+"/slow-steady", DownloadOptions{
			OutputDir:   t.TempDir(),
			Filename:    "steady.bin",
			IdleTimeout: 250 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("持续缓慢稳定传输不应触发总超时失败: %v", err)
		}
		got, _ := os.ReadFile(out)
		if sha256.Sum256(got) != expectedSum {
			t.Fatalf("缓慢传输内容完整性不匹配")
		}
	})

	t.Run("slow_steady_with_budget", func(t *testing.T) {
		ctx := NewBudget(0).Task(context.Background(), 4, true, 0)
		out, err := dl.Download(ctx, apiStyleClient, srv.URL+"/slow-steady", DownloadOptions{
			OutputDir:   t.TempDir(),
			Filename:    "steady-budget.bin",
			IdleTimeout: 250 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("带预算的持续缓慢传输不应失败: %v", err)
		}
		got, _ := os.ReadFile(out)
		if sha256.Sum256(got) != expectedSum {
			t.Fatalf("带预算的缓慢传输内容不匹配")
		}
	})

	t.Run("brief_pause_recovers", func(t *testing.T) {
		out, err := dl.Download(context.Background(), apiStyleClient, srv.URL+"/brief-pause", DownloadOptions{
			OutputDir:   t.TempDir(),
			Filename:    "brief-pause.bin",
			IdleTimeout: 280 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("短暂停顿后恢复不应失败: %v", err)
		}
		got, _ := os.ReadFile(out)
		if sha256.Sum256(got) != expectedSum {
			t.Fatalf("短暂停顿后内容不匹配")
		}
	})

	t.Run("real_stall_fails_promptly", func(t *testing.T) {
		start := time.Now()
		_, err := dl.Download(context.Background(), apiStyleClient, srv.URL+"/real-stall", DownloadOptions{
			OutputDir:   t.TempDir(),
			Filename:    "stall.bin",
			IdleTimeout: 160 * time.Millisecond,
		})
		elapsed := time.Since(start)
		if !errors.Is(err, ErrNetworkIdle) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("真正卡死应返回 ErrNetworkIdle/DeadlineExceeded，实际 %v", err)
		}
		if elapsed > 1200*time.Millisecond {
			t.Fatalf("卡死检测耗时过长: %v", elapsed)
		}
	})

	t.Run("slow_header_fails_promptly", func(t *testing.T) {
		start := time.Now()
		_, err := dl.Download(context.Background(), apiStyleClient, srv.URL+"/slow-header", DownloadOptions{
			OutputDir:   t.TempDir(),
			Filename:    "header.bin",
			IdleTimeout: 160 * time.Millisecond,
		})
		elapsed := time.Since(start)
		if !errors.Is(err, ErrNetworkIdle) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("长时间不返回响应头应返回超时错误，实际 %v", err)
		}
		if elapsed > 1200*time.Millisecond {
			t.Fatalf("响应头超时耗时过长: %v", elapsed)
		}
	})

	t.Run("cancel_and_pause_immediate", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(90 * time.Millisecond)
			cancel()
		}()
		start := time.Now()
		_, err := dl.Download(ctx, apiStyleClient, srv.URL+"/cancel-stream", DownloadOptions{
			OutputDir:   t.TempDir(),
			Filename:    "cancel.bin",
			IdleTimeout: 2 * time.Second,
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("取消/暂停应返回 context.Canceled，实际 %v", err)
		}
		if time.Since(start) > 1000*time.Millisecond {
			t.Fatalf("取消响应过慢: %v", time.Since(start))
		}
	})
}

func TestRangeRetryAndMetricsObservation(t *testing.T) {
	payload := bytes.Repeat([]byte("RANGE-RETRY-METRICS-BLOCK-012345"), 96*1024) // 3 MiB
	wantSum := sha256.Sum256(payload)
	var (
		totalReqs   atomic.Int32
		failedOnce  atomic.Bool
		bytesServed atomic.Int64
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalReqs.Add(1)
		w.Header().Set("ETag", `"range-metrics-v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		rng := r.Header.Get("Range")
		if !strings.HasPrefix(rng, "bytes=") {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			n, _ := w.Write(payload)
			bytesServed.Add(int64(n))
			return
		}
		spec := strings.TrimPrefix(rng, "bytes=")
		sStr, eStr, _ := strings.Cut(spec, "-")
		start, _ := strconv.Atoi(sStr)
		end := len(payload) - 1
		if eStr != "" {
			if parsed, err := strconv.Atoi(eStr); err == nil && parsed < end {
				end = parsed
			}
		}
		// 对第二个分块首请求注入一次 503 瞬时故障，验证单块重试而不是整文件重来
		if start > 0 && failedOnce.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		chunk := payload[start : end+1]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
		w.WriteHeader(http.StatusPartialContent)
		n, _ := w.Write(chunk)
		bytesServed.Add(int64(n))
	}))
	defer srv.Close()

	ctx := NewBudget(0).Task(context.Background(), 4, true, 0)
	out, err := New(srv.Client()).Download(ctx, srv.Client(), srv.URL+"/file.bin", DownloadOptions{
		OutputDir:    t.TempDir(),
		Filename:     "metrics.bin",
		ExpectedSize: int64(len(payload)),
		ChunkSize:    1 << 20,
		Resume:       true,
		MaxRetries:   3,
		RetryDelay:   15 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("分块重试下载失败: %v", err)
	}
	got, _ := os.ReadFile(out)
	if sha256.Sum256(got) != wantSum {
		t.Fatalf("分块重试下载内容校验失败")
	}
	if !failedOnce.Load() || totalReqs.Load() < 3 {
		t.Fatalf("应触发分块请求与瞬时 503 重试: reqs=%d failedOnce=%v", totalReqs.Load(), failedOnce.Load())
	}
	if bytesServed.Load() < int64(len(payload)) {
		t.Fatalf("实际传输字节数异常: served=%d expected=%d", bytesServed.Load(), len(payload))
	}
}

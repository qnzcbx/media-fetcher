package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestWeakRangeUsesOneCompleteRepresentation(t *testing.T) {
	for _, tc := range []struct {
		name, etag, modified string
		rangeOnly, capped    bool
	}{
		{name: "无验证器"},
		{name: "弱ETag", etag: `W/"same"`},
		{name: "秒级LastModified", modified: "Thu, 03 Dec 2026 12:00:00 GMT"},
		{name: "非法强ETag", etag: `"one", "two"`},
		{name: "仅支持Range", rangeOnly: true},
		{name: "仅支持短Range", rangeOnly: true, capped: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const size = 24
			var partial, complete atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.etag != "" {
					w.Header().Set("ETag", tc.etag)
				}
				if tc.modified != "" {
					w.Header().Set("Last-Modified", tc.modified)
				}
				if r.Header.Get("Range") == "" {
					complete.Add(1)
					if tc.rangeOnly {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					w.Write(bytes.Repeat([]byte{'b'}, size))
					return
				}
				start, end, ok := parseTestRangeHeader(r.Header.Get("Range"))
				if !ok || start < 0 || end >= size {
					t.Errorf("无效请求 %s", r.Header.Get("Range"))
					w.WriteHeader(400)
					return
				}
				n := partial.Add(1)
				if tc.capped && end-start+1 > 8 {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
				w.WriteHeader(http.StatusPartialContent)
				fill := byte('b')
				if n <= 2 && end-start+1 != size {
					fill = 'a'
				}
				w.Write(bytes.Repeat([]byte{fill}, int(end-start+1)))
			}))
			defer srv.Close()
			dir := t.TempDir()
			ctx := NewBudget(0).Task(WithWorkspace(t.Context(), dir), 4, true, 0)
			path, err := New(srv.Client()).Download(ctx, nil, srv.URL, DownloadOptions{OutputDir: dir, Filename: "media", ChunkSize: 8, ExpectedSize: size, Resume: true})
			if tc.capped {
				if err == nil {
					t.Fatal("跨响应拼装了弱验证文件")
				}
				if _, err := os.Stat(filepath.Join(dir, "media")); !os.IsNotExist(err) {
					t.Fatalf("发布了未验证文件: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, bytes.Repeat([]byte{'b'}, size)) {
				t.Fatalf("期望一个完整版本，实际 %q: %v", got, err)
			}
			wantPartial := int32(1)
			if tc.rangeOnly {
				wantPartial++
			}
			if partial.Load() != wantPartial || complete.Load() != 1 {
				t.Fatalf("Range=%d 完整GET=%d", partial.Load(), complete.Load())
			}
			if _, err := os.Stat(path + ".range.json"); !os.IsNotExist(err) {
				t.Fatalf("弱资源不应创建断点: %v", err)
			}
		})
	}
}

func TestCheckpointUsesSavedBoundariesAcrossSettings(t *testing.T) {
	const size int64 = 12 << 20
	const piece int64 = 1 << 20
	data := bytes.Repeat([]byte("abcdefgh"), int(size/8))
	var network atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lo, hi, ok := parseTestRangeHeader(r.Header.Get("Range"))
		if !ok || lo < 0 || hi >= size {
			t.Errorf("无效请求 %s", r.Header.Get("Range"))
			w.WriteHeader(400)
			return
		}
		w.Header().Set("ETag", `"fixture"`)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", lo, hi, size))
		w.WriteHeader(206)
		n, _ := w.Write(data[lo : hi+1])
		network.Add(int64(n))
	}))
	defer srv.Close()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := DownloadOptions{OutputDir: dir, Filename: "media", ChunkSize: piece, ExpectedSize: size, Resume: true}
	opts.OnProgress = func(n, _ int64) {
		if n >= piece {
			cancel()
		}
	}
	if _, err := New(srv.Client()).Download(NewBudget(0).Task(WithWorkspace(ctx, dir), 1, false, 0), nil, srv.URL, opts); err == nil {
		t.Fatal("暂停后发布文件")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "media.range.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved rangeCheckpoint
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Chunk != piece {
		t.Fatalf("检查点区间=%d，需要 %d", saved.Chunk, piece)
	}
	previousChunk := saved.Chunk
	confirmed := int64(0)
	for _, part := range saved.Pieces {
		confirmed += part.End - part.Start
	}
	opts.ChunkSize = 10 << 20
	opts.OnProgress = nil
	network.Store(0)
	path, err := New(srv.Client()).Download(NewBudget(0).Task(WithWorkspace(t.Context(), dir), 4, true, 0), nil, srv.URL, opts)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(path + ".range.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &saved); err != nil || saved.Chunk != previousChunk {
		t.Fatalf("恢复改变边界: %d %v", saved.Chunk, err)
	}
	if network.Load() != size-confirmed+1 {
		t.Fatalf("续传读取 %d，需要 %d", network.Load(), size-confirmed+1)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("续传内容不一致", err)
	}
}

func TestStrongRangeReplacementDuringTransferStartsFromFullResponse(t *testing.T) {
	const size = 24
	var ranged atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lo, hi, ok := parseTestRangeHeader(r.Header.Get("Range"))
		if !ok {
			w.Header().Set("ETag", "\"new\"")
			w.Write(bytes.Repeat([]byte{'n'}, size))
			return
		}
		n := ranged.Add(1)
		if n > 1 && r.Header.Get("If-Range") != "\"old\"" {
			t.Errorf("分片缺少原强验证器")
		}
		if n > 2 {
			w.Header().Set("ETag", "\"new\"")
			w.Write(bytes.Repeat([]byte{'n'}, size))
			return
		}
		w.Header().Set("ETag", "\"old\"")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", lo, hi, size))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(bytes.Repeat([]byte{'o'}, int(hi-lo+1)))
	}))
	defer server.Close()
	dir := t.TempDir()
	ctx := NewBudget(0).Task(WithWorkspace(t.Context(), dir), 1, false, 0)
	path, err := New(server.Client()).Download(ctx, nil, server.URL, DownloadOptions{
		OutputDir: dir, Filename: "changed", ChunkSize: 8, ExpectedSize: size, Resume: true})
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, bytes.Repeat([]byte{'n'}, size)) {
		t.Fatalf("替换表示未完整重下：%q %v", actual, err)
	}
}

package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/quark"
	"media-fetcher/pkg/cookiejar"
	"media-fetcher/pkg/vault"
)

func TestDownloadFileShareRangeRefreshResumeAndFolderSafety(t *testing.T) {
	// 生成 3 MiB 伪随机测试大文件（覆盖分块 Range 206 + SHA-256 内容完整性校验）与一个小压缩包。
	largePayload := bytes.Repeat([]byte("QUARK-RANGE-206-TEST-BLOCK-0123456789ABCDEF\n"), 70000)
	largeSum := sha256.Sum256(largePayload)
	zipPayload := []byte("PK\x03\x04fake-archive-content-kept-intact")

	var (
		expireFirstURL atomic.Bool
		rangeHits      atomic.Int32
		urlGeneration  atomic.Int32
	)
	expireFirstURL.Store(true)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1/clouddrive/share/sharepage/token":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"title": "设计素材", "stoken": "st-ok"},
			})
		case "/1/clouddrive/share/sharepage/detail":
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Query().Get("pdir_fid") {
			case "0":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 200, "code": 0,
					"metadata": map[string]any{"_total": 2},
					"data": map[string]any{"list": []map[string]any{
						{"fid": "dir-sub", "file_name": "素材包", "dir": true, "share_fid_token": "t-dir"},
						{"fid": "fid-zip", "file_name": "源码.zip", "size": len(zipPayload), "dir": false, "share_fid_token": "t-zip"},
					}},
				})
			case "dir-sub":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 200, "code": 0,
					"metadata": map[string]any{"_total": 1},
					"data": map[string]any{"list": []map[string]any{
						{"fid": "fid-large", "file_name": "大文件.bin", "size": len(largePayload), "dir": false, "share_fid_token": "t-large"},
					}},
				})
			}
		case "/1/clouddrive/file/download":
			w.Header().Set("Content-Type", "application/json")
			var body struct {
				FIDs []string `json:"fids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gen := urlGeneration.Add(1)
			fid := body.FIDs[0]
			size := len(zipPayload)
			if fid == "fid-large" {
				size = len(largePayload)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": []map[string]any{{
					"fid":          fid,
					"size":         size,
					"download_url": fmt.Sprintf("%s/cdn/%s?gen=%d", srv.URL, fid, gen),
				}},
			})
		case "/cdn/fid-large":
			// 首次下载模拟签名地址过期（HTTP 403），验证自动刷新后 Range 206 成功下载。
			if r.URL.Query().Get("gen") == "1" && expireFirstURL.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			serveRangeBytes(w, r, largePayload, `"etag-large-v1"`, &rangeHits)
		case "/cdn/fid-zip":
			serveRangeBytes(w, r, zipPayload, `"etag-zip-v1"`, nil)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cred, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("file-dl"))
	if err != nil {
		t.Fatal(err)
	}
	jar := cookiejar.New(quark.SiteID, "u1")
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	jar.SetCookies(req.URL, []*http.Cookie{{Name: "__puus", Value: "ok", Path: "/"}})
	if err := cred.RegisterOrUpdateAccount(&auth.Account{SiteID: quark.SiteID, AccountID: "u1", Name: "Tester", Status: auth.StatusActive}, jar); err != nil {
		t.Fatal(err)
	}

	ext := quark.New(cred)
	ext.SetTestEndpoints(srv.URL, srv.URL)

	outDir := t.TempDir()
	workDir := t.TempDir()
	// 预先放一个同名源码.zip 验证 PublishUnique 绝不覆盖已有文件。
	existingZip := filepath.Join(outDir, "源码.zip")
	if err := os.WriteFile(existingZip, []byte("USER-EXISTING-FILE"), 0600); err != nil {
		t.Fatal(err)
	}

	var outputs []FileShareItemOutput
	res, err := DownloadFileShare(
		context.Background(), ext, "https://pan.quark.cn/s/sample123456", "u1", outDir,
		extractor.FileDownloadOptions{
			Selections: []extractor.FileSelection{
				{ID: "dir-sub", ParentID: "0", Kind: extractor.FileKindDirectory},
				{ID: "fid-zip", ParentID: "0", Kind: extractor.FileKindFile},
			},
		},
		workDir,
		nil,
		FileShareCallbacks{
			OnDone: func(out FileShareItemOutput) { outputs = append(outputs, out) },
		},
	)
	if err != nil || res.Succeeded != 2 || res.Failed != 0 || len(outputs) != 2 {
		t.Fatalf("多级目录 + URL 刷新 + Range 下载失败: res=%+v err=%v outputs=%+v", res, err, outputs)
	}
	if rangeHits.Load() == 0 {
		t.Fatal("大文件未实际走 HTTP Range 206")
	}

	// 核验多级目录结构与完整字节内容
	largePath := filepath.Join(outDir, "素材包", "大文件.bin")
	gotLarge, err := os.ReadFile(largePath)
	if err != nil || sha256.Sum256(gotLarge) != largeSum {
		t.Fatalf("大文件内容或目录层级校验失败: err=%v len=%d", err, len(gotLarge))
	}
	// 核验已有同名文件未被覆盖，新文件自动顺延且分类为 "file"
	gotExisting, _ := os.ReadFile(existingZip)
	if string(gotExisting) != "USER-EXISTING-FILE" {
		t.Fatalf("不得覆盖用户已有同名文件: %q", string(gotExisting))
	}
	if outputs[1].Kind != "file" || outputs[1].FinalPath == existingZip {
		t.Fatalf("压缩包分类与安全顺延发布异常: %+v", outputs[1])
	}

	// 验证恢复时跳过已完成文件，不重复下载
	beforeGen := urlGeneration.Load()
	completed := map[string]bool{"fid-large": true, "fid-zip": true}
	resSkip, err := DownloadFileShare(
		context.Background(), ext, "https://pan.quark.cn/s/sample123456", "u1", outDir,
		extractor.FileDownloadOptions{
			Selections: []extractor.FileSelection{
				{ID: "dir-sub", ParentID: "0", Kind: extractor.FileKindDirectory},
				{ID: "fid-zip", ParentID: "0", Kind: extractor.FileKindFile},
			},
		},
		workDir, completed, FileShareCallbacks{},
	)
	if err != nil || resSkip.Succeeded != 2 || urlGeneration.Load() != beforeGen {
		t.Fatalf("已完成文件不应重复下载: res=%+v err=%v genDelta=%d", resSkip, err, urlGeneration.Load()-beforeGen)
	}

	if ClassifyLocalFileKind("demo.mp4") != "video" || ClassifyLocalFileKind("book.epub") != "document" ||
		ClassifyLocalFileKind("pack.7z") != "file" || ClassifyLocalFileKind("setup.exe") != "file" {
		t.Fatal("本地文件类型分类异常")
	}
	if !errors.Is(ensureSafeParentDir(outDir, filepath.Join(outDir, "..", "escape.txt")), quark.ErrUnsafePath) {
		t.Fatal("必须拒绝越界目标目录")
	}
}

func serveRangeBytes(w http.ResponseWriter, r *http.Request, data []byte, etag string, hits *atomic.Int32) {
	w.Header().Set("ETag", etag)
	w.Header().Set("Accept-Ranges", "bytes")
	rng := r.Header.Get("Range")
	if strings.HasPrefix(rng, "bytes=") {
		if hits != nil {
			hits.Add(1)
		}
		spec := strings.TrimPrefix(rng, "bytes=")
		sStr, eStr, _ := strings.Cut(spec, "-")
		start, _ := strconv.Atoi(sStr)
		end := len(data) - 1
		if eStr != "" {
			if parsedEnd, err := strconv.Atoi(eStr); err == nil && parsedEnd < end {
				end = parsedEnd
			}
		}
		chunk := data[start : end+1]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(chunk)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

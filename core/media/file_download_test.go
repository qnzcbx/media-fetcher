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
	"media-fetcher/pkg/fsutil"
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
	if !errors.Is(fsutil.EnsureSafeParentDir(outDir, filepath.Join(outDir, "..", "escape.txt")), fsutil.ErrUnsafePath) {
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

func TestDownloadFileShareCrossSignedURLContentChangeAndCleanupFailure(t *testing.T) {
	// 构造两个完全等长（5 MiB）但内容与 ETag 不同的版本，验证跨签名地址刷新与内容变化绝不发生静默拼接。
	size := 5 << 20
	payloadV1 := bytes.Repeat([]byte("VERSION-1-CONTENT-ABCDEF01234567"), size/32)
	payloadV2 := bytes.Repeat([]byte("VERSION-2-MUTATED-9876543210FEDC"), size/32)
	sumV2 := sha256.Sum256(payloadV2)

	var (
		genCounter      atomic.Int32
		gen1ChunkServed atomic.Bool
		cleanupFailMode atomic.Bool
		deleteReqCount  atomic.Int32
	)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1/clouddrive/share/sharepage/token":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"title": "跨地址测试", "stoken": "st-x"},
			})
		case "/1/clouddrive/share/sharepage/detail":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"metadata": map[string]any{"_total": 1},
				"data": map[string]any{"list": []map[string]any{
					{"fid": "f-big", "file_name": "mutating.bin", "size": size, "dir": false, "share_fid_token": "t-big"},
				}},
			})
		case "/1/clouddrive/member":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"use_capacity": 0, "total_capacity": 10 << 30},
			})
		case "/1/clouddrive/file/sort":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"list": []map[string]any{
					{"fid": "temp-root", "file_name": "MFetch 临时转存", "dir": true},
				}},
			})
		case "/1/clouddrive/file":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"fid": "tr-sub-cleanup-fail"},
			})
		case "/1/clouddrive/share/sharepage/save":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"task_id": "sv-1"},
			})
		case "/1/clouddrive/task":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"status": 2, "finished_at": 1, "save_as": map[string]any{"save_as_top_fids": []string{"saved-big"}}},
			})
		case "/1/clouddrive/file/delete":
			deleteReqCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if cleanupFailMode.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 500, "code": 50000, "message": "cloud delete error"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 200, "code": 0, "data": map[string]any{}})
		case "/1/clouddrive/file/download":
			w.Header().Set("Content-Type", "application/json")
			var body struct {
				FIDs []string `json:"fids"`
				Pwd  string   `json:"pwd_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if cleanupFailMode.Load() && body.Pwd != "" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 403, "code": 23018, "message": "need transfer"})
				return
			}
			gen := genCounter.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": []map[string]any{{"fid": body.FIDs[0], "size": size, "download_url": fmt.Sprintf("%s/cdn/big?gen=%d", srv.URL, gen)}},
			})
		case "/cdn/big":
			gen := r.URL.Query().Get("gen")
			if gen == "1" {
				// 首个签名地址：先成功下发首个分块，随后在第二块返回 HTTP 403 模拟签名过期。
				rng := r.Header.Get("Range")
				if strings.HasPrefix(rng, "bytes=0-") {
					gen1ChunkServed.Store(true)
					serveRangeBytes(w, r, payloadV1, `"etag-v1"`, nil)
					return
				}
				w.WriteHeader(http.StatusForbidden)
				return
			}
			// 第二个签名地址：同大小但内容与强 ETag 已更新为 V2，必须安全重下而不得把 V1 首块拼进 V2。
			serveRangeBytes(w, r, payloadV2, `"etag-v2"`, nil)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cred, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("cross-url"))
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
	var outputs []FileShareItemOutput
	res, err := DownloadFileShare(
		context.Background(), ext, "https://pan.quark.cn/s/crossurl1234", "u1", outDir,
		extractor.FileDownloadOptions{
			TaskID: "cross-url-1",
			Selections: []extractor.FileSelection{
				{ID: "f-big", ParentID: "0", Kind: extractor.FileKindFile},
			},
		},
		workDir, nil,
		FileShareCallbacks{
			OnDone: func(out FileShareItemOutput) { outputs = append(outputs, out) },
		},
	)
	if err != nil || res.Succeeded != 1 || len(outputs) != 1 {
		t.Fatalf("跨签名地址刷新后应安全重下并成功: res=%+v err=%v", res, err)
	}
	if !gen1ChunkServed.Load() {
		t.Fatal("未先完成首个分块就跳过了第一代地址")
	}
	gotBytes, err := os.ReadFile(outputs[0].FinalPath)
	if err != nil || sha256.Sum256(gotBytes) != sumV2 {
		t.Fatal("检测到跨签名地址旧分块与同大小新内容错误拼接！")
	}

	// 验证本地下载成功但云端临时副本清理失败时：本地保持成功，且回调携带 CleanupFailed 与重试目标。
	cleanupFailMode.Store(true)
	outputs = nil
	res2, err2 := DownloadFileShare(
		context.Background(), ext, "https://pan.quark.cn/s/crossurl1234", "u1", t.TempDir(),
		extractor.FileDownloadOptions{
			TaskID:              "cleanup-fail-1",
			ConfirmTransfer:     true,
			CleanupTempTransfer: true,
			Selections: []extractor.FileSelection{
				{ID: "f-big", ParentID: "0", Kind: extractor.FileKindFile},
			},
		},
		t.TempDir(), nil,
		FileShareCallbacks{
			OnDone: func(out FileShareItemOutput) { outputs = append(outputs, out) },
		},
	)
	if err2 != nil || res2.Succeeded != 1 || len(outputs) != 1 {
		t.Fatalf("云端临时副本清理失败不应推翻本地下载成功状态: res=%+v err=%v", res2, err2)
	}
	if !outputs[0].CleanupFailed || outputs[0].CleanupTempDirFID != "tr-sub-cleanup-fail" {
		t.Fatalf("应明确回报云端清理失败及待重试临时目录: %+v", outputs[0])
	}
	// 接口恢复后，调用方可使用回报的目标重试清理成功
	cleanupFailMode.Store(false)
	if err := ext.CleanupTransfer(context.Background(), outputs[0].CleanupAccountID, outputs[0].CleanupTempDirFID); err != nil {
		t.Fatalf("重试清理失败的临时目录应成功: %v", err)
	}

	// 验证下载失败（上下文取消）且云端清理同时失败时：保留原下载取消错误、不标为成功、且通过 OnCleanupError 回报待重试目标。
	cleanupFailMode.Store(true)
	cancelCtx, cancelNow := context.WithCancel(context.Background())
	var cleanupAlertTempFID string
	resFail, errFail := DownloadFileShare(
		cancelCtx, ext, "https://pan.quark.cn/s/crossurl1234", "u1", t.TempDir(),
		extractor.FileDownloadOptions{
			TaskID:              "cancel-cleanup-fail",
			ConfirmTransfer:     true,
			CleanupTempTransfer: true,
			Selections: []extractor.FileSelection{
				{ID: "f-big", ParentID: "0", Kind: extractor.FileKindFile},
			},
		},
		t.TempDir(), nil,
		FileShareCallbacks{
			OnProgress: func(_ extractor.FileItem, downloaded, _ int64) {
				if downloaded > 0 {
					cancelNow()
				}
			},
			OnCleanupError: func(_ extractor.FileItem, _, tempDirFID string, _ error) {
				cleanupAlertTempFID = tempDirFID
			},
		},
	)
	if !errors.Is(errFail, context.Canceled) || resFail.Succeeded != 0 {
		t.Fatalf("取消且清理失败时必须保留原取消错误且不得标为成功: res=%+v err=%v", resFail, errFail)
	}
	if cleanupAlertTempFID != "tr-sub-cleanup-fail" {
		t.Fatalf("取消路径云端清理失败应通过 OnCleanupError 上报临时目录，实际 %q", cleanupAlertTempFID)
	}
	cleanupFailMode.Store(false)
	if err := ext.CleanupTransfer(context.Background(), "u1", cleanupAlertTempFID); err != nil {
		t.Fatalf("取消路径失败的临时目录重试清理应成功: %v", err)
	}
}

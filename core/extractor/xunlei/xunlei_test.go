package xunlei

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/cookiejar"
	"media-fetcher/pkg/vault"
)

func makeJWT(sub string, exp int64) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body, _ := json.Marshal(map[string]any{"sub": sub, "exp": exp})
	return hdr + "." + base64.RawURLEncoding.EncodeToString(body) + ".sig"
}

func setupXunleiCredService(t *testing.T, accessToken, refreshToken string) *auth.CredentialService {
	t.Helper()
	svc, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("xl-unit"))
	if err != nil {
		t.Fatalf("NewCredentialService: %v", err)
	}
	jar := cookiejar.New("xunlei", "uid-888")
	acc := &auth.Account{
		SiteID:    "xunlei",
		AccountID: "uid-888",
		Name:      "迅雷测试账号",
		Status:    auth.StatusActive,
	}
	if err := svc.RegisterOrUpdateAccount(acc, jar); err != nil {
		t.Fatalf("RegisterOrUpdateAccount: %v", err)
	}
	client, err := svc.GetClient("xunlei", "uid-888")
	if err != nil {
		t.Fatalf("GetClient: %v", err)
	}
	err = auth.WriteXunleiTokens(client, &auth.XunleiTokenBundle{
		AccessToken:      accessToken,
		RefreshToken:     refreshToken,
		CaptchaToken:     "ck0.valid",
		DeviceID:         "dev-unit-01",
		ClientID:         auth.XunleiClientID,
		ClientVersion:    auth.XunleiClientVersion,
		ExpiresAt:        time.Now().Add(2 * time.Hour).Unix(),
		CaptchaExpiresAt: time.Now().Add(4 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("WriteXunleiTokens: %v", err)
	}
	return svc
}

func TestParseShareURLAndCleanSource(t *testing.T) {
	cases := []struct {
		raw       string
		wantOK    bool
		wantID    string
		wantPwd   string
		wantClean string
	}{
		{
			raw:       "https://pan.xunlei.com/s/VN_abc123XYZ-987?pwd=ab12#",
			wantOK:    true,
			wantID:    "VN_abc123XYZ-987",
			wantPwd:   "ab12",
			wantClean: "https://pan.xunlei.com/s/VN_abc123XYZ-987",
		},
		{
			raw:       "我用迅雷云盘分享了测试资料，链接：https://pan.xunlei.com/s/VOm987654321 提取码：k9p2 复制这段内容打开迅雷",
			wantOK:    true,
			wantID:    "VOm987654321",
			wantPwd:   "k9p2",
			wantClean: "https://pan.xunlei.com/s/VOm987654321",
		},
		{
			raw:    "magnet:?xt=urn:btih:0123456789abcdef",
			wantOK: false,
		},
		{
			raw:    "thunder://QUFodHRwOi8vZXhhbXBsZS5jb20vYS56aXBaWg==",
			wantOK: false,
		},
		{
			raw:    "ed2k://|file|test.zip|1234|abcdef|/",
			wantOK: false,
		},
		{
			raw:    "https://pan.xunlei.com/my",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		got, ok := ParseShareURL(tc.raw)
		if ok != tc.wantOK {
			t.Fatalf("ParseShareURL(%q) ok=%v want=%v", tc.raw, ok, tc.wantOK)
		}
		if !ok {
			continue
		}
		if got.ShareID != tc.wantID || got.Passcode != tc.wantPwd || got.CanonicalURL != tc.wantClean {
			t.Fatalf("ParseShareURL(%q) = %+v, want id=%s pwd=%s clean=%s", tc.raw, got, tc.wantID, tc.wantPwd, tc.wantClean)
		}
		if cleaned := CleanSource(tc.raw); cleaned != tc.wantClean {
			t.Fatalf("CleanSource(%q) = %q, want %q", tc.raw, cleaned, tc.wantClean)
		}
	}
}

func TestXunleiExtractNeedsLoginWhenNoAccount(t *testing.T) {
	svc, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("empty"))
	if err != nil {
		t.Fatal(err)
	}
	ext := New(svc)
	res, err := ext.Extract(context.Background(), "https://pan.xunlei.com/s/VN_NoLoginTest123?pwd=abcd", extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("Extract without login should return NeedsLogin result, got err: %v", err)
	}
	if res.FileShare == nil || !res.FileShare.NeedsLogin || res.FileShare.AccessState != extractor.FileAccessLoginRequired {
		t.Fatalf("expected NeedsLogin FileShareWork, got %+v", res.FileShare)
	}
	if strings.Contains(res.SourceURL, "pwd=") {
		t.Fatalf("SourceURL leaked passcode: %s", res.SourceURL)
	}
}

func TestXunleiFullBrowseExpandTransferDownloadAndCleanup(t *testing.T) {
	ctx := context.Background()
	fileBytes := []byte("XUNLEI-MOCK-DOWNLOAD-PAYLOAD-中文内容-0123456789")
	wantHash := sha256.Sum256(fileBytes)

	var (
		mu             sync.Mutex
		deletedIDs     []string
		createdDirID   = "tmp-dir-001"
		restoredFileID = "restored-file-001"
		tokenRefreshes atomic.Int32
		cdnSawAuth     atomic.Bool
	)
	oldToken := makeJWT("uid-888", time.Now().Add(2*time.Hour).Unix())
	newToken := makeJWT("uid-888", time.Now().Add(4*time.Hour).Unix())

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cdn/download/book.epub":
			if r.Header.Get("Authorization") != "" {
				cdnSawAuth.Store(true)
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(fileBytes)
			return
		case "/v1/auth/token":
			tokenRefreshes.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  newToken,
				"refresh_token": "refresh-next",
				"expires_in":    7200,
			})
			return
		case "/v1/shield/captcha/init":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"captcha_token": "ck0.refreshed",
				"expires_in":    300,
			})
			return
		}

		// 模拟一次 401 触发受限单次续期
		if r.Header.Get("Authorization") == "Bearer "+oldToken && r.URL.Path == "/drive/v1/about" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "unauthenticated", "error_code": 16})
			return
		}

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/drive/v1/share":
			pwd := r.URL.Query().Get("pass_code")
			if pwd == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"share_status": "PASS_CODE_EMPTY"})
				return
			}
			if pwd != "ok88" {
				_ = json.NewEncoder(w).Encode(map[string]any{"share_status": "PASS_CODE_ERROR"})
				return
			}
			if r.URL.Query().Get("page_token") == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"share_status":    "OK",
					"title":           "迅雷测试分享包",
					"pass_code_token": "pct-valid-999",
					"next_page_token": "root-p2",
					"files": []map[string]any{
						// 模拟迅雷真实根目录条目携带分享者私人网盘 parent_id
						{"id": "dir-1", "parent_id": "sharer-private-parent-999", "kind": "drive#folder", "name": "合集目录", "size": "0"},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"share_status":    "OK",
				"title":           "迅雷测试分享包",
				"pass_code_token": "pct-valid-999",
				"files": []map[string]any{
					{"id": "file-root-2", "parent_id": "", "kind": "drive#file", "name": "说明.txt", "size": 128},
				},
			})

		case "/drive/v1/share/detail":
			if r.URL.Query().Get("parent_id") == "dir-1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"files": []map[string]any{
						{
							"id":             "file-inner-1",
							"parent_id":      "dir-1",
							"kind":           "drive#file",
							"name":           "../恶意穿越_测试.epub",
							"size":           "45",
							"file_extension": "epub",
							"modified_time":  "2026-12-06T08:00:00Z",
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"files": []any{}})

		case "/drive/v1/about":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"quota": map[string]any{
					"usage": "1048576",
					"limit": "10737418240",
				},
			})

		case "/drive/v1/files":
			if r.Method == http.MethodPost {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"file": map[string]any{"id": createdDirID},
				})
				return
			}

		case "/drive/v1/share/restore":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"params": map[string]any{
					"trace_file_ids": `{"file-inner-1":"` + restoredFileID + `"}`,
				},
			})

		case "/drive/v1/files/" + restoredFileID:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   restoredFileID,
				"size": len(fileBytes),
				"links": map[string]any{
					"application/octet-stream": map[string]any{
						"url": srv.URL + "/cdn/download/book.epub",
					},
				},
			})

		case "/drive/v1/files:batchDelete":
			var req struct {
				IDs []string `json:"ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			deletedIDs = append(deletedIDs, req.IDs...)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := setupXunleiCredService(t, oldToken, "refresh-initial")
	ext := New(svc)
	ext.SetTestEndpoints(srv.URL, srv.URL)
	shareURL := "https://pan.xunlei.com/s/VN_ShareTest001"

	// 1. 缺提取码 -> NeedsPasscode
	r1, err := ext.Extract(ctx, shareURL, extractor.ExtractOptions{})
	if err != nil || !r1.FileShare.NeedsPasscode || r1.FileShare.AccessState != extractor.FileAccessPasscodeRequired {
		t.Fatalf("expected passcode required, got %+v err=%v", r1, err)
	}
	// 2. 错提取码 -> PasscodeInvalid
	r2, err := ext.Extract(ctx, shareURL, extractor.ExtractOptions{Passcode: "bad0"})
	if err != nil || !r2.FileShare.NeedsPasscode || r2.FileShare.AccessState != extractor.FileAccessPasscodeInvalid {
		t.Fatalf("expected passcode invalid, got %+v err=%v", r2, err)
	}
	// 3. 正确提取码 -> 首屏 + 分页
	r3, err := ext.Extract(ctx, shareURL, extractor.ExtractOptions{Passcode: "ok88"})
	if err != nil || r3.FileShare == nil || len(r3.FileShare.Items) != 1 || !r3.FileShare.HasMore {
		t.Fatalf("expected root page 1 with HasMore, got %+v err=%v", r3, err)
	}
	p2, err := ext.ListShareDirectory(ctx, shareURL, "ok88", "", "", 2)
	if err != nil || len(p2.Items) != 1 || p2.Items[0].ID != "file-root-2" || p2.HasMore {
		t.Fatalf("expected root page 2, got %+v err=%v", p2, err)
	}

	// 4. 递归展开文件夹 + 路径安全清洗
	expanded, err := ext.ExpandFileSelections(ctx, shareURL, "ok88", "", []extractor.FileSelection{
		{ID: "dir-1", ParentID: "", Kind: extractor.FileKindDirectory},
	})
	if err != nil || len(expanded) != 1 {
		t.Fatalf("ExpandFileSelections failed: %+v err=%v", expanded, err)
	}
	if strings.Contains(expanded[0].RelativePath, "../") || strings.HasPrefix(expanded[0].RelativePath, "/") {
		t.Fatalf("RelativePath was not sanitized: %q", expanded[0].RelativePath)
	}

	// 5. 未确认转存 -> 触发 token 401 自动续期一次并返回 TransferRequirement
	_, _, err = ext.ResolveFileDownload(ctx, shareURL, "", expanded[0], extractor.FileDownloadOptions{
		TaskID:          "task-1",
		Passcode:        "ok88",
		ConfirmTransfer: false,
	})
	var trReq *extractor.TransferRequirement
	if !errors.As(err, &trReq) || trReq.FreeBytes <= 0 {
		t.Fatalf("expected TransferRequirement, got err=%v", err)
	}
	if tokenRefreshes.Load() != 1 {
		t.Fatalf("expected exactly 1 bounded token refresh, got %d", tokenRefreshes.Load())
	}

	// 6. 确认转存 -> 创建隔离目录 -> restore -> 取直链 -> 匿名下载
	plan, dlClient, err := ext.ResolveFileDownload(ctx, shareURL, "", expanded[0], extractor.FileDownloadOptions{
		TaskID:              "task-1",
		Passcode:            "ok88",
		ConfirmTransfer:     true,
		CleanupTempTransfer: true,
	})
	if err != nil || plan == nil || plan.TempTransferDirFID != createdDirID {
		t.Fatalf("ResolveFileDownload confirmed failed: plan=%+v err=%v", plan, err)
	}
	resp, err := dlClient.Get(plan.URL)
	if err != nil {
		t.Fatalf("download failed: %v", err)
	}
	gotBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if sha256.Sum256(gotBytes) != wantHash {
		t.Fatal("downloaded payload SHA-256 mismatch")
	}
	if cdnSawAuth.Load() {
		t.Fatal("CDN download request must NOT send Bearer Authorization header")
	}

	// 7. 拒绝删除非本任务目录；正常删除本任务临时目录
	if err := ext.CleanupTransfer(ctx, "", "user-own-dir-999"); err == nil {
		t.Fatal("CleanupTransfer must reject directory not created by task")
	}
	if err := ext.CleanupTransfer(ctx, "", plan.TempTransferDirFID); err != nil {
		t.Fatalf("CleanupTransfer failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(deletedIDs) != 1 || deletedIDs[0] != createdDirID {
		t.Fatalf("expected batchDelete [%s], got %v", createdDirID, deletedIDs)
	}
}

func TestResolveFileDownloadCleanupOnFailurePaths(t *testing.T) {
	newFixture := func(t *testing.T, restoreErr, urlErr, deleteErr bool) (*Extractor, *[]string, *int, func(bool)) {
		t.Helper()
		var (
			mu          sync.Mutex
			deletedIDs  []string
			dirSeq      int
			failURLFlag = urlErr
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/drive/v1/share":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"share_status":    "OK",
					"title":           "异常路径测试分享",
					"pass_code_token": "pct-ok",
					"files": []map[string]any{
						{"id": "share-file-1", "parent_id": "", "kind": "drive#file", "name": "demo.flac", "size": "1024"},
					},
				})
			case "/drive/v1/about":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"quota": map[string]any{"usage": "1024", "limit": "1073741824"},
				})
			case "/drive/v1/files":
				if r.Method == http.MethodPost {
					mu.Lock()
					dirSeq++
					id := "temp-dir-x-" + strconv.Itoa(dirSeq)
					mu.Unlock()
					_ = json.NewEncoder(w).Encode(map[string]any{"file": map[string]any{"id": id}})
					return
				}
			case "/drive/v1/share/restore":
				if restoreErr {
					w.WriteHeader(http.StatusInternalServerError)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "restore_failed", "error_description": "模拟转存失败"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"params": map[string]any{
						"trace_file_ids": `{"share-file-1":"restored-file-1"}`,
					},
				})
			case "/drive/v1/files/share-file-1":
				// 非本人网盘文件，触发转存流程
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "not_found"})
			case "/drive/v1/files/restored-file-1":
				mu.Lock()
				shouldFail := failURLFlag
				mu.Unlock()
				if shouldFail {
					w.WriteHeader(http.StatusBadGateway)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "upstream_bad_gateway", "error_description": "获取直链失败"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":   "restored-file-1",
					"size": 1024,
					"links": map[string]any{
						"application/octet-stream": map[string]any{
							"url": "http://" + r.Host + "/cdn/demo.flac",
						},
					},
				})
			case "/drive/v1/files:batchDelete":
				var body struct {
					IDs []string `json:"ids"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				deletedIDs = append(deletedIDs, body.IDs...)
				mu.Unlock()
				if deleteErr {
					w.WriteHeader(http.StatusServiceUnavailable)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "delete_unavailable", "error_description": "删除接口异常"})
					return
				}
				_, _ = w.Write([]byte(`{}`))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)

		tok := makeJWT("uid-888", time.Now().Add(time.Hour).Unix())
		svc := setupXunleiCredService(t, tok, "ref-valid")
		ext := New(svc)
		ext.SetTestEndpoints(srv.URL, srv.URL)
		ext.cleanupRetryDelay = time.Millisecond
		return ext, &deletedIDs, &dirSeq, func(v bool) {
			mu.Lock()
			failURLFlag = v
			mu.Unlock()
		}
	}

	ctx := context.Background()
	shareURL := "https://pan.xunlei.com/s/VP8DDDKSq_6eMeel3jxDLF4xA1"
	file := extractor.FileItem{ID: "share-file-1", Name: "demo.flac", RelativePath: "demo.flac", Size: 1024}
	opts := extractor.FileDownloadOptions{TaskID: "task-err-1", ConfirmTransfer: true, CleanupTempTransfer: true}

	t.Run("fetchURL失败时自动清理本次临时目录且不留转存缓存", func(t *testing.T) {
		ext, deletedIDs, _, _ := newFixture(t, false, true, false)
		_, _, err := ext.ResolveFileDownload(ctx, shareURL, "uid-888", file, opts)
		if err == nil {
			t.Fatal("expected error when fetchRestoredDownloadURL fails")
		}
		if len(*deletedIDs) != 1 || (*deletedIDs)[0] != "temp-dir-x-1" {
			t.Fatalf("expected temp-dir-x-1 to be cleaned up, got %v", *deletedIDs)
		}
		ext.mu.Lock()
		remDirs := len(ext.createdTempDirs)
		remTransferred := len(ext.transferred)
		ext.mu.Unlock()
		if remDirs != 0 || remTransferred != 0 {
			t.Fatalf("expected clean state after rollback, dirs=%d transferred=%d", remDirs, remTransferred)
		}
	})

	t.Run("fetchURL失败且清理也失败时保留原始错误与清理告警", func(t *testing.T) {
		ext, _, _, _ := newFixture(t, false, true, true)
		_, _, err := ext.ResolveFileDownload(ctx, shareURL, "uid-888", file, opts)
		if err == nil {
			t.Fatal("expected combined error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "获取直链失败") || !strings.Contains(msg, "清理临时转存目录 temp-dir-x-1 失败") {
			t.Fatalf("expected both original error and cleanup warning, got: %s", msg)
		}
		if err := ext.CleanupTransfer(ctx, "uid-888", "user-own-dir"); err == nil {
			t.Fatal("must never delete non-owned user directory")
		}
	})

	t.Run("restore失败且清理也失败时保留原始错误与清理告警", func(t *testing.T) {
		ext, _, _, _ := newFixture(t, true, false, true)
		_, _, err := ext.ResolveFileDownload(ctx, shareURL, "uid-888", file, opts)
		if err == nil {
			t.Fatal("expected combined error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "模拟转存失败") || !strings.Contains(msg, "清理临时转存目录 temp-dir-x-1 失败") {
			t.Fatalf("expected both restore error and cleanup warning, got: %s", msg)
		}
	})

	t.Run("已有转存的刷新恢复路径失败时不提前删除交由外层任务清理", func(t *testing.T) {
		ext, deletedIDs, _, setFailURL := newFixture(t, false, false, false)
		plan, _, err := ext.ResolveFileDownload(ctx, shareURL, "uid-888", file, opts)
		if err != nil || plan == nil || plan.TempTransferDirFID != "temp-dir-x-1" {
			t.Fatalf("initial resolve failed: plan=%+v err=%v", plan, err)
		}
		// 模拟刷新地址时临时失败：不销毁已交付给外层的临时目录，保证合法刷新/恢复链路
		setFailURL(true)
		if _, _, err := ext.ResolveFileDownload(ctx, shareURL, "uid-888", file, opts); err == nil {
			t.Fatal("expected refresh error")
		}
		if len(*deletedIDs) != 0 {
			t.Fatalf("refresh failure must not prematurely delete handed-off temp dir, got %v", *deletedIDs)
		}
		// 随后外层任务恢复成功后仍可正常清理
		if err := ext.CleanupTransfer(ctx, "uid-888", plan.TempTransferDirFID); err != nil {
			t.Fatalf("outer cleanup failed: %v", err)
		}
		if len(*deletedIDs) != 1 || (*deletedIDs)[0] != "temp-dir-x-1" {
			t.Fatalf("expected outer cleanup to delete temp-dir-x-1, got %v", *deletedIDs)
		}
	})
}

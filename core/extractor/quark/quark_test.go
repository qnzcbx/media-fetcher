package quark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/cookiejar"
	"media-fetcher/pkg/fsutil"
	"media-fetcher/pkg/vault"
)

func TestParseShareInputAndCleanSource(t *testing.T) {
	cases := []struct {
		raw      string
		wantID   string
		wantPwd  string
		wantURL  string
		wantFail bool
	}{
		{
			raw:     "分享文件：设计素材合集\n链接：https://pan.quark.cn/s/abcdef123456\n提取码：1234",
			wantID:  "abcdef123456",
			wantPwd: "1234",
			wantURL: "https://pan.quark.cn/s/abcdef123456",
		},
		{
			raw:     "https://pan.quark.cn/s/8d080634f207?pwd=mJJ8&entry=share#top",
			wantID:  "8d080634f207",
			wantPwd: "mJJ8",
			wantURL: "https://pan.quark.cn/s/8d080634f207",
		},
		{
			// 文案中包含四位年份 2026，不得误判为提取码。
			raw:     "2026 年度资料 https://pan.quark.cn/s/ab580c0dab5b 请查收",
			wantID:  "ab580c0dab5b",
			wantPwd: "",
			wantURL: "https://pan.quark.cn/s/ab580c0dab5b",
		},
		{raw: "https://pan.quark.cn/", wantFail: true},
		{raw: "https://pan.quark.cn.evil.org/s/abcdef123456", wantFail: true},
		{raw: "https://pan.quark.cn:8443/s/abcdef123456", wantFail: true},
		{raw: "https://user:pass@pan.quark.cn/s/abcdef123456", wantFail: true},
	}

	for _, tc := range cases {
		id, pwd, err := ParseShareInput(tc.raw)
		if tc.wantFail {
			if err == nil {
				t.Fatalf("应拒绝非法输入 %q，但解析成功 id=%q", tc.raw, id)
			}
			if CleanSource(tc.raw) != "" {
				t.Fatalf("非法输入 CleanSource 应返回空: %q", tc.raw)
			}
			continue
		}
		if err != nil || id != tc.wantID || pwd != tc.wantPwd {
			t.Fatalf("ParseShareInput(%q) = (%q, %q, %v)，期望 (%q, %q, nil)", tc.raw, id, pwd, err, tc.wantID, tc.wantPwd)
		}
		if got := CleanSource(tc.raw); got != tc.wantURL {
			t.Fatalf("CleanSource(%q) = %q，期望 %q（不得泄露提取码）", tc.raw, got, tc.wantURL)
		}
	}
}

func TestPathSafetyAndSanitization(t *testing.T) {
	if got := fsutil.SanitizeSegment("CON.txt", "file"); got != "_CON.txt" {
		t.Fatalf("Windows 保留名应加前缀，实际 %q", got)
	}
	if got := fsutil.SanitizeSegment("a<b>:c|d?.zip", "file"); got != "a_b__c_d_.zip" {
		t.Fatalf("非法字符应替换，实际 %q", got)
	}
	for _, bad := range []string{"../evil.txt", "a/../../b", `C:\Windows\win.ini`, "/etc/passwd", "a/\x00/b", ""} {
		if _, err := fsutil.ValidateLogicalRelativePath(bad); err == nil {
			t.Fatalf("应拒绝越界或非法逻辑路径 %q", bad)
		}
	}
	root := t.TempDir()
	target, err := fsutil.SafeTargetPath(root, "设计素材/图片/cover.png")
	if err != nil || !strings.HasPrefix(target, filepath.Clean(root)) {
		t.Fatalf("合法多级目录路径映射失败: target=%q err=%v", target, err)
	}
}

func TestQuarkSharePasscodeBrowseExpandAndDownload(t *testing.T) {
	var (
		tokenCalls    atomic.Int32
		saveCalls     atomic.Int32
		deleteCalled  atomic.Bool
		directAllowed atomic.Bool
		deletedMu     sync.Mutex
		deletedFIDs   []string
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/1/clouddrive/share/sharepage/token":
			tokenCalls.Add(1)
			var body struct {
				PwdID    string `json:"pwd_id"`
				Passcode string `json:"passcode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.PwdID == "expired99999" {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 404, "code": 41006, "message": "分享不存在"})
				return
			}
			if body.Passcode == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 200, "code": 41008, "message": "需要提取码"})
				return
			}
			if body.Passcode != "mJJ8" {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 200, "code": 41007, "message": "提取码错误"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"title": "设计素材合集", "stoken": "valid-stoken-123"},
			})

		case "/1/clouddrive/share/sharepage/detail":
			pdir := r.URL.Query().Get("pdir_fid")
			switch pdir {
			case "0":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 200, "code": 0,
					"metadata": map[string]any{"_total": 2},
					"data": map[string]any{"list": []map[string]any{
						{"fid": "dir-images", "file_name": "图片", "size": 0, "dir": true, "pdir_fid": "owner-private", "share_fid_token": "tok-dir"},
						{"fid": "file-zip", "file_name": "源码.zip", "size": 1024, "dir": false, "pdir_fid": "owner-private", "share_fid_token": "tok-zip"},
					}},
				})
			case "dir-images":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 200, "code": 0,
					"metadata": map[string]any{"_total": 2},
					"data": map[string]any{"list": []map[string]any{
						{"fid": "file-img1", "file_name": "Cover.png", "size": 512, "dir": false, "share_fid_token": "tok-img1"},
						// 大小写同名冲突测试
						{"fid": "file-img2", "file_name": "cover.png", "size": 512, "dir": false, "share_fid_token": "tok-img2"},
					}},
				})
			case "dir-cycle":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 200, "code": 0,
					"metadata": map[string]any{"_total": 1},
					"data": map[string]any{"list": []map[string]any{
						{"fid": "dir-cycle", "file_name": "self", "dir": true},
					}},
				})
			}

		case "/1/clouddrive/file/download":
			var body struct {
				FIDs   []string `json:"fids"`
				Stoken string   `json:"stoken"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			hasCookie := strings.Contains(r.Header.Get("Cookie"), "__puus=valid")
			if body.Stoken != "" {
				if !hasCookie {
					w.WriteHeader(http.StatusUnauthorized)
					_ = json.NewEncoder(w).Encode(map[string]any{"status": 401, "code": 31001, "message": "require login"})
					return
				}
				if !directAllowed.Load() {
					w.WriteHeader(http.StatusForbidden)
					_ = json.NewEncoder(w).Encode(map[string]any{"status": 403, "code": 23018, "message": "direct limited"})
					return
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": []map[string]any{{
					"fid":          body.FIDs[0],
					"file_name":    "源码.zip",
					"size":         1024,
					"download_url": srv.URL + "/cdn/file.bin",
				}},
			})

		case "/1/clouddrive/member":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"nickname": "测试用户", "use_capacity": 1000, "total_capacity": 1000000},
			})

		case "/1/clouddrive/file/sort":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"list": []map[string]any{}},
			})

		case "/1/clouddrive/file":
			var body struct {
				ParentFID string `json:"pdir_fid"`
				FileName  string `json:"file_name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			fid := "personal-mfetch-dir"
			if body.ParentFID != "0" && strings.HasPrefix(body.FileName, "tr_") {
				fid = "temp-subdir-" + body.FileName
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"fid": fid},
			})

		case "/1/clouddrive/share/sharepage/save":
			saveCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"task_id": "task-save-1"},
			})

		case "/1/clouddrive/task":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{
					"status":      2,
					"finished_at": 1796546880,
					"save_as":     map[string]any{"save_as_top_fids": []string{"saved-fid-001"}},
				},
			})

		case "/1/clouddrive/file/delete":
			var body struct {
				FileList []string `json:"filelist"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			deleteCalled.Store(true)
			deletedMu.Lock()
			deletedFIDs = append(deletedFIDs, body.FileList...)
			deletedMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 200, "code": 0})
		}
	}))
	defer srv.Close()

	cred, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("quark-test"))
	if err != nil {
		t.Fatal(err)
	}
	ext := New(cred)
	ext.SetTestEndpoints(srv.URL, srv.URL)
	ctx := context.Background()

	// 1. 失效分享返回 ErrResourceExpired
	if _, err := ext.Extract(ctx, "https://pan.quark.cn/s/expired99999", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrResourceExpired) {
		t.Fatalf("失效分享应返回 ErrResourceExpired，实际 %v", err)
	}

	// 2. 缺提取码返回 NeedsPasscode=true 的可交互 FileShareWork
	info, err := ext.Extract(ctx, "https://pan.quark.cn/s/8d080634f207", extractor.ExtractOptions{})
	if err != nil || info.FileShare == nil || !info.FileShare.NeedsPasscode || info.FileShare.AccessState != extractor.FileAccessPasscodeRequired {
		t.Fatalf("缺提取码应返回 NeedsPasscode: info=%+v err=%v", info, err)
	}

	// 3. 错误提取码只请求一次，重复提交同一错误提取码直接本地拦截
	beforeWrong := tokenCalls.Load()
	infoWrong, err := ext.Extract(ctx, "https://pan.quark.cn/s/8d080634f207", extractor.ExtractOptions{Passcode: "0000"})
	if err != nil || infoWrong.FileShare == nil || infoWrong.FileShare.AccessState != extractor.FileAccessPasscodeInvalid {
		t.Fatalf("错误提取码状态异常: info=%+v err=%v", infoWrong, err)
	}
	infoWrong2, _ := ext.Extract(ctx, "https://pan.quark.cn/s/8d080634f207", extractor.ExtractOptions{Passcode: "0000"})
	if infoWrong2.FileShare.AccessState != extractor.FileAccessPasscodeInvalid || tokenCalls.Load() != beforeWrong+1 {
		t.Fatalf("不应重复请求已确认无效的提取码，调用次数增量=%d", tokenCalls.Load()-beforeWrong)
	}

	// 4. 正确提取码解析根目录 + 展开文件夹 + 父子去重 + 大小写同名冲突去重
	okInfo, err := ext.Extract(ctx, "https://pan.quark.cn/s/8d080634f207", extractor.ExtractOptions{Passcode: "mJJ8"})
	if err != nil || okInfo.FileShare == nil || len(okInfo.FileShare.Items) != 2 {
		t.Fatalf("正确提取码解析失败: info=%+v err=%v", okInfo, err)
	}
	expanded, err := ext.ExpandFileSelections(ctx, "https://pan.quark.cn/s/8d080634f207", "mJJ8", "", []extractor.FileSelection{
		{ID: "dir-images", ParentID: "0", Kind: extractor.FileKindDirectory},
		// 同时选中子目录内文件：应按稳定 fid 去重，不重复下载
		{ID: "file-img1", ParentID: "dir-images", Kind: extractor.FileKindFile},
		{ID: "file-zip", ParentID: "0", Kind: extractor.FileKindFile},
	})
	if err != nil || len(expanded) != 3 {
		t.Fatalf("展开与去重结果异常: len=%d err=%v items=%+v", len(expanded), err, expanded)
	}
	if expanded[0].RelativePath != "图片/Cover.png" || expanded[1].RelativePath != "图片/cover (2).png" || expanded[2].RelativePath != "源码.zip" {
		t.Fatalf("相对路径与大小写冲突处理异常: %+v", expanded)
	}

	// 5. 匿名下载受限时返回 ErrCredentialExpired
	if _, _, err := ext.ResolveFileDownload(ctx, "https://pan.quark.cn/s/8d080634f207", "", expanded[2], extractor.FileDownloadOptions{Passcode: "mJJ8"}); !errors.Is(err, extractor.ErrCredentialExpired) {
		t.Fatalf("匿名受限文件应提示登录，实际 %v", err)
	}

	// 6. 写入登录账号后：直链允许时直接返回免转存下载地址
	jar := cookiejar.New(SiteID, "acc-1")
	srvURL, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	jar.SetCookies(srvURL.URL, []*http.Cookie{{Name: "__puus", Value: "valid", Path: "/"}})
	if err := cred.RegisterOrUpdateAccount(&auth.Account{SiteID: SiteID, AccountID: "acc-1", Name: "测试用户", Status: auth.StatusActive}, jar); err != nil {
		t.Fatal(err)
	}
	directAllowed.Store(true)
	plan, _, err := ext.ResolveFileDownload(ctx, "https://pan.quark.cn/s/8d080634f207", "acc-1", expanded[2], extractor.FileDownloadOptions{Passcode: "mJJ8"})
	if err != nil || plan == nil || plan.TransferredFID != "" || saveCalls.Load() != 0 {
		t.Fatalf("直链可用时不应触发转存: plan=%+v err=%v saves=%d", plan, err, saveCalls.Load())
	}

	// 7. 直链受限时：未确认前必须返回 TransferRequirement；确认但关闭自动清理时保留云端文件不删除
	directAllowed.Store(false)
	var reqErr *extractor.TransferRequirement
	if _, _, err := ext.ResolveFileDownload(ctx, "https://pan.quark.cn/s/8d080634f207", "acc-1", expanded[2], extractor.FileDownloadOptions{Passcode: "mJJ8"}); !errors.As(err, &reqErr) || reqErr.TargetDirName != defaultTransferDir || reqErr.FreeBytes != 999000 {
		t.Fatalf("未确认转存应返回 TransferRequirement 与剩余空间: err=%v req=%+v", err, reqErr)
	}
	planT1, _, err := ext.ResolveFileDownload(ctx, "https://pan.quark.cn/s/8d080634f207", "acc-1", expanded[2], extractor.FileDownloadOptions{Passcode: "mJJ8", ConfirmTransfer: true})
	if err != nil || planT1.TransferredFID != "saved-fid-001" || planT1.TempTransferDirFID != "" || saveCalls.Load() != 1 {
		t.Fatalf("确认转存后应返回 saved-fid-001: plan=%+v err=%v saves=%d", planT1, err, saveCalls.Load())
	}
	// 重试不得产生重复云端副本
	planT2, _, err := ext.ResolveFileDownload(ctx, "https://pan.quark.cn/s/8d080634f207", "acc-1", expanded[2], extractor.FileDownloadOptions{Passcode: "mJJ8", ConfirmTransfer: true})
	if err != nil || planT2.TransferredFID != "saved-fid-001" || saveCalls.Load() != 1 {
		t.Fatalf("重试应复用已有转存 fid 不重复转存: saves=%d err=%v", saveCalls.Load(), err)
	}
	if deleteCalled.Load() {
		t.Fatal("未开启临时清理时严禁自动删除用户云端文件")
	}

	// 8. 开启临时中转并自动清理（Plan B）：创建专属 tr_* 子目录，CleanupTransfer 仅删除该子目录且拒绝删除非本实例创建的目录
	extTemp := New(cred)
	extTemp.SetTestEndpoints(srv.URL, srv.URL)
	planTemp, _, err := extTemp.ResolveFileDownload(ctx, "https://pan.quark.cn/s/8d080634f207", "acc-1", expanded[2], extractor.FileDownloadOptions{
		Passcode:            "mJJ8",
		ConfirmTransfer:     true,
		CleanupTempTransfer: true,
	})
	if err != nil || !strings.HasPrefix(planTemp.TempTransferDirFID, "temp-subdir-tr_") {
		t.Fatalf("开启临时清理应创建专属 tr_* 子目录: plan=%+v err=%v", planTemp, err)
	}
	// 尝试删除未知目录或根目录必须被静默拒绝，不发网络请求
	if err := extTemp.CleanupTransfer(ctx, "acc-1", "user-important-folder"); err != nil {
		t.Fatalf("CleanupTransfer(non-owned): %v", err)
	}
	if deleteCalled.Load() {
		t.Fatal("不应删除非本实例创建的云端目录")
	}
	// 删除本实例创建的临时子目录
	if err := extTemp.CleanupTransfer(ctx, "acc-1", planTemp.TempTransferDirFID); err != nil {
		t.Fatalf("CleanupTransfer(owned): %v", err)
	}
	deletedMu.Lock()
	gotDeleted := append([]string(nil), deletedFIDs...)
	deletedMu.Unlock()
	if len(gotDeleted) != 1 || gotDeleted[0] != planTemp.TempTransferDirFID {
		t.Fatalf("应仅删除专属临时子目录 %q，实际删除 %v", planTemp.TempTransferDirFID, gotDeleted)
	}
}

func TestQuarkDownloadJarScoping(t *testing.T) {
	base := cookiejar.New(SiteID, "acc-scope")
	driveURL, _ := url.Parse("https://drive-pc.quark.cn/")
	base.SetCookies(driveURL, []*http.Cookie{{Name: "__puus", Value: "secret-session", Path: "/"}})
	wrapped := &quarkDownloadJar{
		base:      base,
		apiOrigin: driveURL,
	}
	dlURL, _ := url.Parse("https://dl-pc1.quark.cn/download/abc")
	if got := wrapped.Cookies(dlURL); len(got) != 1 || got[0].Name != "__puus" {
		t.Fatalf("受信任夸克下载节点应携带会话 Cookie，实际 %+v", got)
	}
	evilURL, _ := url.Parse("https://evil.example.com/steal")
	if got := wrapped.Cookies(evilURL); len(got) != 0 {
		t.Fatalf("第三方域名严禁收到夸克 Cookie，实际 %+v", got)
	}
}

func TestQuarkStokenAndShareFIDTokenPairing(t *testing.T) {
	var gen atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/1/clouddrive/share/sharepage/token":
			n := gen.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"title": "配对测试", "stoken": "stoken-gen-" + string(rune('0'+n))},
			})
		case "/1/clouddrive/share/sharepage/detail":
			st := r.URL.Query().Get("stoken")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"metadata": map[string]any{"_total": 1},
				"data": map[string]any{"list": []map[string]any{
					{"fid": "f-pair", "file_name": "demo.pdf", "size": 512, "dir": false, "share_fid_token": "ftok-for-" + st},
				}},
			})
		case "/1/clouddrive/file/download":
			var body struct {
				FIDs      []string `json:"fids"`
				FIDsToken []string `json:"fids_token"`
				Stoken    string   `json:"stoken"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.FIDsToken) == 0 || body.FIDsToken[0] != "ftok-for-"+body.Stoken {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 400, "code": 41020, "message": "token mismatch",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": []map[string]any{{"fid": "f-pair", "size": 512, "download_url": srv.URL + "/cdn/demo.pdf"}},
			})
		}
	}))
	defer srv.Close()

	cred, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("pair-test"))
	if err != nil {
		t.Fatal(err)
	}
	jar := cookiejar.New(SiteID, "u1")
	srvReq, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	jar.SetCookies(srvReq.URL, []*http.Cookie{{Name: "__puus", Value: "ok", Path: "/"}})
	if err := cred.RegisterOrUpdateAccount(&auth.Account{SiteID: SiteID, AccountID: "u1", Name: "Tester", Status: auth.StatusActive}, jar); err != nil {
		t.Fatal(err)
	}
	ext := New(cred)
	ext.SetTestEndpoints(srv.URL, srv.URL)

	// 传入来自旧 stoken 的陈旧 ShareToken，且缓存未命中需要换发新 stoken：
	// ResolveFileDownload 必须用新 stoken 同步刷新配对的 share_fid_token，确保直链成功且不触发 41020。
	staleFile := extractor.FileItem{
		ID: "f-pair", ParentID: "0", Name: "demo.pdf", Kind: extractor.FileKindFile, Size: 512,
		ShareToken: "stale-token-from-old-stoken",
	}
	plan, _, err := ext.ResolveFileDownload(context.Background(), "https://pan.quark.cn/s/f63cecd58856", "u1", staleFile, extractor.FileDownloadOptions{})
	if err != nil || plan == nil || plan.TransferredFID != "" {
		t.Fatalf("应刷新配对 share_fid_token 并免转存直下成功: plan=%+v err=%v", plan, err)
	}
}

func TestQuarkConcurrentTransferIsolationAndCleanupRetry(t *testing.T) {
	var (
		subCounter  atomic.Int32
		saveCounter atomic.Int32
		failDelete  atomic.Bool
		deleteHits  atomic.Int32
		deletedMu   sync.Mutex
		deletedFIDs []string
	)
	failDelete.Store(true)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/1/clouddrive/share/sharepage/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"title": "并发测试", "stoken": "st-conc"},
			})
		case "/1/clouddrive/share/sharepage/detail":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"metadata": map[string]any{"_total": 1},
				"data": map[string]any{"list": []map[string]any{
					{"fid": "f-shared", "file_name": "big.zip", "size": 2048, "dir": false, "share_fid_token": "tok-shared"},
				}},
			})
		case "/1/clouddrive/member":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"use_capacity": 100, "total_capacity": 10 << 30},
			})
		case "/1/clouddrive/file/sort":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"list": []map[string]any{
					{"fid": "dir-temp-root", "file_name": defaultTempTransferDir, "dir": true},
					{"fid": "dir-perm-root", "file_name": defaultTransferDir, "dir": true},
				}},
			})
		case "/1/clouddrive/file":
			idx := subCounter.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"fid": fmt.Sprintf("sub-temp-%d", idx)},
			})
		case "/1/clouddrive/share/sharepage/save":
			idx := saveCounter.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{"task_id": fmt.Sprintf("save-task-%d", idx)},
			})
		case "/1/clouddrive/task":
			tid := r.URL.Query().Get("task_id")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": map[string]any{
					"status":      2,
					"finished_at": 1,
					"save_as":     map[string]any{"save_as_top_fids": []string{"saved-" + tid}},
				},
			})
		case "/1/clouddrive/file/download":
			var body struct {
				FIDs []string `json:"fids"`
				Pwd  string   `json:"pwd_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Pwd != "" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 403, "code": 23018, "message": "need transfer"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 200, "code": 0,
				"data": []map[string]any{{"fid": body.FIDs[0], "size": 2048, "download_url": srv.URL + "/cdn/" + body.FIDs[0]}},
			})
		case "/1/clouddrive/file/delete":
			deleteHits.Add(1)
			if failDelete.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 500, "code": 50000, "message": "transient delete failure"})
				return
			}
			var body struct {
				Filelist []string `json:"filelist"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			deletedMu.Lock()
			deletedFIDs = append(deletedFIDs, body.Filelist...)
			deletedMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 200, "code": 0, "data": map[string]any{}})
		}
	}))
	defer srv.Close()

	cred, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("isolation-test"))
	if err != nil {
		t.Fatal(err)
	}
	for _, accID := range []string{"acc-1", "acc-2"} {
		jar := cookiejar.New(SiteID, accID)
		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		jar.SetCookies(req.URL, []*http.Cookie{{Name: "__puus", Value: "tok-" + accID, Path: "/"}})
		if err := cred.RegisterOrUpdateAccount(&auth.Account{SiteID: SiteID, AccountID: accID, Name: accID, Status: auth.StatusActive}, jar); err != nil {
			t.Fatal(err)
		}
	}

	ext := New(cred)
	ext.SetTestEndpoints(srv.URL, srv.URL)
	ctx := context.Background()
	item := extractor.FileItem{ID: "f-shared", ParentID: "0", Name: "big.zip", Kind: extractor.FileKindFile, Size: 2048, ShareToken: "tok-shared"}

	// 1. 两个并发任务下载同一文件（均开启临时中转），必须分配彼此独立的临时子目录，且流式下载客户端 Timeout == 0。
	planA, dlClientA, err := ext.ResolveFileDownload(ctx, "https://pan.quark.cn/s/conc12345678", "acc-1", item, extractor.FileDownloadOptions{
		TaskID: "task-A", ConfirmTransfer: true, CleanupTempTransfer: true,
	})
	if err != nil || planA.TempTransferDirFID == "" {
		t.Fatalf("Task A resolve failed: plan=%+v err=%v", planA, err)
	}
	if dlClientA.Timeout != 0 {
		t.Fatalf("文件传输客户端必须禁用总超时，实际 Timeout=%v", dlClientA.Timeout)
	}
	planB, _, err := ext.ResolveFileDownload(ctx, "https://pan.quark.cn/s/conc12345678", "acc-1", item, extractor.FileDownloadOptions{
		TaskID: "task-B", ConfirmTransfer: true, CleanupTempTransfer: true,
	})
	if err != nil || planB.TempTransferDirFID == "" {
		t.Fatalf("Task B resolve failed: plan=%+v err=%v", planB, err)
	}
	if planA.TempTransferDirFID == planB.TempTransferDirFID {
		t.Fatalf("并发任务共享了同一个临时子目录 %q，存在提前删掉另一任务文件的风险", planA.TempTransferDirFID)
	}

	// 2. 永久转存模式与临时中转模式必须严格隔离，且永久模式不绑定临时目录。
	planPerm, _, err := ext.ResolveFileDownload(ctx, "https://pan.quark.cn/s/conc12345678", "acc-1", item, extractor.FileDownloadOptions{
		TaskID: "task-perm", ConfirmTransfer: true, CleanupTempTransfer: false,
	})
	if err != nil || planPerm.TempTransferDirFID != "" || planPerm.TransferredFID == planA.TransferredFID {
		t.Fatalf("永久转存应与临时中转严格隔离: planPerm=%+v err=%v", planPerm, err)
	}

	// 3. 跨账号清理必须被拒绝，且不删除目录。
	if err := ext.CleanupTransfer(ctx, "acc-2", planA.TempTransferDirFID); !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("跨账号清理应被拒绝，实际 err=%v", err)
	}

	// 4. 云端删除失败时必须返回错误并保留归属记录；待接口恢复后重试能够成功清理该目录。
	if err := ext.CleanupTransfer(ctx, "acc-1", planA.TempTransferDirFID); err == nil {
		t.Fatal("file/delete 持续失败时 CleanupTransfer 应返回错误")
	}
	if deleteHits.Load() < 3 {
		t.Fatalf("瞬时失败应进行有界重试，实际 deleteHits=%d", deleteHits.Load())
	}
	failDelete.Store(false)
	if err := ext.CleanupTransfer(ctx, "acc-1", planA.TempTransferDirFID); err != nil {
		t.Fatalf("重试清理失败的临时目录应成功（归属记录必须保留到删除成功）: %v", err)
	}

	// 5. 拒绝删除根目录、MFetch 临时转存根目录及非本实例目录；Task B 仍独立存活可正常清理。
	for _, forbidden := range []string{"0", "dir-temp-root", "dir-perm-root", "other-user-dir"} {
		if err := ext.CleanupTransfer(ctx, "acc-1", forbidden); err != nil {
			t.Fatalf("非拥有目录 %q 应安全忽略不报错: %v", forbidden, err)
		}
	}
	if err := ext.CleanupTransfer(ctx, "acc-1", planB.TempTransferDirFID); err != nil {
		t.Fatalf("Task B 独立临时目录应正常清理: %v", err)
	}
	deletedMu.Lock()
	gotDeleted := append([]string(nil), deletedFIDs...)
	deletedMu.Unlock()
	if len(gotDeleted) != 2 || gotDeleted[0] != planA.TempTransferDirFID || gotDeleted[1] != planB.TempTransferDirFID {
		t.Fatalf("云端仅应删除 Task A 和 Task B 的专属临时目录，实际删除列表=%v", gotDeleted)
	}
}

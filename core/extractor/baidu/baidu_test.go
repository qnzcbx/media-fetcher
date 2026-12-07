package baidu

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/cookiejar"
	"media-fetcher/pkg/vault"
)

func TestParseShareInputAndCleanSource(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		wantID   string
		wantCode string
		wantURL  string
		wantErr  bool
	}{
		{
			name:     "standard share url with pwd query",
			raw:      "https://pan.baidu.com/s/1abcDEF_1234?pwd=Ab12",
			wantID:   "abcDEF_1234",
			wantCode: "Ab12",
			wantURL:  "https://pan.baidu.com/s/1abcDEF_1234",
		},
		{
			name:     "chinese share text with explicit passcode",
			raw:      "通过网盘分享的文件：测试资料\n链接: https://pan.baidu.com/s/1xyZ987654321 提取码: 7k9P 复制这段内容后打开百度网盘手机App",
			wantID:   "xyZ987654321",
			wantCode: "7k9P",
			wantURL:  "https://pan.baidu.com/s/1xyZ987654321",
		},
		{
			name:     "share init surl link",
			raw:      "https://pan.baidu.com/share/init?surl=mNopQrStUvWx",
			wantID:   "mNopQrStUvWx",
			wantCode: "",
			wantURL:  "https://pan.baidu.com/s/1mNopQrStUvWx",
		},
		{
			name:     "yun.baidu.com link with space passcode",
			raw:      "https://yun.baidu.com/s/1testLink9988 访问码 88aa",
			wantID:   "testLink9988",
			wantCode: "88aa",
			wantURL:  "https://pan.baidu.com/s/1testLink9988",
		},
		{
			name:     "do not guess arbitrary 4-char tokens as passcode",
			raw:      "https://pan.baidu.com/s/1noPassCode123 2026年资料 test",
			wantID:   "noPassCode123",
			wantCode: "",
			wantURL:  "https://pan.baidu.com/s/1noPassCode123",
		},
		{
			name:    "reject non-baidu host",
			raw:     "https://pan.quark.cn/s/abcdef123456",
			wantErr: true,
		},
		{
			name:    "reject missing leading 1 in /s/",
			raw:     "https://pan.baidu.com/s/2abcdef123456",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, code, err := ParseShareInput(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got id=%q code=%q", id, code)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if id != tc.wantID || code != tc.wantCode {
				t.Fatalf("got (%q, %q), want (%q, %q)", id, code, tc.wantID, tc.wantCode)
			}
			if gotClean := CleanSource(tc.raw); gotClean != tc.wantURL {
				t.Fatalf("CleanSource=%q, want %q", gotClean, tc.wantURL)
			}
		})
	}
}

func registerTestBaiduAccount(t *testing.T, cred *auth.CredentialService, serverURL, accountID, uk string) {
	t.Helper()
	jar := cookiejar.New(SiteID, accountID)
	u, _ := url.Parse(serverURL + "/")
	jar.SetCookies(u, []*http.Cookie{
		{Name: "BDUSS", Value: "test-bduss-" + accountID, Path: "/"},
		{Name: "STOKEN", Value: "test-stoken-" + accountID, Path: "/"},
	})
	acc := &auth.Account{
		SiteID:    SiteID,
		AccountID: accountID,
		Name:      "测试用户-" + accountID,
		Status:    auth.StatusActive,
		Metadata:  map[string]string{"uk": uk},
	}
	if err := cred.RegisterOrUpdateAccount(acc, jar); err != nil {
		t.Fatalf("RegisterOrUpdateAccount: %v", err)
	}
}

func TestBaiduShareBrowseExpandTransferDownloadAndCleanup(t *testing.T) {
	var mu sync.Mutex
	createdDirs := make(map[string]bool)
	var deletedPaths []string
	var deleteFailOnce atomic.Bool
	deleteFailOnce.Store(true)
	var locatedownloadFail atomic.Bool

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/share/verify":
			_ = r.ParseForm()
			if r.FormValue("pwd") != "1234" {
				// 实网校验：错误提取码返回 errno=-9
				_, _ = w.Write([]byte(`{"errno":-9,"err_msg":""}`))
				return
			}
			_, _ = w.Write([]byte(`{"errno":0,"randsk":"mock%2Brandsk"}`))
		case "/rest/2.0/xpan/share":
			if r.URL.Query().Get("sekey") != "mock+randsk" {
				_, _ = w.Write([]byte(`{"errno":-9,"show_msg":"提取码验证失败，请重试"}`))
				return
			}
			if r.URL.Query().Get("root") == "1" {
				// 实网校验：根目录条目的 fs_id/isdir/size 为 JSON 字符串，且路径含分享者隐藏父前缀
				_, _ = w.Write([]byte(`{
					"errno":0,
					"share_id":88888,
					"uk":77777,
					"title":"/隐藏父目录/公开资料包",
					"list":[
						{"fs_id":"101","server_filename":"README.txt","size":"1024","isdir":"0","path":"/隐藏父目录/README.txt","md5":"abc"},
						{"fs_id":"102","server_filename":"子目录","size":"0","isdir":"1","path":"/隐藏父目录/子目录"}
					]
				}`))
				return
			}
			if r.URL.Query().Get("dir") == "/隐藏父目录/子目录" {
				// 实网校验：子目录条目的 fs_id/isdir/size 为 JSON 数字
				_, _ = w.Write([]byte(`{
					"errno":0,
					"share_id":88888,
					"uk":77777,
					"list":[
						{"fs_id":201,"server_filename":"教材.pdf","size":2048,"isdir":0,"path":"/隐藏父目录/子目录/教材.pdf"}
					]
				}`))
				return
			}
			_, _ = w.Write([]byte(`{"errno":0,"list":[]}`))
		case "/api/quota":
			_, _ = w.Write([]byte(`{"errno":0,"total":1073741824,"used":1048576}`))
		case "/api/create":
			_ = r.ParseForm()
			p := r.FormValue("path")
			mu.Lock()
			createdDirs[p] = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"errno":0}`))
		case "/share/transfer":
			_ = r.ParseForm()
			dest := r.FormValue("path")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errno": 0,
				"extra": map[string]any{
					"list": []map[string]any{
						{"from": "/子目录/教材.pdf", "from_fs_id": 201, "to": dest + "/教材.pdf", "to_fs_id": 9201},
					},
				},
			})
		case "/rest/2.0/pcs/file":
			if locatedownloadFail.Load() {
				_, _ = w.Write([]byte(`{"error_code":31326}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error_code": 0,
				"urls":       []map[string]string{{"url": srv.URL + "/dl/located"}},
			})
		case "/api/filemetas":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errno": 0,
				"info":  []map[string]string{{"dlink": srv.URL + "/dl/fallback"}},
			})
		case "/api/filemanager":
			_ = r.ParseForm()
			if deleteFailOnce.Swap(false) {
				// 首次删除模拟临时失败，验证重试成功才解除归属
				_, _ = w.Write([]byte(`{"errno":-1}`))
				return
			}
			var paths []string
			_ = json.Unmarshal([]byte(r.FormValue("filelist")), &paths)
			mu.Lock()
			deletedPaths = append(deletedPaths, paths...)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"errno":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cred, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("baidu-ext"))
	if err != nil {
		t.Fatal(err)
	}
	ext := New(cred)
	ext.SetTestEndpoints(srv.URL, srv.URL)

	shareURL := "https://pan.baidu.com/s/1demoShare1234"
	ctx := context.Background()

	// 1. 匿名未提供提取码 -> NeedsPasscode
	infoNoPwd, err := ext.Extract(ctx, shareURL, extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("Extract without passcode: %v", err)
	}
	if infoNoPwd.FileShare == nil || !infoNoPwd.FileShare.NeedsPasscode {
		t.Fatalf("expected NeedsPasscode=true, got %+v", infoNoPwd.FileShare)
	}

	// 2. 错误提取码 -> PasscodeError
	infoBadPwd, err := ext.Extract(ctx, shareURL, extractor.ExtractOptions{Passcode: "0000"})
	if err != nil {
		t.Fatalf("Extract with wrong passcode: %v", err)
	}
	if !infoBadPwd.FileShare.NeedsPasscode || infoBadPwd.FileShare.PasscodeError == "" {
		t.Fatalf("expected passcode error, got %+v", infoBadPwd.FileShare)
	}

	// 3. 匿名 + 正确提取码 -> 成功列出目录并递归展开文件夹
	infoOK, err := ext.Extract(ctx, shareURL, extractor.ExtractOptions{Passcode: "1234"})
	if err != nil {
		t.Fatalf("Extract with valid passcode: %v", err)
	}
	if infoOK.FileShare.NeedsPasscode || !infoOK.FileShare.NeedsLogin || len(infoOK.FileShare.Items) != 2 {
		t.Fatalf("unexpected share snapshot: %+v", infoOK.FileShare)
	}

	expanded, err := ext.ExpandFileSelections(ctx, shareURL, "1234", "", []extractor.FileSelection{
		{ID: "/隐藏父目录/子目录", ParentID: "/", Kind: extractor.FileKindDirectory},
	})
	if err != nil {
		t.Fatalf("ExpandFileSelections: %v", err)
	}
	if len(expanded) != 1 || expanded[0].RelativePath != "子目录/教材.pdf" {
		t.Fatalf("unexpected expanded files: %+v", expanded)
	}
	if infoOK.Title != "公开资料包" {
		t.Fatalf("expected stripped title '公开资料包', got %q", infoOK.Title)
	}

	// 4. 登录后关闭临时中转 -> 返回 TransferRequirement
	registerTestBaiduAccount(t, cred, srv.URL, "acc-1", "10001")
	registerTestBaiduAccount(t, cred, srv.URL, "acc-2", "10002")

	_, _, err = ext.ResolveFileDownload(ctx, shareURL, "acc-1", expanded[0], extractor.FileDownloadOptions{
		TaskID:          "task-1",
		Passcode:        "1234",
		ConfirmTransfer: false,
	})
	var trReq *extractor.TransferRequirement
	if !errors.As(err, &trReq) {
		t.Fatalf("expected TransferRequirement when ConfirmTransfer=false, got %v", err)
	}

	// 5. 开启临时中转 -> 转存 + locatedownload 主路线 + 跨账号清理拒绝 + 同账号重试清理成功
	plan, dlClient, err := ext.ResolveFileDownload(ctx, shareURL, "acc-1", expanded[0], extractor.FileDownloadOptions{
		TaskID:              "task-1",
		Passcode:            "1234",
		ConfirmTransfer:     true,
		CleanupTempTransfer: true,
	})
	if err != nil {
		t.Fatalf("ResolveFileDownload primary: %v", err)
	}
	if plan.URL != srv.URL+"/dl/located" || !strings.HasPrefix(plan.TempTransferDirFID, "/MFetch 临时转存/tr_") {
		t.Fatalf("unexpected download plan: %+v", plan)
	}
	if dlClient.Timeout != 0 {
		t.Fatalf("download client timeout must be 0, got %v", dlClient.Timeout)
	}

	// 拒绝跨账号清理
	if err := ext.CleanupTransfer(ctx, "acc-2", plan.TempTransferDirFID); err == nil {
		t.Fatalf("expected cross-account cleanup to be rejected")
	}
	// 拒绝非任务临时目录路径
	if err := ext.CleanupTransfer(ctx, "acc-1", "/我的文档"); err == nil {
		t.Fatalf("expected non-temp path cleanup to be rejected")
	}
	// 同账号清理（首次失败自动重试，第二次成功）
	if err := ext.CleanupTransfer(ctx, "acc-1", plan.TempTransferDirFID); err != nil {
		t.Fatalf("CleanupTransfer failed: %v", err)
	}
	mu.Lock()
	if len(deletedPaths) != 1 || deletedPaths[0] != plan.TempTransferDirFID {
		t.Fatalf("expected exact temp dir deleted, got %v", deletedPaths)
	}
	mu.Unlock()

	// 6. locatedownload 失败时回退到 filemetas?dlink=1
	locatedownloadFail.Store(true)
	planFallback, _, err := ext.ResolveFileDownload(ctx, shareURL, "acc-1", expanded[0], extractor.FileDownloadOptions{
		TaskID:              "task-2",
		Passcode:            "1234",
		ConfirmTransfer:     true,
		CleanupTempTransfer: true,
	})
	if err != nil {
		t.Fatalf("ResolveFileDownload fallback: %v", err)
	}
	if planFallback.URL != srv.URL+"/dl/fallback" {
		t.Fatalf("expected fallback dlink URL, got %q", planFallback.URL)
	}

	// 7. 校验 Cookie 域名隔离
	jar := &baiduDownloadJar{base: dlClient.Jar, allowAnyHost: false}
	evilURL, _ := url.Parse("https://evil.example.com/file")
	if got := jar.Cookies(evilURL); len(got) != 0 {
		t.Fatalf("cookies must never be sent to non-baidu hosts")
	}
}

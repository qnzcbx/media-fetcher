package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"media-fetcher/pkg/vault"
)

func makeTestJWT(sub, name string, exp int64) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	bodyBytes, _ := json.Marshal(map[string]any{
		"sub":  sub,
		"name": name,
		"exp":  exp,
	})
	body := base64.RawURLEncoding.EncodeToString(bodyBytes)
	return hdr + "." + body + ".sig"
}

func TestComputeXunleiWebCaptchaSign(t *testing.T) {
	got := computeXunleiWebCaptchaSign(
		XunleiClientID,
		XunleiClientVersion,
		XunleiPackageName,
		"0396563dec93cda260cfbcddd1f13ed8",
		"1796609092017",
	)
	const want = "1.3b5bb9c0fe0cabec468ed72f3a4af201"
	if got != want {
		t.Fatalf("computeXunleiWebCaptchaSign = %q, want %q", got, want)
	}
}

func TestXunleiQRLoginFlowEncryptedStorageRefreshAndRevoke(t *testing.T) {
	ctx := context.Background()
	var pollCount atomic.Int32
	var revokeCount atomic.Int32
	initialAccess := makeTestJWT("xl-user-1001", "迅雷测试号", time.Now().Add(2*time.Hour).Unix())
	refreshedAccess := makeTestJWT("xl-user-1001", "迅雷测试号", time.Now().Add(4*time.Hour).Unix())
	initialRefresh := "xl_refresh_secret_001"
	refreshedRefresh := "xl_refresh_secret_002"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/auth/device/code":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["client_id"] != XunleiQRClientID {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":               "dev-code-xyz",
				"user_code":                 "USER1234",
				"expires_in":                120,
				"interval":                  2,
				"verification_uri_complete": "https://i.xunlei.com/center/account/personal/qrcode-login/?user_code=USER1234",
				"short_uri_complete":        "https://xluser-ssl.xunlei.com/api/v1/reurl?action=scan&code=testqr",
			})
		case "/v1/user/authorize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": "pkce-auth-code-001",
			})
		case "/v1/auth/token":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req["grant_type"] {
			case "urn:ietf:params:oauth:grant-type:device_code":
				n := pollCount.Add(1)
				if n == 1 {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"error":      "authorization_pending",
						"error_code": 4050,
					})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "sso-temp-token",
					"refresh_token": "sso-temp-refresh",
					"token_type":    "Bearer",
					"expires_in":    7200,
					"sub":           "xl-user-1001",
				})
			case "authorization_code":
				if req["client_id"] != XunleiClientID || req["code"] != "pkce-auth-code-001" || req["code_verifier"] == "" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  initialAccess,
					"refresh_token": initialRefresh,
					"token_type":    "Bearer",
					"expires_in":    7200,
					"sub":           "xl-user-1001",
				})
			case "refresh_token":
				if req["refresh_token"] != initialRefresh {
					w.WriteHeader(http.StatusUnauthorized)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  refreshedAccess,
					"refresh_token": refreshedRefresh,
					"expires_in":    7200,
				})
			}
		case "/v1/shield/captcha/init":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"captcha_token": "ck0.test_captcha_token_secret",
				"expires_in":    300,
			})
		case "/v1/user/me":
			if r.Header.Get("Authorization") != "Bearer "+initialAccess && r.Header.Get("Authorization") != "Bearer "+refreshedAccess {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "xl-user-1001",
				"name":    "迅雷实测用户",
				"picture": "https://img.xunlei.com/avatar.png",
			})
		case "/v1/auth/revoke":
			revokeCount.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	storageDir := t.TempDir()
	v := vault.NewMockVault("xunlei-test-user")
	credSvc, err := NewCredentialService(storageDir, v)
	if err != nil {
		t.Fatalf("NewCredentialService: %v", err)
	}

	coord := NewXunleiQRLoginCoordinator(credSvc)
	coord.SetBaseURL(srv.URL)

	sess, err := coord.GenerateQRCode(ctx)
	if err != nil {
		t.Fatalf("GenerateQRCode failed: %v", err)
	}
	if sess.QRCodeKey != "dev-code-xyz" || !strings.Contains(sess.URL, "code=testqr") {
		t.Fatalf("unexpected QRCodeSession: %+v", sess)
	}

	// 第一次轮询：authorization_pending -> waiting
	p1, err := coord.PollQRCode(ctx, sess.QRCodeKey)
	if err != nil || p1.State != QRStateWaiting {
		t.Fatalf("first poll expected waiting, got %+v err=%v", p1, err)
	}

	// 第二次轮询：confirmed 并加密保存
	p2, err := coord.PollQRCode(ctx, sess.QRCodeKey)
	if err != nil || p2.State != QRStateConfirmed || p2.AccountInfo == nil {
		t.Fatalf("second poll expected confirmed, got %+v err=%v", p2, err)
	}
	if p2.AccountInfo.AccountID != "xl-user-1001" || p2.AccountInfo.Name != "迅雷实测用户" {
		t.Fatalf("unexpected account info: %+v", p2.AccountInfo)
	}

	// 严格校验 accounts_meta.json 绝不包含任何敏感令牌明文
	metaBytes, err := os.ReadFile(filepath.Join(storageDir, "accounts_meta.json"))
	if err != nil {
		t.Fatalf("read accounts_meta.json: %v", err)
	}
	metaText := string(metaBytes)
	for _, secret := range []string{initialAccess, initialRefresh, "ck0.test_captcha_token_secret"} {
		if strings.Contains(metaText, secret) {
			t.Fatalf("accounts_meta.json 泄露了敏感凭据: %s", secret)
		}
	}

	// 校验客户端读取令牌并执行受限续期与加密持久化
	client, err := credSvc.GetClient("xunlei", "xl-user-1001")
	if err != nil {
		t.Fatalf("GetClient failed: %v", err)
	}
	bundle, err := ReadXunleiTokens(client)
	if err != nil || bundle.AccessToken != initialAccess || bundle.CaptchaToken != "ck0.test_captcha_token_secret" {
		t.Fatalf("ReadXunleiTokens mismatch: %+v err=%v", bundle, err)
	}

	refreshed, err := RefreshXunleiToken(ctx, client, srv.URL, bundle)
	if err != nil || refreshed.AccessToken != refreshedAccess || refreshed.RefreshToken != refreshedRefresh {
		t.Fatalf("RefreshXunleiToken failed: %+v err=%v", refreshed, err)
	}

	// 重启后重新加载 CredentialService，验证续期后的令牌已自动加密落盘
	credSvc2, err := NewCredentialService(storageDir, v)
	if err != nil {
		t.Fatalf("reload CredentialService: %v", err)
	}
	client2, err := credSvc2.GetClient("xunlei", "xl-user-1001")
	if err != nil {
		t.Fatalf("reloaded GetClient: %v", err)
	}
	reloadedBundle, err := ReadXunleiTokens(client2)
	if err != nil || reloadedBundle.AccessToken != refreshedAccess || reloadedBundle.RefreshToken != refreshedRefresh {
		t.Fatalf("reloaded token mismatch: %+v err=%v", reloadedBundle, err)
	}

	// 验证信任域边界：xunlei.com 可信任，第三方域名不可信任
	if !isHostTrustedForSite("xunlei", "api-pan.xunlei.com") || !isHostTrustedForSite("xunlei", "xluser-ssl.xunlei.com") {
		t.Fatal("xunlei official hosts must be trusted")
	}
	if isHostTrustedForSite("xunlei", "evil.example.com") {
		t.Fatal("third-party host must NOT be trusted for xunlei")
	}

	// 登出：先吊销远端令牌，再删除本地账号，确认旧 client 被立即阻断
	RevokeXunleiToken(ctx, client2, srv.URL)
	if revokeCount.Load() != 1 {
		t.Fatalf("expected /v1/auth/revoke to be called once, got %d", revokeCount.Load())
	}
	if err := credSvc2.DeleteAccount("xunlei", "xl-user-1001"); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/user/me", nil)
	if _, err := client2.Do(req); err == nil {
		t.Fatal("revoked client must reject subsequent requests")
	}
}

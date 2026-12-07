package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"media-fetcher/pkg/vault"
)

func TestBaiduQRLoginFlowAndCookieScoping(t *testing.T) {
	var stage atomic.Int32
	fakePNG := append([]byte(nil), pngMagicHeader...)
	fakePNG = append(fakePNG, 0x00, 0x01, 0x02, 0x03)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/api/getqrcode":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errno":  0,
				"sign":   "sign-demo-123",
				"imgurl": "passport.baidu.com/v2/api/qrcode?sign=sign-demo-123&lp=pc&qrloginfrom=pc",
			})
		case "/v2/api/qrcode":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(fakePNG)
		case "/channel/unicast":
			step := stage.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch step {
			case 1:
				// 首次长轮询超时，继续等待
				_, _ = w.Write([]byte(`{"errno":1}`))
			case 2:
				// 手机已扫码
				_, _ = w.Write([]byte(`{"errno":0,"channel_v":"{\"status\":1}"}`))
			default:
				// 手机确认登录
				_, _ = w.Write([]byte(`{"errno":0,"channel_v":"{\"status\":0,\"v\":\"one-time-v-token\"}"}`))
			}
		case "/v3/login/main/qrbdusslogin":
			if r.URL.Query().Get("bduss") != "one-time-v-token" {
				http.Error(w, "bad token", http.StatusBadRequest)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "BDUSS", Value: "secret-bduss-val", Path: "/"})
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":"110000"}`))
		case "/disk/main":
			http.SetCookie(w, &http.Cookie{Name: "STOKEN", Value: "secret-stoken-val", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/rest/2.0/xpan/nas":
			bduss, err1 := r.Cookie("BDUSS")
			stoken, err2 := r.Cookie("STOKEN")
			if err1 != nil || bduss.Value != "secret-bduss-val" || err2 != nil || stoken.Value != "secret-stoken-val" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"errno":-6}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"errno":0,"uk":987654321,"netdisk_name":"测试百度用户","avatar_url":"https://himg.bdimg.com/avatar.jpg"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc, err := NewCredentialService(t.TempDir(), vault.NewMockVault("baidu-qr"))
	if err != nil {
		t.Fatalf("NewCredentialService: %v", err)
	}
	coord := NewBaiduQRLoginCoordinator(svc)
	defer coord.Close()
	coord.SetBaseURLs(srv.URL, srv.URL)

	sess, err := coord.GenerateQRCode(context.Background())
	if err != nil {
		t.Fatalf("GenerateQRCode: %v", err)
	}
	if sess.QRCodeKey != "sign-demo-123" {
		t.Fatalf("unexpected sign: %q", sess.QRCodeKey)
	}
	if !strings.HasPrefix(sess.ImageDataURL, "data:image/png;base64,") {
		t.Fatalf("expected PNG data URL, got %q", sess.ImageDataURL)
	}

	var confirmed *PollResult
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		res, err := coord.PollStatus(context.Background(), sess.QRCodeKey)
		if err != nil {
			t.Fatalf("PollStatus: %v", err)
		}
		if res.State == QRStateConfirmed {
			confirmed = res
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if confirmed == nil || confirmed.AccountInfo == nil {
		t.Fatalf("did not reach confirmed state")
	}
	if confirmed.AccountInfo.SiteID != "baidu" || confirmed.AccountInfo.AccountID != "987654321" || confirmed.AccountInfo.Name != "测试百度用户" {
		t.Fatalf("unexpected account info: %+v", confirmed.AccountInfo)
	}

	// 验证信任主机边界：仅 baidu.com / baidupcs.com / baidubce.com 允许携带凭证，第三方站点绝不信任。
	if !isHostTrustedForSite("baidu", "pan.baidu.com") || !isHostTrustedForSite("baidu", "d.pcs.baidu.com") || !isHostTrustedForSite("baidu", "qdall01.baidupcs.com") || !isHostTrustedForSite("baidu", "cdn.baidubce.com") {
		t.Fatalf("expected official Baidu hosts to be trusted")
	}
	if isHostTrustedForSite("baidu", "evil-baidu.com") || isHostTrustedForSite("baidu", "mf.dg22.top") {
		t.Fatalf("third-party hosts must never be trusted for baidu")
	}

	// 注销账号后旧客户端应立即被撤销阻断
	client, err := svc.GetClient("baidu", "987654321")
	if err != nil {
		t.Fatalf("GetClient: %v", err)
	}
	if u, _ := url.Parse(srv.URL); len(client.Jar.Cookies(u)) == 0 {
		t.Fatalf("expected persisted cookies on baidu client")
	}
	if err := svc.DeleteAccount("baidu", "987654321"); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	if _, err := client.Get(srv.URL + "/rest/2.0/xpan/nas?method=uinfo"); err == nil {
		t.Fatalf("expected revoked client to fail after logout")
	}
}

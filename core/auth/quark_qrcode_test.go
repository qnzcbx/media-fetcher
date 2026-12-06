package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"media-fetcher/pkg/vault"
)

func TestQuarkQRLoginCoordinator(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/cas/ajax/getTokenForQrcodeLogin":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 2000000,
				"data":   map[string]any{"members": map[string]any{"token": "qr-tok-32bytes-mock"}},
			})
		case "/cas/ajax/getServiceTicketByQrcodeToken":
			n := polls.Add(1)
			if n == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": 50004001})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 2000000,
				"data":   map[string]any{"members": map[string]any{"service_ticket": "st-valid-ticket"}},
			})
		case "/account/info":
			http.SetCookie(w, &http.Cookie{Name: "__pus", Value: "pus-val", Path: "/"})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data":    map[string]any{"uid": "uid-888", "nickname": "夸克实测账号"},
			})
		case "/1/clouddrive/config":
			http.SetCookie(w, &http.Cookie{Name: "__puus", Value: "puus-val", Path: "/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 200, "code": 0, "data": map[string]any{}})
		}
	}))
	defer srv.Close()

	cred, err := NewCredentialService(t.TempDir(), vault.NewMockVault("quark-qr"))
	if err != nil {
		t.Fatal(err)
	}
	coord := NewQuarkQRLoginCoordinator(cred)
	coord.SetBaseURLs(srv.URL, srv.URL, srv.URL)

	ctx := context.Background()
	sess, err := coord.GenerateQRCode(ctx)
	if err != nil || sess.QRCodeKey != "qr-tok-32bytes-mock" || sess.URL == "" {
		t.Fatalf("GenerateQRCode 失败: sess=%+v err=%v", sess, err)
	}
	waitRes, err := coord.PollStatus(ctx, sess.QRCodeKey)
	if err != nil || waitRes.State != QRStateWaiting {
		t.Fatalf("首次轮询应处于等待扫码状态: res=%+v err=%v", waitRes, err)
	}
	okRes, err := coord.PollStatus(ctx, sess.QRCodeKey)
	if err != nil || okRes.State != QRStateConfirmed || okRes.AccountInfo == nil || okRes.AccountInfo.Name != "夸克实测账号" {
		t.Fatalf("确认扫码后应保存账号: res=%+v err=%v", okRes, err)
	}
	if !isHostTrustedForSite("quark", "drive-pc.quark.cn") || isHostTrustedForSite("quark", "evil.example.com") {
		t.Fatal("夸克 Cookie 域名信任边界错误")
	}
}

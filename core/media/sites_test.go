package media

import (
	"net/http"
	"testing"
)

func TestRegistryAndCollectionSites(t *testing.T) {
	reg := NewRegistry(nil)
	for _, item := range []struct {
		site, url  string
		collection bool
	}{
		{"bilibili", "https://www.bilibili.com/bangumi/play/ep1/", false},
		{"youtube", "https://youtu.be/aqz-KE-bpKQ", false},
		{"twitter", "https://x.com/i/web/status/100/video/1", true},
		{"bluesky", "https://bsky.app/profile/example.com/post/3ltest", true},
		{"instagram", "https://www.instagram.com/reel/Abcd/", true},
		{"tiktok", "https://vt.tiktok.com/Share12/", true},
		{"lofter", "https://example.lofter.com/post/abc_def", false},
	} {
		t.Run(item.site, func(t *testing.T) {
			ext, err := reg.Find(item.url)
			if err != nil || ext.SiteID() != item.site || IsCollectionSite(item.site) != item.collection {
				t.Fatalf("站点 = %v, %v", ext, err)
			}
		})
	}
	if len(reg.All()) != 7 {
		t.Fatalf("注册站点数 = %d", len(reg.All()))
	}
}

func TestPreviewClientBoundaries(t *testing.T) {
	for _, tc := range []struct{ site, url string }{
		{"bilibili", "https://i0.hdslb.com/bfs/archive/cover.jpg"},
		{"youtube", "https://i.ytimg.com/vi/aqz-KE-bpKQ/hqdefault.jpg"},
		{"twitter", "https://pbs.twimg.com/media/example.jpg"},
		{"lofter", "https://imglf0.lf127.net/cover.jpg"},
		{"bluesky", "https://cdn.bsky.app/img/feed_thumbnail/plain/did:plc:fixture/cover@jpeg"},
		{"instagram", "https://scontent.cdninstagram.com/cover.jpg"},
	} {
		t.Run(tc.site, func(t *testing.T) {
			if !PreviewAllowed(tc.site, tc.url) {
				t.Fatal("拒绝了可信 CDN")
			}
			client := PreviewClient(tc.site, nil)
			defer client.CloseIdleConnections()
			if client.Jar != nil {
				t.Fatal("预览使用了账号会话")
			}
			initial, _ := http.NewRequest(http.MethodGet, tc.url, nil)
			if err := client.CheckRedirect(initial, []*http.Request{initial}); err != nil {
				t.Fatalf("拒绝了可信 CDN 内跳转：%v", err)
			}
			for _, raw := range []string{"http://127.0.0.1/fixture.png", "https://example.invalid/fixture.png"} {
				if PreviewAllowed(tc.site, raw) {
					t.Fatalf("接受了范围外的初始地址：%s", raw)
				}
				req, _ := http.NewRequest(http.MethodGet, raw, nil)
				if err := client.CheckRedirect(req, []*http.Request{initial}); err == nil {
					t.Fatalf("接受了范围外的跳转：%s", raw)
				}
			}
		})
	}
	if PreviewAllowed("unknown", "https://i0.hdslb.com/preview.jpg") {
		t.Fatal("未知站点接受了预览地址")
	}
}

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
		{"threads", "https://www.threads.com/@threads/post/DgifrpYEmWa", true},
		{"tiktok", "https://vt.tiktok.com/Share12/", true},
		{"pinterest", "https://pin.it/JiNmL8uct", true},
		{"xiaohongshu", "https://xhslink.cn/o/27gx6tx9hLp", true},
		{"lofter", "https://example.lofter.com/post/abc_def", false},
		{"fanqie", "https://fanqienovel.com/page/7276384138653862966", false},
		{"jjwxc", "https://www.jjwxc.net/onebook.php?novelid=2368172", false},
		{"qidian", "https://www.qidian.com/book/1010868264/", false},
		{"qqreader", "https://book.qq.com/book-detail/59745972", false},
		{"quark", "https://pan.quark.cn/s/ab580c0dab5b", false},
		{"baidu", "https://pan.baidu.com/s/1ab580c0dab5b", false},
		{"xunlei", "https://pan.xunlei.com/s/VN_ab580c0dab5b", false},
	} {
		t.Run(item.site, func(t *testing.T) {
			ext, err := reg.Find(item.url)
			if err != nil || ext.SiteID() != item.site || IsCollectionSite(item.site) != item.collection {
				t.Fatalf("站点 = %v, %v", ext, err)
			}
		})
	}
	if len(reg.All()) != 17 {
		t.Fatalf("注册站点数 = %d", len(reg.All()))
	}
	if !IsFileShareSite("xunlei") {
		t.Fatal("xunlei 应属于网盘文件分享站点")
	}
	if _, err := reg.Find("https://www.gongzicp.com/novel-273600.html"); err == nil {
		t.Fatal("已移除的长佩链接不应再被注册表匹配")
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
		{"threads", "https://scontent-lax3-2.cdninstagram.com/v/cover.jpg"},
		{"pinterest", "https://i.pinimg.com/736x/b4/58/52/b458520fd5c0bc09b7143b6cb97d70bf.jpg"},
		{"xiaohongshu", "https://sns-webpic-qc.xhscdn.com/20261207/hash/notes_pre_post/sample!h5_1080jpg"},
		{"fanqie", "https://p6-novel-sign.byteimg.com/novel-pic/sample.jpg"},
		{"jjwxc", "https://i5-static.jjwxc.net/tmp/backend/authorspace/sample.png"},
		{"qidian", "https://bookcover.yuewen.com/qdbimg/349573/1010868264/600"},
		{"qqreader", "https://wfqqreader-1252317822.image.myqcloud.com/cover/972/59745972/t5_59745972.jpg"},
	} {
		t.Run(tc.site, func(t *testing.T) {
			if !PreviewAllowed(tc.site, tc.url) {
				t.Fatal("拒绝了可信 CDN")
			}
			client := PreviewClient(tc.site, tc.url, nil)
			defer client.CloseIdleConnections()
			if client.Jar != nil {
				t.Fatal("预览使用了账号会话")
			}
			initial, _ := http.NewRequest(http.MethodGet, tc.url, nil)
			if err := client.CheckRedirect(initial, []*http.Request{initial}); err != nil {
				t.Fatalf("拒绝了可信 CDN 内跳转：%v", err)
			}
			for _, raw := range []string{"http://127.0.0.1/fixture.png", "https://example.invalid/fixture.png"} {
				if !(tc.site == "lofter" && raw == "https://example.invalid/fixture.png") && PreviewAllowed(tc.site, raw) {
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

func TestBilibiliPreviewNormalization(t *testing.T) {
	const hostPath = "i1.hdslb.com/bfs/archive/fixture.jpg"
	for _, prefix := range []string{"http://", "https://", "//"} {
		if got := PreviewURL("bilibili", prefix+hostPath); got != "https://"+hostPath {
			t.Fatalf("%s 规范化为 %q", prefix, got)
		}
	}
	for _, raw := range []string{"http://example.org/a.png", "//example.org/a.png", "https://i0.hdslb.com.example.org/a.png", "https://i0.hdslb.com:443/a.png", "http://user@i0.hdslb.com/a.png"} {
		if PreviewAllowed("bilibili", raw) {
			t.Errorf("不应接受 %q", raw)
		}
	}
	if got := PreviewURL("lofter", "//imglf5.lf127.net/fixture.jpg"); got != "https://imglf5.lf127.net/fixture.jpg" {
		t.Fatalf("LOFTER 封面: %q", got)
	}
}

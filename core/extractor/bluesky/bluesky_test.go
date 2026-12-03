package bluesky

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

const did = "did:plc:z72i7hdynmk6r22z27h6tvur"

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExtractOwnGalleryMedia(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	raw := pngData.Bytes()
	digest := sha256.Sum256(raw)
	cid := "b" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).
		EncodeToString(append([]byte{1, 0x55, 0x12, 0x20}, digest[:]...)))
	post := target{did, "self"}
	recordItem := map[string]any{"$type": "app.bsky.embed.gallery#image", "image": map[string]any{
		"ref": map[string]string{"$link": cid}, "mimeType": "image/png", "size": len(raw),
	}}
	viewItem := map[string]any{"$type": "app.bsky.embed.gallery#viewImage",
		"thumbnail": "https://cdn.bsky.app/img/feed_thumbnail/plain/" + did + "/" + cid + "@jpeg",
	}
	recordMedia := map[string]any{"$type": "app.bsky.embed.gallery", "items": []any{recordItem, recordItem}}
	viewMedia := map[string]any{"$type": "app.bsky.embed.gallery#view", "items": []any{viewItem, viewItem}}
	postRecord := map[string]any{"text": "测试帖子", "embed": map[string]any{"$type": "app.bsky.embed.recordWithMedia", "media": recordMedia}}
	postView := map[string]any{
		"uri": post.uri(), "author": map[string]string{"did": did, "handle": "bsky.app"},
		"record": postRecord, "embed": map[string]any{"$type": "app.bsky.embed.recordWithMedia#view", "media": viewMedia,
			"record": map[string]any{"uri": "at://" + did + "/app.bsky.feed.post/quoted"}},
	}
	var blobCalls int
	var pdsHost = "https://a.public.example"
	client := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		var data []byte
		contentType := "application/json"
		switch r.URL.Host + r.URL.Path {
		case "public.api.bsky.app/xrpc/com.atproto.identity.resolveHandle":
			data, _ = json.Marshal(map[string]string{"did": did})
		case "public.api.bsky.app/xrpc/app.bsky.feed.getPostThread":
			if r.URL.Query().Get("uri") != post.uri() {
				t.Fatalf("请求了其他帖子：%s", r.URL)
			}
			data, _ = json.Marshal(map[string]any{"thread": map[string]any{
				"$type": "app.bsky.feed.defs#threadViewPost", "post": postView,
			}})
		case "plc.directory/" + did:
			data, _ = json.Marshal(map[string]any{"id": did, "service": []map[string]string{
				{"id": "#atproto_pds", "type": "AtprotoPersonalDataServer", "serviceEndpoint": pdsHost},
			}})
		case "a.public.example/xrpc/com.atproto.sync.getBlob":
			if r.URL.Query().Get("did") != did || r.URL.Query().Get("cid") != cid || r.Header.Get("Cookie") != "" {
				t.Fatalf("Blob 请求未绑定正确身份：%s", r.URL)
			}
			blobCalls++
			data, contentType = raw, "image/png"
		default:
			t.Fatalf("访问了意外的服务：%s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(data)),
			Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	e := &Extractor{apiClient: client, mediaClient: client}
	ctx := context.Background()
	result, err := e.Extract(ctx, "https://bsky.app/profile/bsky.app/post/self?ref=share", extractor.ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.ID != post.uri() || !result.IsAnonymous || len(result.MediaItems) != 2 || blobCalls != 2 {
		t.Fatalf("解析结果不符：%+v，Blob 请求数 %d", result, blobCalls)
	}
	for i, item := range result.MediaItems {
		stream := item.ProgressiveStreams[0]
		if item.Index != i+1 || item.PostID != result.ID || item.Type != extractor.MediaTypeImage ||
			item.CoverURL == "" || stream.Width != 3 || stream.Height != 2 || stream.Container != "png" ||
			!ValidSelection(post.uri(), item.ID, stream.StreamKey) {
			t.Fatalf("资源身份或属性不符：%+v", item)
		}
	}
	if result.MediaItems[0].ID == result.MediaItems[1].ID {
		t.Fatal("同一 Blob 的两个位置得到了相同选择身份")
	}

	path := filepath.Join(t.TempDir(), "blob")
	stream := result.MediaItems[0].ProgressiveStreams[0]
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateFile(ctx, path, stream); err != nil {
		t.Fatal(err)
	}
	changed := bytes.Clone(raw)
	changed[len(changed)-1] ^= 1
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if ValidateFile(ctx, path, stream) == nil {
		t.Fatal("接受了长度相同但内容不同的 Blob")
	}

	pdsHost = "https://127.0.0.1"
	if _, err := e.Extract(ctx, post.uri(), extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrAPIDenied) || blobCalls != 2 {
		t.Fatalf("恶意 DID 文档未被阻止：%v", err)
	}
	postView["labels"] = []map[string]string{{"val": "!no-unauthenticated"}}
	if _, err := e.Extract(ctx, post.uri(), extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrAPIDenied) || blobCalls != 2 {
		t.Fatalf("限制匿名的帖子仍尝试访问 Blob：%v", err)
	}
}

func TestPublicNetworkAndPostAddress(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.1.2.3", "100.64.0.1", "169.254.169.254", "198.18.0.1", "::1", "::ffff:192.168.1.1", "fe80::1", "fc00::1", "64:ff9b::a00:1", "2002:7f00:1::"} {
		if httpguard.IsPublicIP(netip.MustParseAddr(ip)) {
			t.Errorf("接受了非公网地址 %s", ip)
		}
	}
	if !httpguard.IsPublicIP(netip.MustParseAddr("8.8.8.8")) || !httpguard.IsPublicIP(netip.MustParseAddr("2606:4700::1")) ||
		trustedPlatformRoute("pds.example.com") || trustedPlatformRoute("puffball.us-east.host.bsky.network.evil.org") {
		t.Fatal("公网地址或平台受信域名判断错误")
	}
	for _, raw := range []string{"https://pds.internal/blob", "http://pds.example.com/blob", "https://[::1]/", "https://host:443", "https://user@pds.example.com/"} {
		u, err := url.Parse(raw)
		if err != nil || MediaClient().CheckRedirect(&http.Request{URL: u}, nil) == nil {
			t.Errorf("接受了非法跳转 %s", raw)
		}
	}
	for _, raw := range []string{"https://bsky.app.evil/profile/a.b/post/one", "https://bsky.app/profile/a.b/post/%2e%2e", "at://" + did + "/other/one", "https://bsky.app/profile/did:web:tenant.com:extra/post/one"} {
		if New().Match(raw) {
			t.Errorf("接受无效帖子链接 %s", raw)
		}
	}
	if CleanSource("at://did:web:de1.tentacle.expert/app.bsky.feed.post/3l3w4tnezek2e") !=
		"https://bsky.app/profile/did:web:de1.tentacle.expert/post/3l3w4tnezek2e" {
		t.Fatal("did:web AT URI 规范化失败")
	}
}

func TestPlaylistMetadata(t *testing.T) {
	if _, variant := readPlaylist("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n720p/main.m3u8\n"); variant != "720p/main.m3u8" {
		t.Fatalf("未识别播放规格：%q", variant)
	}
	if duration, variant := readPlaylist("#EXTM3U\n#EXTINF:2.25,\nsegment1.ts\n#EXTINF:0.5,\nsegment2.ts\n#EXT-X-ENDLIST"); duration != 2.75 || variant != "" {
		t.Fatalf("未正确读取时长，得到 %v %q", duration, variant)
	}
}

func TestVideoCoverRedirectPolicy(t *testing.T) {
	const cid = "bafkreiew3laj2to7km3kli6g5dmb7xbqygqa7otzirszqvnousjallw6eq"
	source, _ := url.Parse("https://video.bsky.app/watch/did%3Aplc%3Az72i7hdynmk6r22z27h6tvur/" + cid + "/thumbnail.jpg")
	if !IsCoverURL(source.String()) || !trustedPlatformRoute("video.cdn.bsky.app") {
		t.Fatal("平台视频封面或 TUN 路径不可用")
	}
	client := PreviewClient()
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"https://video.cdn.bsky.app/hls/" + did + "/" + cid + "/thumbnail.jpg", true},
		{"https://video.cdn.bsky.app/hls/" + did + "/" + cid + "/playlist.m3u8", false},
		{"https://video.cdn.bsky.app/hls/" + did + "/" + cid + "/other.jpg", false},
		{"https://video.cdn.bsky.app/hls/local/" + cid + "/thumbnail.jpg", false},
		{"https://video.cdn.bsky.app.evil.test/hls/" + did + "/" + cid + "/thumbnail.jpg", false},
		{"http://video.cdn.bsky.app/hls/" + did + "/" + cid + "/thumbnail.jpg", false},
		{"https://127.0.0.1/hls/" + did + "/" + cid + "/thumbnail.jpg", false},
	} {
		next, _ := url.Parse(tc.raw)
		admitted := IsCoverURL(tc.raw) && client.CheckRedirect(&http.Request{URL: next}, []*http.Request{{URL: source}}) == nil
		if admitted != tc.want {
			t.Errorf("跳转判定 %q = %t，预期 %t", tc.raw, admitted, tc.want)
		}
	}
}

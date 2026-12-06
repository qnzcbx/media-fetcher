package bluesky

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"media-fetcher/core/extractor"
)

func TestRenderRichTextHTMLUTF8Facets(t *testing.T) {
	// 包含中文、Emoji（4 字节）、组合字符（e\u0301）、多语言混排、多链接、提及、话题标签与危险协议/越界/重叠/半字符异常 facet。
	text := "你好👋 cafe\u0301 访问 docs.bsky.app 联系 @bsky.app #Go语言\n\n第二段 <script>alert(1)</script> 和 https://example.org/ok"
	linkStart := strings.Index(text, "docs.bsky.app")
	linkEnd := linkStart + len("docs.bsky.app")
	mentionStart := strings.Index(text, "@bsky.app")
	mentionEnd := mentionStart + len("@bsky.app")
	tagStart := strings.Index(text, "#Go语言")
	tagEnd := tagStart + len("#Go语言")
	secondLinkStart := strings.Index(text, "https://example.org/ok")
	secondLinkEnd := secondLinkStart + len("https://example.org/ok")
	emojiStart := strings.Index(text, "👋")

	facets := []richtextFacet{
		{
			Index:    facetByteSlice{ByteStart: linkStart, ByteEnd: linkEnd},
			Features: []facetFeature{{Type: "app.bsky.richtext.facet#link", URI: "https://docs.bsky.app/docs/advanced-guides/post-richtext"}},
		},
		// 重叠 facet：必须被跳过，不能截断或重复原文。
		{
			Index:    facetByteSlice{ByteStart: linkStart + 2, ByteEnd: linkEnd + 3},
			Features: []facetFeature{{Type: "app.bsky.richtext.facet#link", URI: "https://overlap.invalid"}},
		},
		// 落在 4 字节 Emoji 中间的非法 UTF-8 字节偏移：必须忽略且保留原字符完整。
		{
			Index:    facetByteSlice{ByteStart: emojiStart + 1, ByteEnd: emojiStart + 3},
			Features: []facetFeature{{Type: "app.bsky.richtext.facet#link", URI: "https://midrune.invalid"}},
		},
		// 越界与危险协议 javascript: 必须被拒绝。
		{
			Index:    facetByteSlice{ByteStart: 0, ByteEnd: 9999},
			Features: []facetFeature{{Type: "app.bsky.richtext.facet#link", URI: "https://oob.invalid"}},
		},
		{
			Index:    facetByteSlice{ByteStart: 0, ByteEnd: len("你好")},
			Features: []facetFeature{{Type: "app.bsky.richtext.facet#link", URI: "javascript:alert(1)"}},
		},
		{
			Index:    facetByteSlice{ByteStart: mentionStart, ByteEnd: mentionEnd},
			Features: []facetFeature{{Type: "app.bsky.richtext.facet#mention", DID: did}},
		},
		{
			Index:    facetByteSlice{ByteStart: tagStart, ByteEnd: tagEnd},
			Features: []facetFeature{{Type: "app.bsky.richtext.facet#tag", Tag: "Go语言"}},
		},
		{
			Index:    facetByteSlice{ByteStart: secondLinkStart, ByteEnd: secondLinkEnd},
			Features: []facetFeature{{Type: "app.bsky.richtext.facet#link", URI: "https://example.org/ok"}},
		},
	}

	got := renderRichTextHTML(text, facets)
	for _, want := range []string{
		"<p>你好👋 cafe\u0301 访问 ",
		`<a href="https://docs.bsky.app/docs/advanced-guides/post-richtext">docs.bsky.app</a>`,
		`<a href="https://bsky.app/profile/` + did + `">@bsky.app</a>`,
		`<a href="https://bsky.app/hashtag/Go%E8%AF%AD%E8%A8%80">#Go语言</a>`,
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		`<a href="https://example.org/ok">https://example.org/ok</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("富文本渲染缺少 %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{"javascript:", "overlap.invalid", "midrune.invalid", "oob.invalid"} {
		if strings.Contains(got, bad) {
			t.Fatalf("富文本渲染包含异常内容 %q:\n%s", bad, got)
		}
	}
}

func TestExtractPureTextQuoteAndExternalWithoutPDS(t *testing.T) {
	post := target{did, "textonly"}
	quotedURI := "at://did:plc:ewvi7nxzyoun6zhxrhs64oiz/app.bsky.feed.post/3l3vgf77uco2g"
	createdAt := "2026-11-18T08:30:00.000Z"

	postView := map[string]any{
		"uri": post.uri(),
		"author": map[string]string{
			"did":         did,
			"handle":      "bsky.app",
			"displayName": "Bluesky Official",
		},
		"record": map[string]any{
			"$type":     "app.bsky.feed.post",
			"text":      "纯文本测试帖 🎉\n\n附带引用帖与正常段落。",
			"createdAt": createdAt,
			"embed": map[string]any{
				"$type": "app.bsky.embed.record",
				"record": map[string]any{
					"uri": quotedURI,
					"cid": "bafyreitest",
				},
			},
		},
		"embed": map[string]any{
			"$type": "app.bsky.embed.record#view",
			"record": map[string]any{
				"$type": "app.bsky.embed.record#viewRecord",
				"uri":   quotedURI,
				"author": map[string]string{
					"did":    "did:plc:ewvi7nxzyoun6zhxrhs64oiz",
					"handle": "atproto.com",
				},
				"value": map[string]string{
					"text": "QUOTED AUTHOR SECRET TEXT MUST NOT MERGE",
				},
			},
		},
	}

	pdsCalled := false
	client := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "plc.directory" {
			pdsCalled = true
			t.Fatalf("纯文本帖不应触发 PDS 发现请求: %s", r.URL)
		}
		var data []byte
		switch r.URL.Host + r.URL.Path {
		case "public.api.bsky.app/xrpc/com.atproto.identity.resolveHandle":
			data, _ = json.Marshal(map[string]string{"did": did})
		case "public.api.bsky.app/xrpc/app.bsky.feed.getPostThread":
			data, _ = json.Marshal(map[string]any{"thread": map[string]any{
				"$type": "app.bsky.feed.defs#threadViewPost", "post": postView,
			}})
		default:
			t.Fatalf("意外请求: %s", r.URL)
		}
		return &http.Response{
			StatusCode: http.StatusOK, ContentLength: int64(len(data)),
			Header: http.Header{"Content-Type": {"application/json"}},
			Body:   io.NopCloser(bytes.NewReader(data)),
		}, nil
	})}

	e := &Extractor{apiClient: client, mediaClient: client}
	info, err := e.Extract(context.Background(), "https://bsky.app/profile/bsky.app/post/textonly", extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("纯文本帖解析失败: %v", err)
	}
	if pdsCalled {
		t.Fatal("纯文本帖触发了 PDS 发现")
	}
	if info.Type != extractor.MediaTypeDocument || len(info.MediaItems) != 0 || info.Article == nil {
		t.Fatalf("纯文本帖应返回文档类型与 ArticleWork: %+v", info)
	}
	art := info.Article
	wantTime, _ := time.Parse(time.RFC3339Nano, createdAt)
	if !art.Complete || art.Kind != "post" || art.DefaultFormat != "md" || art.PublishedAt != wantTime.UnixMilli() {
		t.Fatalf("ArticleWork 元数据异常: %+v", art)
	}
	if !strings.Contains(art.HTML, "https://bsky.app/profile/atproto.com/post/3l3vgf77uco2g") ||
		!strings.Contains(art.HTML, did) {
		t.Fatalf("缺少引用链接或 DID: %s", art.HTML)
	}
	if strings.Contains(art.HTML, "QUOTED AUTHOR SECRET TEXT MUST NOT MERGE") {
		t.Fatalf("不得将引用作者正文并入当前作者正文: %s", art.HTML)
	}
}

func TestArticleImageSecurityAndCIDVerify(t *testing.T) {
	raw := []byte("bluesky-article-blob-bytes")
	digest := sha256.Sum256(raw)
	cid := "b" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).
		EncodeToString(append([]byte{1, 0x55, 0x12, 0x20}, digest[:]...)))

	goodBlob := "https://pds.example.com/xrpc/com.atproto.sync.getBlob?did=" + did + "&cid=" + cid
	if _, err := ArticleImageClient(goodBlob); err != nil {
		t.Fatalf("合法 PDS Blob 地址被拒绝: %v", err)
	}
	goodCDN := "https://cdn.bsky.app/img/feed_fullsize/plain/" + did + "/" + cid + "@jpeg"
	if _, err := ArticleImageClient(goodCDN); err != nil {
		t.Fatalf("合法 CDN 全尺寸图片地址被拒绝: %v", err)
	}
	for _, bad := range []string{
		"https://evil.example/img.jpg",
		"http://cdn.bsky.app/img/feed_fullsize/plain/" + did + "/" + cid + "@jpeg",
		"https://127.0.0.1/xrpc/com.atproto.sync.getBlob?did=" + did + "&cid=" + cid,
		"https://pds.example.com/xrpc/com.atproto.sync.getBlob?did=" + did + "&cid=badcid",
	} {
		if _, err := ArticleImageClient(bad); !errors.Is(err, extractor.ErrAPIDenied) {
			t.Fatalf("非法文章图片地址 %q 应返回 ErrAPIDenied，实际 %v", bad, err)
		}
	}

	p := filepath.Join(t.TempDir(), "blob.bin")
	if err := os.WriteFile(p, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyArticleImage(context.Background(), goodBlob, p); err != nil {
		t.Fatalf("匹配 CID 的 Blob 校验失败: %v", err)
	}
	if err := os.WriteFile(p, append(raw, '!'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyArticleImage(context.Background(), goodBlob, p); err == nil {
		t.Fatal("篡改后的 Blob 必须被 CID 校验拦截")
	}
}

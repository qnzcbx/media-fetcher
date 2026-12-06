package threads

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"media-fetcher/core/extractor"
)

func makePNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 30, G: 90, B: 200, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func wrapSJSPage(posts []map[string]any, ogURL string) []byte {
	items := make([]map[string]any, len(posts))
	for i, p := range posts {
		items[i] = map[string]any{"post": p}
	}
	payload := map[string]any{
		"require": []any{
			[]any{"ScheduledServerJS", "handle", nil, []any{
				map[string]any{
					"__bbox": map[string]any{
						"result": map[string]any{
							"data": map[string]any{
								"data": map[string]any{
									"edges": []any{
										map[string]any{"node": map[string]any{"thread_items": items}},
									},
								},
							},
						},
					},
				},
			}},
		},
	}
	raw, _ := json.Marshal(payload)
	head := ""
	if ogURL != "" {
		head = fmt.Sprintf(`<meta property="og:url" content="%s" />`, ogURL)
	}
	return []byte(fmt.Sprintf(`<html><head>%s</head><body><script type="application/json" data-sjs>%s</script></body></html>`, head, raw))
}

func TestParseURLAndCleanSource(t *testing.T) {
	valid := []struct {
		raw       string
		wantCode  string
		wantShare string
		wantClean string
	}{
		{"https://www.threads.com/@zuck/post/DfihFPxkaZ1", "DfihFPxkaZ1", "", "https://www.threads.com/@zuck/post/DfihFPxkaZ1"},
		{"https://www.threads.net/@kfury/post/DaGcWDwj8tW/?xmt=track&slof=1#top", "DaGcWDwj8tW", "", "https://www.threads.com/@kfury/post/DaGcWDwj8tW"},
		{"分享 https://threads.com/@verge/post/DOOS4_rjtbR?xmt=abc。", "DOOS4_rjtbR", "", "https://www.threads.com/@verge/post/DOOS4_rjtbR"},
		{"https://www.threads.com/t/DaGcWDwj8tW/", "DaGcWDwj8tW", "", "https://www.threads.com/t/DaGcWDwj8tW"},
		{"https://www.threads.com/share/BBkykdNbKs/", "", "BBkykdNbKs", "https://www.threads.com/share/BBkykdNbKs"},
	}
	for _, tc := range valid {
		got, err := parseURL(tc.raw)
		if err != nil {
			t.Fatalf("parseURL(%q) 失败: %v", tc.raw, err)
		}
		if got.code != tc.wantCode || got.shareCode != tc.wantShare || got.source != tc.wantClean {
			t.Fatalf("parseURL(%q) = %+v", tc.raw, got)
		}
		if CleanSource(tc.raw) != tc.wantClean {
			t.Fatalf("CleanSource(%q) = %q，期望 %q", tc.raw, CleanSource(tc.raw), tc.wantClean)
		}
	}

	invalid := []string{
		"https://www.threads.com/",
		"https://www.threads.com/@zuck",
		"https://www.threads.com/search?q=test",
		"https://www.threads.com:8443/@zuck/post/DfihFPxkaZ1",
		"https://user:pass@www.threads.com/@zuck/post/DfihFPxkaZ1",
		"https://threads.com.evil.org/@zuck/post/DfihFPxkaZ1",
		"https://www.instagram.com/p/C_dm5PsPFwc/",
	}
	for _, raw := range invalid {
		if _, err := parseURL(raw); !errors.Is(err, extractor.ErrInvalidURL) {
			t.Fatalf("应拒绝非法链接 %q，实际 %v", raw, err)
		}
	}

	if !ValidSelection("DfihFPxkaZ1", "pk:4026926201812998055", "image:2000x1500:jpg") {
		t.Fatal("合法选择被拒绝")
	}
	if ValidSelection("DfihFPxkaZ1", "../bad", "image:1x1:jpg") {
		t.Fatal("非法媒体 ID 未被拒绝")
	}
	if !IsMediaURL("https://scontent-lax3-2.cdninstagram.com/v/t51/photo.jpg?oe=1") || IsMediaURL("https://evil.example/a.jpg") {
		t.Fatal("CDN 域名白名单校验异常")
	}
}

func TestExtractPhotosCarouselOverflowAndTargetIsolation(t *testing.T) {
	png800 := makePNGBytes(t, 800, 600)
	png400 := makePNGBytes(t, 400, 300)

	t.Run("多帖页面仅选中目标 shortcode 且按最高可用质量选图", func(t *testing.T) {
		page := wrapSJSPage([]map[string]any{
			{
				"code": "OTHERPOST1", "pk": "111", "media_type": 1,
				"user":    map[string]any{"username": "other", "full_name": "Other"},
				"caption": map[string]any{"text": "wrong post"},
			},
			{
				"code": "TARGET1234", "pk": "222", "media_type": 1, "taken_at": 1796413820,
				"original_width": 800, "original_height": 600,
				"user":    map[string]any{"username": "threads", "full_name": "Threads"},
				"caption": map[string]any{"text": "Hello @alice 👇"},
				"image_versions2": map[string]any{
					"candidates": []map[string]any{
						{"url": "https://scontent-lax3-2.cdninstagram.com/v/small.png", "width": 400, "height": 300},
						{"url": "https://scontent-lax3-2.cdninstagram.com/v/large.png", "width": 800, "height": 600},
					},
				},
			},
		}, "")

		e := &Extractor{
			fetch: func(context.Context, target) (pageResponse, error) {
				return pageResponse{body: page, finalURL: "https://www.threads.com/@threads/post/TARGET1234"}, nil
			},
			probe: func(_ context.Context, _, addr string, _ int) (prefixData, error) {
				if strings.Contains(addr, "large.png") {
					return prefixData{data: png800, total: int64(len(png800)), ranged: true}, nil
				}
				return prefixData{data: png400, total: int64(len(png400)), ranged: true}, nil
			},
		}

		info, err := e.Extract(t.Context(), "https://www.threads.net/@threads/post/TARGET1234?xmt=1", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("Extract 失败: %v", err)
		}
		if info.ID != "TARGET1234" || info.SourceURL != "https://www.threads.com/@threads/post/TARGET1234" {
			t.Fatalf("规范化身份异常: %+v", info)
		}
		if len(info.MediaItems) != 1 || info.MediaItems[0].Type != extractor.MediaTypeImage {
			t.Fatalf("应返回 1 项图片: %+v", info.MediaItems)
		}
		s := info.MediaItems[0].ProgressiveStreams[0]
		if s.Width != 800 || s.Height != 600 || s.Container != "png" || !strings.Contains(s.URL, "large.png") {
			t.Fatalf("应选中 800x600 最高质量候选图: %+v", s)
		}
		if !strings.Contains(info.MediaItems[0].CoverURL, "small.png") {
			t.Fatalf("预览图应优先采用轻量缩略图: %q", info.MediaItems[0].CoverURL)
		}
		if info.Article == nil || !info.Article.Complete || len(info.Article.Images) != 1 {
			t.Fatalf("同时应构建完整正文与关联图片: %+v", info.Article)
		}
	})

	t.Run("Carousel 超过 32 项时记入 UnavailableMedia 不静默丢弃", func(t *testing.T) {
		carousel := make([]map[string]any, 35)
		for i := range carousel {
			carousel[i] = map[string]any{
				"pk": fmt.Sprintf("%d", 1000+i), "media_type": 1,
				"original_width": 800, "original_height": 600,
				"image_versions2": map[string]any{
					"candidates": []map[string]any{
						{"url": fmt.Sprintf("https://scontent-lax3-2.cdninstagram.com/v/c%02d.png", i+1), "width": 800, "height": 600},
					},
				},
			}
		}
		page := wrapSJSPage([]map[string]any{{
			"code": "CAROUSEL35", "pk": "999", "media_type": 8,
			"user":           map[string]any{"username": "photog", "full_name": "Photog"},
			"carousel_media": carousel,
		}}, "")
		e := &Extractor{
			fetch: func(context.Context, target) (pageResponse, error) {
				return pageResponse{body: page, finalURL: "https://www.threads.com/@photog/post/CAROUSEL35"}, nil
			},
			probe: func(context.Context, string, string, int) (prefixData, error) {
				return prefixData{data: png800, total: int64(len(png800)), ranged: true}, nil
			},
		}
		info, err := e.Extract(t.Context(), "https://www.threads.com/@photog/post/CAROUSEL35", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("Extract 失败: %v", err)
		}
		if len(info.MediaItems) != maxMediaItems || info.UnavailableMedia != 3 {
			t.Fatalf("应返回 %d 项并报告 3 项未展示，实际 items=%d unavailable=%d", maxMediaItems, len(info.MediaItems), info.UnavailableMedia)
		}
	})
}

func TestExtractTextAttachmentQuotedAndDASH(t *testing.T) {
	t.Run("Text Attachment 完整长文与样式渲染、引用帖不并入当前作者正文", func(t *testing.T) {
		longBody := strings.Repeat("Long-form essay paragraph with real analysis. ", 30)
		page := wrapSJSPage([]map[string]any{{
			"code": "DOOS4_rjtbR", "pk": "3714989824131651281", "media_type": 19, "taken_at": 1757081319,
			"user":    map[string]any{"username": "verge", "full_name": "The Verge"},
			"caption": map[string]any{"text": "Intro note"},
			"text_post_app_info": map[string]any{
				"text_fragments": map[string]any{
					"fragments": []map[string]any{
						{"fragment_type": "plaintext", "plaintext": "Intro "},
						{"fragment_type": "plaintext", "plaintext": "bold note", "styling_info": []string{"bold"}},
					},
				},
				"snippet_attachment_info": map[string]any{
					"title": "Deep Dive Essay",
					"text_fragments": map[string]any{
						"fragments": []map[string]any{
							{"plaintext": "Opening highlight", "styling_info": []string{"italic"}},
							{"plaintext": "\n\n" + longBody + " <script>bad()</script>"},
						},
					},
					"link_preview_attachment": map[string]any{
						"title": "Read original",
						"url":   "https://www.theverge.com/story",
					},
				},
				"share_info": map[string]any{
					"quoted_post": map[string]any{
						"code":    "QUOTED99",
						"caption": map[string]any{"text": "Other author secret text must not merge"},
						"user":    map[string]any{"username": "otherauthor"},
					},
				},
			},
		}}, "")

		e := &Extractor{
			fetch: func(context.Context, target) (pageResponse, error) {
				return pageResponse{body: page, finalURL: "https://www.threads.com/@verge/post/DOOS4_rjtbR"}, nil
			},
		}
		info, err := e.Extract(t.Context(), "https://www.threads.com/@verge/post/DOOS4_rjtbR", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("Extract 失败: %v", err)
		}
		if info.Type != extractor.MediaTypeDocument || info.Article == nil {
			t.Fatalf("应返回文档类型与 ArticleWork: %+v", info)
		}
		art := info.Article
		if art.Kind != "long_post" || art.Title != "Deep Dive Essay" || !art.Complete || art.WordCount < 100 {
			t.Fatalf("长文附件元数据异常: %+v", art)
		}
		for _, want := range []string{
			"<strong>bold note</strong>",
			"<hr>",
			"<h2>Deep Dive Essay</h2>",
			"<em>Opening highlight</em>",
			"&lt;script&gt;bad()&lt;/script&gt;",
			`href="https://www.theverge.com/story"`,
			`href="https://www.threads.com/@otherauthor/post/QUOTED99"`,
		} {
			if !strings.Contains(art.HTML, want) {
				t.Fatalf("长文 HTML 缺少 %q:\n%s", want, art.HTML)
			}
		}
		if strings.Contains(art.HTML, "Other author secret text must not merge") {
			t.Fatalf("不得将引用帖正文混入当前作者原文: %s", art.HTML)
		}
	})

	t.Run("视频 DASH 解析支持全文件音视频混流并拒绝 DRM", func(t *testing.T) {
		mpdXML := `<?xml version="1.0"?><MPD type="static" mediaPresentationDuration="PT11.5S"><Period><AdaptationSet contentType="video"><Representation id="v1" mimeType="video/mp4" codecs="avc1.4d001e" width="1280" height="720" bandwidth="1200000" FBContentLength="2000000"><BaseURL>https://scontent-lax3-2.cdninstagram.com/v/v1.mp4</BaseURL><SegmentBase indexRange="0-999"><Initialization range="0-500"/></SegmentBase></Representation></AdaptationSet><AdaptationSet contentType="audio"><Representation id="a1" mimeType="audio/mp4" codecs="mp4a.40.2" bandwidth="96000" FBContentLength="120000"><BaseURL>https://scontent-lax3-2.cdninstagram.com/v/a1.mp4</BaseURL></Representation></AdaptationSet></Period></MPD>`
		d := parseDASH(mpdXML)
		if d.protected || d.unsupported || len(d.video) != 1 || len(d.audio) != 1 || d.duration != 11.5 {
			t.Fatalf("DASH 解析异常: %+v", d)
		}
		vs := dashVariants(postNode{}, d)
		if len(vs) != 1 || vs[0].plan.Kind != extractor.DownloadMux || !vs[0].stream.HasAudio || vs[0].stream.Size != 2120000 {
			t.Fatalf("DASH 混流方案异常: %+v", vs)
		}

		drmXML := `<?xml version="1.0"?><MPD type="static"><Period><AdaptationSet><ContentProtection/><Representation id="v1"><BaseURL>https://scontent-lax3-2.cdninstagram.com/v/v1.mp4</BaseURL></Representation></AdaptationSet></Period></MPD>`
		if !parseDASH(drmXML).protected {
			t.Fatal("含 DRM 的 DASH 必须标记 protected")
		}
	})

	t.Run("视频规格去重：等价 DASH 与直连 MP4 优先保留直连、差异规格保留并补充标签", func(t *testing.T) {
		dash718 := variant{
			stream: extractor.VideoStream{
				StreamKey: "dash:18233709157334225v:18233709097334225a", Container: "mp4",
				Width: 1244, Height: 718, Codec: "avc1.64001f", FrameRate: "30",
				Bandwidth: 2525956, Size: 15072289, HasAudio: true,
			},
			plan:           extractor.MediaDownloadPlan{Kind: extractor.DownloadMux, Main: extractor.MediaDownloadTrack{URL: "https://scontent-lax3-1.cdninstagram.com/v/dash718.mp4"}, Audio: extractor.MediaDownloadTrack{URL: "https://scontent-lax3-2.cdninstagram.com/v/a.mp4"}},
			audioCodec:     "aac",
			audioBandwidth: 44834,
		}
		dash358 := variant{
			stream: extractor.VideoStream{
				StreamKey: "dash:18233709154334225v:18233709097334225a", Container: "mp4",
				Width: 620, Height: 358, Codec: "avc1.4d001e", FrameRate: "30",
				Bandwidth: 663623, Size: 4154361, HasAudio: true,
			},
			plan:           extractor.MediaDownloadPlan{Kind: extractor.DownloadMux, Main: extractor.MediaDownloadTrack{URL: "https://scontent-lax3-2.cdninstagram.com/v/dash358.mp4"}, Audio: extractor.MediaDownloadTrack{URL: "https://scontent-lax3-2.cdninstagram.com/v/a.mp4"}},
			audioCodec:     "aac",
			audioBandwidth: 44834,
		}
		direct718 := variant{
			stream: extractor.VideoStream{
				StreamKey: "mp4:33e5a42a", Container: "mp4",
				Width: 1244, Height: 718, Codec: "h264", FrameRate: "30",
				Bandwidth: 2523674, Size: 15090245, HasAudio: true,
			},
			plan:           extractor.MediaDownloadPlan{Kind: extractor.DownloadProgressive, Main: extractor.MediaDownloadTrack{URL: "https://scontent-lax3-1.cdninstagram.com/v/direct718.mp4"}},
			audioCodec:     "aac",
			audioBandwidth: 43483,
		}
		// 1. 等价 DASH + 直连 MP4 + 重复直连：收敛为 718p(直连 MP4) 与 358p(DASH) 两档。
		merged := mergeVariants([]variant{dash718, dash358}, []variant{direct718, direct718})
		item := extractor.MediaItem{Type: extractor.MediaTypeVideo}
		setVariants(&item, merged)
		if len(item.ProgressiveStreams) != 2 || len(item.DownloadPlans) != 2 {
			t.Fatalf("应收敛为 2 档并同步收敛 DownloadPlans: streams=%d plans=%d", len(item.ProgressiveStreams), len(item.DownloadPlans))
		}
		if item.ProgressiveStreams[0].StreamKey != "mp4:33e5a42a" || item.ProgressiveStreams[0].QualityLabel != "718p" {
			t.Fatalf("等价 718p 应优先保留直连 MP4: %+v", item.ProgressiveStreams[0])
		}
		if item.ProgressiveStreams[1].StreamKey != dash358.stream.StreamKey || item.ProgressiveStreams[1].QualityLabel != "358p" {
			t.Fatalf("低画质 358p 应保留: %+v", item.ProgressiveStreams[1])
		}
		if _, ok := item.DownloadPlans[dash718.stream.StreamKey]; ok {
			t.Fatal("已去重的 DASH 规格键不应残留在 DownloadPlans")
		}

		// 2. 同分辨率但不同真实编码/码率/有无音频：全部保留且标签自动区分。
		hevc718 := dash718
		hevc718.stream.StreamKey = "dash:hevc718:a1"
		hevc718.stream.Codec = "hvc1.1.6.L93"
		hevc718.stream.Bandwidth = 1400000
		hevc718.plan.Main.URL = "https://scontent-lax3-1.cdninstagram.com/v/hevc718.mp4"
		lowBitrate718 := dash718
		lowBitrate718.stream.StreamKey = "dash:low718:a1"
		lowBitrate718.stream.Bandwidth = 1100000
		lowBitrate718.stream.Size = 6800000
		lowBitrate718.plan.Main.URL = "https://scontent-lax3-1.cdninstagram.com/v/low718.mp4"
		silent718 := direct718
		silent718.stream.StreamKey = "mp4:silent718"
		silent718.stream.HasAudio = false
		silent718.plan.Kind = extractor.DownloadSilent
		silent718.plan.Main.URL = "https://scontent-lax3-1.cdninstagram.com/v/silent718.mp4"
		silent718.audioCodec = ""
		silent718.audioBandwidth = 0

		distinct := mergeVariants([]variant{direct718}, []variant{hevc718, lowBitrate718, silent718})
		if len(distinct) != 4 {
			t.Fatalf("同分辨率但不同编码/码率/音轨的 4 档规格必须全部保留，实际 %d", len(distinct))
		}
		item2 := extractor.MediaItem{Type: extractor.MediaTypeVideo}
		setVariants(&item2, distinct)
		seenLabels := make(map[string]bool)
		for _, s := range item2.ProgressiveStreams {
			if seenLabels[s.QualityLabel] {
				t.Fatalf("差异规格不应出现完全相同的显示标签: %+v", item2.ProgressiveStreams)
			}
			seenLabels[s.QualityLabel] = true
		}
	})

	t.Run("GIPHY 动图与受信任 CDN 边界校验", func(t *testing.T) {
		gif1x1 := []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\xff\xff\xff\x00\x00\x00!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
		page := wrapSJSPage([]map[string]any{{
			"code": "GIFPOST1", "pk": "777", "media_type": 19,
			"user": map[string]any{"username": "gifuser", "full_name": "Gif User"},
			"giphy_media_info": map[string]any{
				"id": "abc123gif",
				"first_party_cdn_proxied_images": map[string]any{
					"fixed_height": map[string]any{
						"url":    "https://scontent-lax3-2.cdninstagram.com/v/anim.gif",
						"width":  "1",
						"height": "1",
					},
				},
			},
		}}, "")
		e := &Extractor{
			fetch: func(context.Context, target) (pageResponse, error) {
				return pageResponse{body: page, finalURL: "https://www.threads.com/@gifuser/post/GIFPOST1"}, nil
			},
			probe: func(_ context.Context, _, _ string, _ int) (prefixData, error) {
				return prefixData{data: gif1x1, total: int64(len(gif1x1)), ranged: true}, nil
			},
		}
		info, err := e.Extract(t.Context(), "https://www.threads.com/@gifuser/post/GIFPOST1", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("Extract GIF 失败: %v", err)
		}
		if len(info.MediaItems) != 1 || info.MediaItems[0].Type != extractor.MediaTypeAnimated || info.MediaItems[0].ProgressiveStreams[0].Container != "gif" {
			t.Fatalf("应识别为 animated gif: %+v", info.MediaItems)
		}
		if !ValidSelection(info.ID, info.MediaItems[0].ID, info.MediaItems[0].ProgressiveStreams[0].StreamKey) {
			t.Fatalf("ValidSelection 应接受合法 GIF 选择: %+v", info.MediaItems[0])
		}
		if IsCoverURL("https://evil.com/x.jpg") || IsCoverURL("http://scontent-lax3-2.cdninstagram.com/x.jpg") || IsCoverURL("https://scontent-lax3-2.cdninstagram.com:8443/x.jpg") {
			t.Fatal("IsCoverURL 必须拒绝非受信任 host、HTTP 或非默认端口")
		}
	})

	t.Run("不存在与私密账号返回清晰错误分类", func(t *testing.T) {
		missingPage := wrapSJSPage([]map[string]any{{
			"code": "OTHER1111", "pk": "1", "media_type": 19,
			"user": map[string]any{"username": "u"},
		}}, "")
		eMissing := &Extractor{
			fetch: func(context.Context, target) (pageResponse, error) {
				return pageResponse{body: missingPage}, nil
			},
		}
		if _, err := eMissing.Extract(t.Context(), "https://www.threads.com/@u/post/MISSING99", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrResourceExpired) {
			t.Fatalf("缺失帖子应返回 ErrResourceExpired，实际 %v", err)
		}

		privPage := wrapSJSPage([]map[string]any{{
			"code": "PRIV1111", "pk": "2", "media_type": 19,
			"user": map[string]any{"username": "priv", "text_post_app_is_private": true},
		}}, "")
		ePriv := &Extractor{
			fetch: func(context.Context, target) (pageResponse, error) {
				return pageResponse{body: privPage}, nil
			},
		}
		if _, err := ePriv.Extract(t.Context(), "https://www.threads.com/@priv/post/PRIV1111", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrAPIDenied) {
			t.Fatalf("私密账号应返回 ErrAPIDenied，实际 %v", err)
		}
	})
}

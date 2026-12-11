package xiaohongshu

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"media-fetcher/core/extractor"
)

func makeJPEGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makePNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 0, G: 128, B: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeMinimalHEICBytes(w, h uint32) []byte {
	var buf bytes.Buffer
	// ftyp box: size=24, "ftyp", major="heic", minor=0, compat="mif1","heic"
	_ = binary.Write(&buf, binary.BigEndian, uint32(24))
	buf.WriteString("ftypheic")
	_ = binary.Write(&buf, binary.BigEndian, uint32(0))
	buf.WriteString("mif1heic")
	// ispe box: size=20, "ispe", version/flags=0, width, height
	_ = binary.Write(&buf, binary.BigEndian, uint32(20))
	buf.WriteString("ispe")
	_ = binary.Write(&buf, binary.BigEndian, uint32(0))
	_ = binary.Write(&buf, binary.BigEndian, w)
	_ = binary.Write(&buf, binary.BigEndian, h)
	return buf.Bytes()
}

func makeMinimalMP4Bytes() []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, uint32(20))
	buf.WriteString("ftypisom")
	_ = binary.Write(&buf, binary.BigEndian, uint32(0))
	buf.WriteString("isom")
	return buf.Bytes()
}

func TestParseURLAndCleanSource(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantOK    bool
		wantClean string
		wantShort bool
		wantID    string
		wantTok   string
	}{
		{
			name:      "App分享文案_xhslink_cn",
			raw:       "伪装学渣|高清壁纸存档 “我最近发现，喜欢你这件事，... https://xhslink.cn/o/27gx6tx9hLp 戳进【小红书】阅读这篇分享笔记~",
			wantOK:    true,
			wantClean: "https://xhslink.cn/o/27gx6tx9hLp",
			wantShort: true,
		},
		{
			name:      "App分享文案_xhslink_com_http升级https",
			raw:       "好物分享 http://xhslink.com/o/8bEsbYC7apd 复制这段口令",
			wantOK:    true,
			wantClean: "https://xhslink.com/o/8bEsbYC7apd",
			wantShort: true,
		},
		{
			name:      "完整discovery链接保留xsec_token与xsec_source并裁剪追踪参数",
			raw:       "https://www.xiaohongshu.com/discovery/item/6a255d48000000003503a29e?app_platform=ios&xsec_source=app_share&xsec_token=TOKEN_ABC123&share_id=dropme#frag",
			wantOK:    true,
			wantClean: "https://www.xiaohongshu.com/discovery/item/6a255d48000000003503a29e?xsec_source=app_share&xsec_token=TOKEN_ABC123",
			wantID:    "6a255d48000000003503a29e",
			wantTok:   "TOKEN_ABC123",
		},
		{
			name:      "explore链接无token也可识别并后续由解析提示缺少上下文",
			raw:       "https://www.xiaohongshu.com/explore/6b0e3714000000002c01ed3b",
			wantOK:    true,
			wantClean: "https://www.xiaohongshu.com/explore/6b0e3714000000002c01ed3b",
			wantID:    "6b0e3714000000002c01ed3b",
		},
		{
			name:   "拒绝作者主页",
			raw:    "https://www.xiaohongshu.com/user/profile/621661a800000000210238f5",
			wantOK: false,
		},
		{
			name:   "拒绝裸首页",
			raw:    "https://www.xiaohongshu.com/explore",
			wantOK: false,
		},
		{
			name:   "拒绝非官方域名",
			raw:    "https://evil.example.com/explore/6b0e3714000000002c01ed3b",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseURL(tc.raw)
			if (err == nil) != tc.wantOK {
				t.Fatalf("parseURL(%q) err=%v wantOK=%v", tc.raw, err, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if got.sourceURL != tc.wantClean || got.isShort != tc.wantShort || got.noteID != tc.wantID || got.xsecToken != tc.wantTok {
				t.Fatalf("got %+v, want clean=%q short=%v id=%q tok=%q", got, tc.wantClean, tc.wantShort, tc.wantID, tc.wantTok)
			}
			if CleanSource(tc.raw) != tc.wantClean {
				t.Fatalf("CleanSource mismatch: %q != %q", CleanSource(tc.raw), tc.wantClean)
			}
		})
	}

	if got := SafeCanonicalURL("6A255D48000000003503A29E"); got != "https://www.xiaohongshu.com/explore/6a255d48000000003503a29e" {
		t.Fatalf("SafeCanonicalURL=%q", got)
	}
	if got := RedactURL("https://www.xiaohongshu.com/discovery/item/6a255d48000000003503a29e?xsec_token=SECRET&sign=SIG"); strings.Contains(got, "SECRET") || strings.Contains(got, "SIG") {
		t.Fatalf("RedactURL leaked secret: %q", got)
	}
}

func TestSanitizeInitialStatePreservesStringLiterals(t *testing.T) {
	// 正文包含字面量 undefined、new Map([])、new Set([])、转义引号、多行、Emoji 和 </script>
	htmlDoc := []byte(`<html><head><script>window.__INITIAL_STATE__ = {"noteData":{"data":{"noteData":{"noteId":"6b0e3714000000002c01ed3b","type":"normal","title":"JS 笔记：undefined 与 new Map([]) 🎨","desc":"第一行包含 \"undefined\" 和 new Set([])\n第二行包含 </script> 与 \\\"转义\\\"","extra":undefined,"mapVal":new Map([]),"setVal":new Set([]),"nanVal":NaN,"infVal":Infinity,"arr":[undefined,1]}}}}</script></head></html>`)

	note, err := extractNoteFromHTML(htmlDoc, target{noteID: "6b0e3714000000002c01ed3b"}, "https://www.xiaohongshu.com/discovery/item/6b0e3714000000002c01ed3b")
	if err != nil {
		t.Fatalf("extractNoteFromHTML failed: %v", err)
	}
	if note.Title != `JS 笔记：undefined 与 new Map([]) 🎨` {
		t.Fatalf("title corrupted by sanitizer: %q", note.Title)
	}
	wantDesc := "第一行包含 \"undefined\" 和 new Set([])\n第二行包含 </script> 与 \\\"转义\\\""
	if note.Desc != wantDesc {
		t.Fatalf("desc corrupted by sanitizer:\ngot:  %q\nwant: %q", note.Desc, wantDesc)
	}
}

func TestRedirectAndTargetNoteIDValidation(t *testing.T) {
	t.Run("需要登录", func(t *testing.T) {
		_, err := extractNoteFromHTML([]byte("<html></html>"), target{isShort: true}, "https://www.xiaohongshu.com/login?redirectPath=x")
		if !errors.Is(err, extractor.ErrAPIDenied) || !strings.Contains(err.Error(), "登录") {
			t.Fatalf("got err=%v", err)
		}
	})
	t.Run("触发安全验证", func(t *testing.T) {
		_, err := extractNoteFromHTML([]byte("<html></html>"), target{isShort: true}, "https://www.xiaohongshu.com/website-login/captcha?verifyBiz=461")
		if !errors.Is(err, extractor.ErrAPIDenied) || !strings.Contains(err.Error(), "安全验证") {
			t.Fatalf("got err=%v", err)
		}
	})
	t.Run("无token裸链跳404提示缺少访问参数", func(t *testing.T) {
		_, err := extractNoteFromHTML([]byte("<html></html>"), target{noteID: "6b0e3714000000002c01ed3b"}, "https://www.xiaohongshu.com/404/sec_abc")
		if !errors.Is(err, extractor.ErrResourceExpired) || !strings.Contains(err.Error(), "缺少有效访问参数") {
			t.Fatalf("got err=%v", err)
		}
	})
	t.Run("短链过期跳sec_404提示重新复制", func(t *testing.T) {
		_, err := extractNoteFromHTML([]byte("<html></html>"), target{isShort: true}, "https://www.xiaohongshu.com/404/sec_expired")
		if !errors.Is(err, extractor.ErrResourceExpired) || !strings.Contains(err.Error(), "重新复制分享链接") {
			t.Fatalf("got err=%v", err)
		}
	})
	t.Run("拒绝返回不匹配的推荐笔记ID", func(t *testing.T) {
		body := []byte(`<script>window.__INITIAL_STATE__={"noteData":{"data":{"noteData":{"noteId":"aaaaaaaaaaaaaaaaaaaaaaaa","type":"normal","title":"推荐笔记"}}}}</script>`)
		_, err := extractNoteFromHTML(body, target{noteID: "6b0e3714000000002c01ed3b"}, "https://www.xiaohongshu.com/discovery/item/6b0e3714000000002c01ed3b")
		if err == nil {
			t.Fatal("must reject mismatched noteId")
		}
	})
}

func TestExtractMixedImagesLivePhotoHEICAndArticle(t *testing.T) {
	pngBytes := makePNGBytes(t, 2400, 1600)
	heicBytes := makeMinimalHEICBytes(2160, 2880)
	jpgHiRes := makeJPEGBytes(t, 2160, 2880)
	jpgStd := makeJPEGBytes(t, 1080, 1440)

	// 混合笔记：1) 普通 PNG 原图 2) 有声 HEIC 实况 3) 无声 JPEG 实况 4) 原图失败回退标准图
	htmlBody := []byte(`<script>window.__INITIAL_STATE__={
		"noteData":{"data":{"noteData":{
			"noteId":"6b03ef05000000002303e39a",
			"type":"normal",
			"title":"实况混排测试🎨",
			"desc":"第一段秋日记录\n\n第二段包含 #实况测试[话题]# 和链接 https://example.com/guide",
			"time":1795420457000,
			"lastUpdateTime":1795420999000,
			"user":{"userId":"5c932e16000000001601a110","nickName":"秋日摄影师"},
			"atUserList":[{"userId":"u2","nickname":"好友A"}],
			"tagList":[{"id":"t1","name":"实况测试"},{"id":"t2","name":"补充标签"}],
			"imageList":[
				{
					"fileId":"notes_pre_post/p1_png",
					"width":2400,"height":1600,
					"url":"http://sns-webpic-qc.xhscdn.com/p1_h5.jpg",
					"livePhoto":false
				},
				{
					"fileId":"notes_pre_post/p2_heic_live",
					"width":2160,"height":2880,
					"url":"http://sns-webpic-qc.xhscdn.com/p2_h5.jpg",
					"livePhoto":true,
					"stream":{
						"h264":[{
							"streamType":19,"width":1080,"height":1440,"fps":60,"duration":2300,
							"size":693508,"avgBitrate":2400000,"videoCodec":"h264","audioCodec":"aac","audioChannels":2,
							"masterUrl":"http://sns-video-v6.xhscdn.com/live2.mp4?sign=s1",
							"backupUrls":["http://sns-bak-v1.xhscdn.com/live2.mp4"]
						}]
					}
				},
				{
					"fileId":"notes_pre_post/p3_jpg_live",
					"width":2160,"height":2880,
					"url":"http://sns-webpic-qc.xhscdn.com/p3_h5.jpg",
					"livePhoto":true,
					"stream":{
						"h264":[{
							"streamType":19,"width":1440,"height":1080,"fps":30,"duration":1950,
							"size":533723,"avgBitrate":2189632,"videoCodec":"h264","audioChannels":0,
							"masterUrl":"http://sns-video-v6.xhscdn.com/live3.mp4?sign=s2"
						}]
					}
				},
				{
					"fileId":"notes_pre_post/p4_fallback",
					"width":2000,"height":2666,
					"url":"http://sns-webpic-qc.xhscdn.com/p4_h5.jpg",
					"livePhoto":false
				}
			]
		}}}
	}</script>`)

	ext := New()
	ext.fetch = func(_ context.Context, _ target) (pageResponse, error) {
		return pageResponse{
			finalURL: "https://www.xiaohongshu.com/discovery/item/6b03ef05000000002303e39a?xsec_token=SECRET_TOK",
			status:   200,
			body:     htmlBody,
		}, nil
	}
	ext.probe = func(_ context.Context, rawURL string, _ int) (prefixProbe, error) {
		switch rawURL {
		case "https://sns-img-bd.xhscdn.com/notes_pre_post/p1_png":
			return prefixProbe{data: pngBytes, total: int64(len(pngBytes)), ranged: true}, nil
		case "https://sns-img-bd.xhscdn.com/notes_pre_post/p2_heic_live":
			return prefixProbe{data: heicBytes, total: 608940, ranged: true}, nil
		case "https://ci.xiaohongshu.com/notes_pre_post/p2_heic_live?imageView2/format/jpeg":
			return prefixProbe{data: jpgHiRes, total: 641851, ranged: true}, nil
		case "https://sns-img-bd.xhscdn.com/notes_pre_post/p3_jpg_live":
			return prefixProbe{data: jpgHiRes, total: 2048000, ranged: true}, nil
		case "https://sns-img-bd.xhscdn.com/notes_pre_post/p4_fallback":
			return prefixProbe{}, extractor.ErrUnsupportedMedia
		case "https://sns-webpic-qc.xhscdn.com/p4_h5.jpg":
			return prefixProbe{data: jpgStd, total: int64(len(jpgStd)), ranged: true}, nil
		default:
			return prefixProbe{}, extractor.ErrUnsupportedMedia
		}
	}

	info, err := ext.Extract(context.Background(), "小红书分享\nhttp://xhslink.com/a/5c1xBSkztO5、复制打开", extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if info.SiteID != SiteID || info.ID != "6b03ef05000000002303e39a" {
		t.Fatalf("unexpected info identity: %+v", info)
	}
	if info.SourceURL != "https://xhslink.com/a/5c1xBSkztO5" {
		t.Fatalf("expected short link preserved as runtime SourceURL, got %q", info.SourceURL)
	}
	// 4 张图中有 2 张实况 => 共 6 项有序 MediaItems
	if len(info.MediaItems) != 6 {
		t.Fatalf("expected 6 media items, got %d", len(info.MediaItems))
	}

	// 验证每项独立稳定 ID、顺序 Index 与命名
	seenIDs := map[string]bool{}
	for idx, it := range info.MediaItems {
		if it.Index != idx+1 {
			t.Fatalf("item[%d].Index = %d, want %d", idx, it.Index, idx+1)
		}
		if seenIDs[it.ID] {
			t.Fatalf("duplicate media ID: %q", it.ID)
		}
		seenIDs[it.ID] = true
		if !ValidSelection(it.PostID, it.ID, it.ProgressiveStreams[0].StreamKey) {
			t.Fatalf("ValidSelection rejected item[%d]: id=%q key=%q", idx, it.ID, it.ProgressiveStreams[0].StreamKey)
		}
	}

	// #1 普通 PNG 原图
	if info.MediaItems[0].ProgressiveStreams[0].Container != "png" || info.MediaItems[0].ProgressiveStreams[0].QualityLabel != "原图" {
		t.Fatalf("item[0] expected raw PNG, got %+v", info.MediaItems[0].ProgressiveStreams[0])
	}
	// #2 HEIC 实况静态图：原图 HEIC + 兼容高清 JPEG
	p2Static := info.MediaItems[1]
	p2Live := info.MediaItems[2]
	if len(p2Static.ProgressiveStreams) != 2 || p2Static.ProgressiveStreams[0].Container != "heic" || p2Static.ProgressiveStreams[1].Container != "jpg" {
		t.Fatalf("p2 static expected HEIC + JPEG, got %+v", p2Static.ProgressiveStreams)
	}
	if p2Static.Title != "实况混排测试🎨 02" || p2Live.Title != "实况混排测试🎨 02_live" {
		t.Fatalf("paired live photo titles mismatch: %q vs %q", p2Static.Title, p2Live.Title)
	}
	// 同源身份后缀一致（img-02-<hash> 与 live-02-<hash>）
	if strings.TrimPrefix(p2Static.ID, "img-") != strings.TrimPrefix(p2Live.ID, "live-") {
		t.Fatalf("paired live photo IDs lost common origin: %q vs %q", p2Static.ID, p2Live.ID)
	}
	if p2Live.DurationSeconds != 2.3 || !p2Live.ProgressiveStreams[0].HasAudio {
		t.Fatalf("p2 live audio/duration mismatch: dur=%v hasAudio=%v", p2Live.DurationSeconds, p2Live.ProgressiveStreams[0].HasAudio)
	}

	// #3 无声实况
	p3Live := info.MediaItems[4]
	if p3Live.DurationSeconds != 1.95 || p3Live.ProgressiveStreams[0].HasAudio {
		t.Fatalf("p3 live expected 1.95s silent, got dur=%v hasAudio=%v", p3Live.DurationSeconds, p3Live.ProgressiveStreams[0].HasAudio)
	}

	// #4 回退标准图不得冒充原图
	p4 := info.MediaItems[5]
	if p4.ProgressiveStreams[0].QualityLabel != "标准图" || p4.ProgressiveStreams[0].Width != 1080 {
		t.Fatalf("p4 fallback mislabeled: %+v", p4.ProgressiveStreams[0])
	}

	// 验证 ArticleWork：零 token 泄露、话题清洗、@提及、HEIC 自动选用兼容 JPEG 插图
	if info.Article == nil || !info.Article.Complete {
		t.Fatalf("expected complete ArticleWork, got %+v", info.Article)
	}
	if strings.Contains(info.Article.SourceURL, "xsec_token") || info.Article.SourceURL != "https://www.xiaohongshu.com/explore/6b03ef05000000002303e39a" {
		t.Fatalf("Article.SourceURL invalid or leaked token: %q", info.Article.SourceURL)
	}
	if strings.Contains(info.Article.HTML, "[话题]") || !strings.Contains(info.Article.HTML, "#实况测试") || !strings.Contains(info.Article.HTML, "@好友A") {
		t.Fatalf("Article HTML missing cleaned tag/mention: %s", info.Article.HTML)
	}
	if len(info.Article.Images) != 4 || !strings.Contains(info.Article.Images[1].URL, "ci.xiaohongshu.com") {
		t.Fatalf("Article Images should map HEIC to compatible JPEG: %+v", info.Article.Images)
	}
}

func TestExtractVideoMultiQualityDRMAndUntitledFallback(t *testing.T) {
	mp4Bytes := makeMinimalMP4Bytes()

	t.Run("多规格保留H264与H265差异并支持originVideoKey", func(t *testing.T) {
		htmlBody := []byte(`<script>window.__INITIAL_STATE__={
			"noteData":{"data":{"noteData":{
				"noteId":"6a255d48000000003503a29e",
				"type":"video",
				"title":"",
				"desc":"这是一段很长的无标题视频正文第一自然段，用于验证自动生成的回退标题会被合理截断而不会占据多行位置。\n\n第二段详细内容。",
				"time":1780833608000,
				"user":{"userId":"u1","nickName":"作者甲"},
				"imageList":[{"fileId":"spectrum/cover1","width":1920,"height":1080,"url":"http://sns-webpic-qc.xhscdn.com/c1.jpg"}],
				"video":{
					"capa":{"duration":52},
					"consumer":{"originVideoKey":"spectrum/orig_key_1"},
					"mediaV2":"{\"video\":{\"width\":1920,\"height\":1080,\"duration\":53,\"hdr_type\":2,\"drm_type\":0}}",
					"media":{
						"video":{"duration":53,"hdrType":2,"drmType":0},
						"stream":{
							"h264":[{
								"streamType":259,"width":1280,"height":720,"fps":24,"duration":52960,"size":638980,
								"avgBitrate":96522,"videoCodec":"h264","audioCodec":"aac","audioChannels":2,
								"masterUrl":"http://sns-video-v6.xhscdn.com/v259.mp4?sign=a",
								"backupUrls":["http://sns-bak-v1.xhscdn.com/v259.mp4"]
							}],
							"h265":[{
								"streamType":309,"width":1280,"height":720,"fps":24,"duration":52960,"size":928659,
								"avgBitrate":140280,"videoCodec":"hevc","audioCodec":"aac","audioChannels":2,
								"masterUrl":"http://sns-video-v6.xhscdn.com/v309.mp4?sign=b"
							}]
						}
					}
				}
			}}}
		}</script>`)

		ext := New()
		ext.fetch = func(_ context.Context, _ target) (pageResponse, error) {
			return pageResponse{finalURL: "https://www.xiaohongshu.com/discovery/item/6a255d48000000003503a29e", status: 200, body: htmlBody}, nil
		}
		ext.probe = func(_ context.Context, rawURL string, _ int) (prefixProbe, error) {
			if rawURL == "https://sns-video-bd.xhscdn.com/spectrum/orig_key_1" {
				return prefixProbe{data: mp4Bytes, total: 7352235, ranged: true, contentType: "application/octet-stream"}, nil
			}
			return prefixProbe{}, extractor.ErrUnsupportedMedia
		}

		info, err := ext.Extract(context.Background(), "https://xhslink.com/o/8bEsbYC7apd", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("Extract video failed: %v", err)
		}
		if len([]rune(info.Title)) > maxFallbackLen+1 {
			t.Fatalf("untitled fallback title too long (%d runes): %q", len([]rune(info.Title)), info.Title)
		}
		if len(info.MediaItems) != 1 {
			t.Fatalf("expected 1 video item, got %d", len(info.MediaItems))
		}
		streams := info.MediaItems[0].ProgressiveStreams
		if len(streams) != 3 {
			t.Fatalf("expected 3 distinct variants (origin + h265 + h264), got %d: %+v", len(streams), streams)
		}
		if streams[0].StreamKey != "vid:origin" || streams[0].Width != 1920 || streams[0].Height != 1080 || streams[0].DynamicRange != "HDR" {
			t.Fatalf("expected origin 1080P HDR first, got %+v", streams[0])
		}
		if len(streams[0].BackupURLs) != 1 || !strings.Contains(streams[0].BackupURLs[0], "sns-video-hw.xhscdn.com") {
			t.Fatalf("expected sns-video-hw backup CDN, got %v", streams[0].BackupURLs)
		}
		if strings.Contains(strings.ToLower(streams[0].QualityLabel), "atmos") {
			t.Fatalf("must not fabricate Dolby Atmos label from JSON alone: %q", streams[0].QualityLabel)
		}
	})

	t.Run("DRM受保护视频拒绝直链下载", func(t *testing.T) {
		htmlBody := []byte(`<script>window.__INITIAL_STATE__={"noteData":{"data":{"noteData":{"noteId":"6a255d48000000003503a29e","type":"video","title":"DRM测试","video":{"media":{"video":{"drmType":1}}}}}}}</script>`)
		ext := New()
		ext.fetch = func(_ context.Context, _ target) (pageResponse, error) {
			return pageResponse{finalURL: "https://www.xiaohongshu.com/discovery/item/6a255d48000000003503a29e", status: 200, body: htmlBody}, nil
		}
		info, err := ext.Extract(context.Background(), "https://xhslink.com/o/8bEsbYC7apd", extractor.ExtractOptions{})
		if err == nil && len(info.MediaItems) > 0 {
			t.Fatalf("DRM video must not yield downloadable media items, got %+v", info.MediaItems)
		}
	})

	t.Run("落盘文件魔数校验兼容octet-stream且拦截HTML错误页", func(t *testing.T) {
		dir := t.TempDir()
		mp4Path := filepath.Join(dir, "video.bin")
		if err := os.WriteFile(mp4Path, mp4Bytes, 0o644); err != nil {
			t.Fatal(err)
		}
		ext, err := validateDownloadedFile(context.Background(), mp4Path, extractor.DownloadProgressive, "mp4")
		if err != nil || ext != "mp4" {
			t.Fatalf("expected valid mp4, got ext=%q err=%v", ext, err)
		}

		badImg := filepath.Join(dir, "err.html")
		if err := os.WriteFile(badImg, []byte("<html><body>403 Forbidden</body></html>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := validateDownloadedFile(context.Background(), badImg, extractor.DownloadImage, "jpg"); err == nil {
			t.Fatal("must reject HTML error page saved as image")
		}
	})
}

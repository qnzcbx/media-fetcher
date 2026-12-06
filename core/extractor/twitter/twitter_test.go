package twitter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockResp(req *http.Request, status int, ct, body string) *http.Response {
	h := http.Header{}
	if ct != "" {
		h.Set("Content-Type", ct)
	}
	return &http.Response{
		StatusCode:    status,
		Header:        h,
		ContentLength: int64(len(body)),
		Body:          io.NopCloser(strings.NewReader(body)),
		Request:       req,
	}
}

func newNativeTestExtractor(rt rtFunc, probe func(context.Context, string, map[string]string) (downloader.MediaProbe, int64, bool, error)) *Extractor {
	e := &Extractor{
		client:    &http.Client{Transport: rt},
		apiClient: &http.Client{Transport: rt},
		apiOrigin: xDefaultAPIOrigin,
		probe:     probe,
	}
	return e
}

func TestTarget(t *testing.T) {
	valid := []struct {
		raw       string
		wantPost  string
		wantArt   string
		wantKind  string
		wantIdx   int
		wantClean string
	}{
		{"https://x.com/i/status/100", "100", "", "", 0, "https://x.com/i/web/status/100"},
		{"分享 https://twitter.com/name/status/100/video/2?s=20。", "100", "", "video", 2, "https://x.com/i/web/status/100/video/2"},
		{"https://mobile.x.com/name/status/100/photo/3?t=abc", "100", "", "photo", 3, "https://x.com/i/web/status/100/photo/3"},
		{"https://x.com/i/web/status/100", "100", "", "", 0, "https://x.com/i/web/status/100"},
		{"https://x.com/i/article/2013035974616387584", "", "2013035974616387584", "", 0, "https://x.com/i/article/2013035974616387584"},
	}
	for _, tc := range valid {
		got, err := parseTarget(tc.raw)
		if err != nil {
			t.Fatalf("parseTarget(%q) 失败: %v", tc.raw, err)
		}
		if got.post != tc.wantPost || got.articleID != tc.wantArt || got.mediaKind != tc.wantKind || got.index != tc.wantIdx || got.canonical != tc.wantClean {
			t.Fatalf("parseTarget(%q) = %+v", tc.raw, got)
		}
	}
	for _, raw := range []string{
		"https://x.com.example.org/i/status/100",
		"https://x.com:99/i/status/100",
		"https://name@x.com/i/status/100",
		"https://x.com/i/status/100/video/0",
		"https://x.com/i/status/100/photo/0",
		"https://x.com/i/status/100%2fvideo/2",
		"https://x.com/home",
		"https://x.com/search?q=test",
	} {
		if _, err := parseTarget(raw); err == nil {
			t.Fatalf("应拒绝非法链接: %q", raw)
		}
	}
}

func TestUnsupportedBroadcast(t *testing.T) {
	if err := classify("ERROR: No suitable extractor (TwitterBroadcast) found for URL <redacted-url>"); !errors.Is(err, extractor.ErrUnsupportedMedia) {
		t.Fatal(err)
	}
}

func TestPlaylistIdentityAndProgressiveTracks(t *testing.T) {
	raw, err := os.ReadFile("testdata/playlist.json")
	if err != nil {
		t.Fatal(err)
	}
	e := &Extractor{probe: func(_ context.Context, u string, h map[string]string) (p downloader.MediaProbe, n int64, ranged bool, err error) {
		if h["Cookie"] != "" {
			t.Error("未过滤 Cookie")
		}
		fixture := `{"streams":[{"codec_type":"video","codec_name":"h264"},{"codec_type":"audio","codec_name":"aac"}]}`
		n = 18 << 20
		if strings.Contains(u, "/tweet_video/") {
			fixture = `{"format":{"duration":"1.2"},"streams":[{"codec_type":"video","codec_name":"h264"}]}`
			n = 123
		}
		err = json.Unmarshal([]byte(fixture), &p)
		return p, n, true, err
	}}
	base, _ := parseTarget("https://x.com/i/status/100")
	list, err := e.parse(t.Context(), base, raw)
	if err != nil || len(list.MediaItems) != 2 || len(list.Episodes) != 0 {
		t.Fatalf("预期两个独立条目: %v", err)
	}
	var keys []string
	for i, item := range list.MediaItems {
		if item.PostID != "100" || item.Index != i+1 || len(item.ProgressiveStreams) != 1 || (item.Type == extractor.MediaTypeAnimated) != (i == 1) {
			t.Fatalf("直连 MP4 模型错误: %+v", item)
		}
		f := item.ProgressiveStreams[0]
		keys = append(keys, f.StreamKey)
		if f.HasAudio != (i == 0) || f.Animated != (i == 1) || f.Size != []int64{18 << 20, 123}[i] || f.ChunkSize != []int64{10 << 20, 0}[i] {
			t.Fatal("探测结果未用于下载策略")
		}
	}
	if keys[0] == keys[1] || strings.Contains(keys[0], "fixture=one") {
		t.Fatal("媒体身份须区分条目且不包含签名")
	}
	base.index = 2
	if _, err := e.parse(t.Context(), base, raw); err == nil {
		t.Fatal("指定序号不得回退到列表")
	}
	var post entry
	if err := json.Unmarshal(raw, &post); err != nil {
		t.Fatal(err)
	}
	post.Entries[1].Duration = 0
	second, err := json.Marshal(post.Entries[1])
	if err != nil {
		t.Fatal(err)
	}
	indexed, err := e.parse(t.Context(), base, second)
	if err != nil || len(indexed.MediaItems) != 1 || indexed.MediaItems[0].ID != "201" ||
		indexed.MediaItems[0].Index != 2 || indexed.MediaItems[0].DurationSeconds != 1.2 {
		t.Fatalf("指定媒体序号未保留: %+v, %v", indexed, err)
	}
	if MediaClient(http.DefaultClient).Jar != nil {
		t.Fatal("CDN 客户端不得使用 CookieJar")
	}
}

func TestPlaylistSurvivesOneFailedProbe(t *testing.T) {
	raw, err := os.ReadFile("testdata/playlist.json")
	if err != nil {
		t.Fatal(err)
	}
	e := &Extractor{probe: func(_ context.Context, u string, _ map[string]string) (p downloader.MediaProbe, n int64, ranged bool, err error) {
		if strings.Contains(u, "/200/") {
			return p, 0, false, errors.New("探测失败")
		}
		err = json.Unmarshal([]byte(`{"streams":[{"codec_type":"video","codec_name":"h264"}]}`), &p)
		return p, 123, false, err
	}}
	base, _ := parseTarget("https://x.com/i/status/100")
	list, err := e.parse(t.Context(), base, raw)
	if err != nil || len(list.MediaItems) != 1 || list.UnavailableMedia != 1 || list.MediaItems[0].Index != 2 {
		t.Fatalf("探测失败影响了其他媒体: %+v, %v", list, err)
	}
}

func TestNativePhotosMixedAndIndexTargeting(t *testing.T) {
	tweetJSON := `{
		"data": {
			"tweetResult": {
				"result": {
					"__typename": "Tweet",
					"rest_id": "1577855540407197696",
					"core": {
						"user_results": {
							"result": {
								"core": {"name": "Oshtru", "screen_name": "oshtru"}
							}
						}
					},
					"legacy": {
						"created_at": "Wed Oct 05 22:00:00 +0000 2022",
						"full_text": "Art &amp; animation https://t.co/mediaShort",
						"extended_entities": {
							"media": [
								{
									"id_str": "1577855444345053185",
									"type": "photo",
									"url": "https://t.co/mediaShort",
									"media_url_https": "https://pbs.twimg.com/media/FeWrKrMaYAELAxK.jpg",
									"original_info": {"width": 1536, "height": 1920}
								},
								{
									"id_str": "1577855447914409984",
									"type": "video",
									"url": "https://t.co/mediaShort",
									"media_url_https": "https://pbs.twimg.com/ext_tw_video_thumb/1577855447914409984/pu/img/thumb.jpg",
									"original_info": {"width": 720, "height": 900},
									"video_info": {
										"duration_millis": 30030,
										"variants": [
											{"content_type": "application/x-mpegURL", "url": "https://video.twimg.com/ext_tw_video/1577855447914409984/pu/pl/test.m3u8"},
											{"bitrate": 632000, "content_type": "video/mp4", "url": "https://video.twimg.com/ext_tw_video/1577855447914409984/pu/vid/320x400/a.mp4?tag=12"},
											{"bitrate": 2176000, "content_type": "video/mp4", "url": "https://video.twimg.com/ext_tw_video/1577855447914409984/pu/vid/720x900/b.mp4?tag=12"}
										]
									}
								}
							]
						}
					}
				}
			}
		}
	}`

	rt := func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == xGuestActivatePath:
			return mockResp(req, http.StatusOK, "application/json", `{"guest_token":"tok123"}`), nil
		case req.URL.Path == xGraphQLTweetPath:
			return mockResp(req, http.StatusOK, "application/json", tweetJSON), nil
		case req.Method == http.MethodHead && req.URL.Host == "pbs.twimg.com":
			h := http.Header{"Content-Type": []string{"image/jpeg"}}
			return &http.Response{StatusCode: http.StatusOK, Header: h, ContentLength: 245000, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		default:
			return mockResp(req, http.StatusNotFound, "text/plain", "not found"), nil
		}
	}
	probe := func(_ context.Context, raw string, _ map[string]string) (downloader.MediaProbe, int64, bool, error) {
		var p downloader.MediaProbe
		if strings.Contains(raw, "720x900") {
			_ = json.Unmarshal([]byte(`{"format":{"duration":"30.03"},"streams":[{"codec_type":"video","codec_name":"h264","width":720,"height":900,"r_frame_rate":"30/1"},{"codec_type":"audio","codec_name":"aac"}]}`), &p)
			return p, 8200000, true, nil
		}
		_ = json.Unmarshal([]byte(`{"format":{"duration":"30.03"},"streams":[{"codec_type":"video","codec_name":"h264","width":320,"height":400,"r_frame_rate":"30/1"},{"codec_type":"audio","codec_name":"aac"}]}`), &p)
		return p, 2400000, true, nil
	}

	e := newNativeTestExtractor(rt, probe)
	info, err := e.Extract(t.Context(), "https://x.com/oshtru/status/1577855540407197696", extractor.ExtractOptions{})
	if err != nil {
		t.Fatalf("Extract 失败: %v", err)
	}
	if len(info.MediaItems) != 2 {
		t.Fatalf("混合媒体应输出 2 项，实际 %d", len(info.MediaItems))
	}
	// 第一项：原图 photo
	imgItem := info.MediaItems[0]
	if imgItem.Type != extractor.MediaTypeImage || imgItem.Index != 1 || imgItem.ID != "1577855444345053185" {
		t.Fatalf("图片项元数据异常: %+v", imgItem)
	}
	if !strings.Contains(imgItem.ProgressiveStreams[0].URL, "name=orig") || !strings.Contains(imgItem.CoverURL, "name=medium") {
		t.Fatalf("原图与预览图区分异常: url=%q cover=%q", imgItem.ProgressiveStreams[0].URL, imgItem.CoverURL)
	}
	// 第二项：双档直连 MP4 视频（按分辨率降序，与 yt-dlp StreamKey 一致）
	vidItem := info.MediaItems[1]
	if vidItem.Type != extractor.MediaTypeVideo || vidItem.Index != 2 || len(vidItem.ProgressiveStreams) != 2 {
		t.Fatalf("视频项元数据异常: %+v", vidItem)
	}
	if vidItem.ProgressiveStreams[0].Width != 720 || vidItem.ProgressiveStreams[0].StreamKey != "1577855540407197696:1577855447914409984:http-2176:/ext_tw_video/1577855447914409984/pu/vid/720x900/b.mp4" {
		t.Fatalf("视频档位与 StreamKey 异常: %+v", vidItem.ProgressiveStreams[0])
	}
	// 同时产出完整正文归档（已反转义 &amp; 且去除媒体 t.co 占位符）
	if info.Article == nil || !info.Article.Complete || strings.Contains(info.Article.HTML, "t.co/mediaShort") || !strings.Contains(info.Article.HTML, "Art &amp; animation") {
		t.Fatalf("正文归档异常: %+v", info.Article)
	}

	// 显式 /video/2 精准定位上游序号 2，不与序号 1 混淆。
	vidOnly, err := e.Extract(t.Context(), "https://x.com/oshtru/status/1577855540407197696/video/2", extractor.ExtractOptions{})
	if err != nil || len(vidOnly.MediaItems) != 1 || vidOnly.MediaItems[0].ID != "1577855447914409984" || vidOnly.MediaItems[0].Index != 2 {
		t.Fatalf("/video/2 定位失败: %+v, %v", vidOnly, err)
	}
	// 显式 /photo/2 指向视频槽位必须拒绝。
	if _, err := e.Extract(t.Context(), "https://x.com/oshtru/status/1577855540407197696/photo/2", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrUnsupportedMedia) {
		t.Fatalf("/photo/2 指向视频应返回 ErrUnsupportedMedia，实际 %v", err)
	}
}

func TestNativeLongTweetAndXArticle(t *testing.T) {
	t.Run("长推文优先使用完整 note_tweet 正文而非截断 legacy", func(t *testing.T) {
		longBody := strings.Repeat("这是一段完整的长推文内容，包含重要技术细节与外部参考。", 15) + " https://t.co/ext1"
		payload := map[string]any{
			"data": map[string]any{
				"tweetResult": map[string]any{
					"result": map[string]any{
						"__typename": "Tweet",
						"rest_id":    "1629193457112686592",
						"core": map[string]any{
							"user_results": map[string]any{
								"result": map[string]any{
									"core": map[string]any{"name": "Tester", "screen_name": "tester"},
								},
							},
						},
						"legacy": map[string]any{
							"created_at": "Fri Feb 24 18:56:03 +0000 2023",
							"full_text":  "截断的短文本预览...",
						},
						"note_tweet": map[string]any{
							"note_tweet_results": map[string]any{
								"result": map[string]any{
									"id":   "nt-1",
									"text": longBody,
									"entity_set": map[string]any{
										"urls": []map[string]any{{
											"url":          "https://t.co/ext1",
											"expanded_url": "https://example.com/report",
											"display_url":  "example.com/report",
										}},
									},
								},
							},
						},
					},
				},
			},
		}
		raw, _ := json.Marshal(payload)
		e := newNativeTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == xGuestActivatePath {
				return mockResp(req, http.StatusOK, "application/json", `{"guest_token":"tok"}`), nil
			}
			return mockResp(req, http.StatusOK, "application/json", string(raw)), nil
		}, nil)
		info, err := e.Extract(t.Context(), "https://x.com/tester/status/1629193457112686592", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("长推文解析失败: %v", err)
		}
		if info.Type != extractor.MediaTypeDocument || info.Article == nil || info.Article.Kind != "long_post" || !info.Article.Complete || info.Article.WordCount < 100 || len(info.Article.Paragraphs) == 0 {
			t.Fatalf("长推文类型/字数/预览异常: %+v", info)
		}
		if strings.Contains(info.Article.HTML, "截断的短文本预览") || !strings.Contains(info.Article.HTML, `href="https://example.com/report"`) {
			t.Fatalf("未采用完整 note_tweet 正文或未展开链接: %s", info.Article.HTML)
		}
	})

	t.Run("X Article 富文本块、UTF-16 样式、封面与正文插图分离、XSS 转义", func(t *testing.T) {
		artPayload := `{
			"data": {
				"tweetResult": {
					"result": {
						"__typename": "Tweet",
						"rest_id": "2012552153479389277",
						"core": {"user_results": {"result": {"core": {"name": "i²cjak", "screen_name": "i2cjak"}}}},
						"legacy": {"created_at": "Sat Jan 17 15:46:39 +0000 2026", "full_text": "https://t.co/artLink"},
						"article": {
							"article_results": {
								"result": {
									"rest_id": "2012545015642284033",
									"title": "A Review of Upcoming KiCad V10 Features",
									"metadata": {"first_published_at_secs": 1768664799},
									"lifecycle_state": {"modified_at_secs": 1768751199},
									"cover_media": {
										"media_id": "2012545000000000001",
										"media_info": {"original_img_url": "https://pbs.twimg.com/media/CoverImg.jpg", "original_img_width": 1280, "original_img_height": 512}
									},
									"media_entities": [
										{
											"media_id": "2012548095284756480",
											"media_info": {"original_img_url": "https://pbs.twimg.com/media/BodyImg1.png", "original_img_width": 940, "original_img_height": 705}
										}
									],
									"content_state": {
										"blocks": [
											{"key": "h1", "type": "header-one", "text": "Overview", "inlineStyleRanges": [], "entityRanges": []},
											{"key": "p1", "type": "unstyled", "text": "🚀 Bold <script>alert(1)</script> link", "inlineStyleRanges": [{"offset": 3, "length": 4, "style": "Bold"}], "entityRanges": [{"key": 2, "offset": 34, "length": 4}]},
											{"key": "l1", "type": "unordered-list-item", "text": "First item", "inlineStyleRanges": [], "entityRanges": []},
											{"key": "l2", "type": "unordered-list-item", "text": "Second item", "inlineStyleRanges": [], "entityRanges": []},
											{"key": "m1", "type": "atomic", "text": " ", "inlineStyleRanges": [], "entityRanges": [{"key": 0, "offset": 0, "length": 1}]},
											{"key": "d1", "type": "atomic", "text": " ", "inlineStyleRanges": [], "entityRanges": [{"key": 1, "offset": 0, "length": 1}]},
											{"key": "c1", "type": "code-block", "text": "fmt.Println(\"hi\")", "inlineStyleRanges": [], "entityRanges": []}
										],
										"entityMap": [
											{"key": "0", "value": {"type": "MEDIA", "data": {"caption": "Schematic view", "mediaItems": [{"mediaId": "2012548095284756480"}]}}},
											{"key": "1", "value": {"type": "DIVIDER", "data": {}}},
											{"key": "2", "value": {"type": "LINK", "data": {"url": "https://kicad.org"}}}
										]
									}
								}
							}
						}
					}
				}
			}
		}`
		e := newNativeTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == xGuestActivatePath {
				return mockResp(req, http.StatusOK, "application/json", `{"guest_token":"tok"}`), nil
			}
			return mockResp(req, http.StatusOK, "application/json", artPayload), nil
		}, nil)
		info, err := e.Extract(t.Context(), "https://x.com/i2cjak/status/2012552153479389277", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("X Article 解析失败: %v", err)
		}
		art := info.Article
		if art == nil || art.Kind != "article" || art.ID != "2012545015642284033" || !art.Complete || art.WordCount == 0 || len(art.Paragraphs) == 0 {
			t.Fatalf("Article 元数据/预览异常: %+v", art)
		}
		if !strings.Contains(art.CoverURL, "CoverImg") || len(art.Images) != 1 || !strings.Contains(art.Images[0].URL, "BodyImg1") {
			t.Fatalf("封面与正文图片应分离: cover=%q images=%+v", art.CoverURL, art.Images)
		}
		for _, want := range []string{
			"<h2>Overview</h2>",
			"<strong>Bold</strong>",
			"&lt;script&gt;alert(1)&lt;/script&gt;",
			`<a href="https://kicad.org">link</a>`,
			"<ul>\n<li>First item</li>\n<li>Second item</li>\n</ul>",
			`<img data-image="1" alt="Schematic view">`,
			"<figcaption>Schematic view</figcaption>",
			"<hr>",
			"<pre><code>",
		} {
			if !strings.Contains(art.HTML, want) {
				t.Fatalf("Article HTML 缺少 %q:\n%s", want, art.HTML)
			}
		}
		if strings.Contains(art.HTML, "<script>") {
			t.Fatalf("未转义危险标签: %s", art.HTML)
		}
	})
}

func TestNativeErrorsAndAnimatedGIF(t *testing.T) {
	t.Run("文章直链返回明确指引而非盲猜为帖子 ID", func(t *testing.T) {
		e := newNativeTestExtractor(nil, nil)
		if _, err := e.Extract(t.Context(), "https://x.com/i/article/2013035974616387584", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrAPIDenied) {
			t.Fatalf("文章直链应返回 ErrAPIDenied，实际 %v", err)
		}
	})

	t.Run("不存在的帖子返回 ErrResourceExpired 且不绕行", func(t *testing.T) {
		e := newNativeTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == xGuestActivatePath {
				return mockResp(req, http.StatusOK, "application/json", `{"guest_token":"tok"}`), nil
			}
			return mockResp(req, http.StatusOK, "application/json", `{"data":{"tweetResult":{}}}`), nil
		}, nil)
		if _, err := e.Extract(t.Context(), "https://x.com/i/status/1234567890123456789", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrResourceExpired) {
			t.Fatalf("空 tweetResult 应返回 ErrResourceExpired，实际 %v", err)
		}
	})

	t.Run("受保护帖子与 429 限频返回 ErrAPIDenied", func(t *testing.T) {
		e := newNativeTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == xGuestActivatePath {
				return mockResp(req, http.StatusOK, "application/json", `{"guest_token":"tok"}`), nil
			}
			return mockResp(req, http.StatusOK, "application/json", `{"data":{"tweetResult":{"result":{"__typename":"TweetUnavailable","reason":"Protected"}}}}`), nil
		}, nil)
		if _, err := e.Extract(t.Context(), "https://x.com/i/status/100", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrAPIDenied) {
			t.Fatalf("受保护帖子应返回 ErrAPIDenied，实际 %v", err)
		}
	})

	t.Run("无声普通视频不会被误判为 GIF，仅 platform animated_gif 标记 Animated", func(t *testing.T) {
		payload := `{
			"data":{"tweetResult":{"result":{
				"__typename":"Tweet","rest_id":"200",
				"core":{"user_results":{"result":{"core":{"name":"U","screen_name":"u"}}}},
				"legacy":{
					"full_text":"clips",
					"extended_entities":{"media":[
						{"id_str":"201","type":"video","media_url_https":"https://pbs.twimg.com/ext_tw_video_thumb/201/pu/img/a.jpg","video_info":{"duration_millis":5000,"variants":[{"bitrate":800000,"content_type":"video/mp4","url":"https://video.twimg.com/ext_tw_video/201/pu/vid/480x480/a.mp4"}]}},
						{"id_str":"202","type":"animated_gif","media_url_https":"https://pbs.twimg.com/tweet_video_thumb/b.jpg","video_info":{"variants":[{"bitrate":0,"content_type":"video/mp4","url":"https://video.twimg.com/tweet_video/b.mp4"}]}}
					]}
				}
			}}}
		}`
		e := newNativeTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == xGuestActivatePath {
				return mockResp(req, http.StatusOK, "application/json", `{"guest_token":"tok"}`), nil
			}
			return mockResp(req, http.StatusOK, "application/json", payload), nil
		}, func(_ context.Context, _ string, _ map[string]string) (downloader.MediaProbe, int64, bool, error) {
			var p downloader.MediaProbe
			_ = json.Unmarshal([]byte(`{"format":{"duration":"2.0"},"streams":[{"codec_type":"video","codec_name":"h264","width":480,"height":480,"r_frame_rate":"30/1"}]}`), &p)
			return p, 50000, true, nil
		})
		info, err := e.Extract(t.Context(), "https://x.com/u/status/200", extractor.ExtractOptions{})
		if err != nil || len(info.MediaItems) != 2 {
			t.Fatalf("解析失败: %+v, %v", info, err)
		}
		if info.MediaItems[0].Type != extractor.MediaTypeVideo || info.MediaItems[0].ProgressiveStreams[0].Animated {
			t.Fatalf("无声普通视频不应误判为 GIF: %+v", info.MediaItems[0])
		}
		if info.MediaItems[1].Type != extractor.MediaTypeAnimated || !info.MediaItems[1].ProgressiveStreams[0].Animated {
			t.Fatalf("animated_gif 应保留 Animated 语义: %+v", info.MediaItems[1])
		}
	})
}

func TestValidateImageFile(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pngFile := filepath.Join(dir, "ok.png")
	if err := os.WriteFile(pngFile, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateImageFile(t.Context(), pngFile, extractor.VideoStream{Container: "png", Size: int64(buf.Len())}); err != nil {
		t.Fatalf("有效 PNG 校验失败: %v", err)
	}
	if err := ValidateImageFile(t.Context(), pngFile, extractor.VideoStream{Container: "jpg", Size: int64(buf.Len())}); !errors.Is(err, extractor.ErrUnsupportedMedia) {
		t.Fatalf("格式不匹配应返回 ErrUnsupportedMedia，实际 %v", err)
	}
	badFile := filepath.Join(dir, "bad.jpg")
	if err := os.WriteFile(badFile, []byte("<html>403</html>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateImageFile(t.Context(), badFile, extractor.VideoStream{Container: "jpg"}); !errors.Is(err, extractor.ErrUnsupportedMedia) {
		t.Fatalf("HTML 冒充图片应被拒绝，实际 %v", err)
	}
}

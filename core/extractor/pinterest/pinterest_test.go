package pinterest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockResp(req *http.Request, status int, hdrs map[string]string, body string) *http.Response {
	h := http.Header{}
	for k, v := range hdrs {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode:    status,
		Header:        h,
		ContentLength: int64(len(body)),
		Body:          io.NopCloser(strings.NewReader(body)),
		Request:       req,
	}
}

func mockHeadResp(req *http.Request, status int, ct string, size int64) *http.Response {
	h := http.Header{}
	if ct != "" {
		h.Set("Content-Type", ct)
	}
	return &http.Response{
		StatusCode:    status,
		Header:        h,
		ContentLength: size,
		Body:          io.NopCloser(strings.NewReader("")),
		Request:       req,
	}
}

func newTestExtractor(rt rtFunc) *Extractor {
	e := New()
	e.apiClient.Transport = rt
	e.shortClient.Transport = rt
	e.mediaClient.Transport = rt
	return e
}

func TestParseURLAndCleanSource(t *testing.T) {
	valid := []struct {
		raw       string
		wantID    string
		wantShort string
		wantClean string
	}{
		{"https://pin.it/JiNmL8uct", "", "JiNmL8uct", "https://pin.it/JiNmL8uct"},
		{"https://pin.it/JiNmL8uct/?utm_source=share#frag", "", "JiNmL8uct", "https://pin.it/JiNmL8uct"},
		{"https://www.pinterest.com/pin/1107041152206328981/", "1107041152206328981", "", "https://www.pinterest.com/pin/1107041152206328981/"},
		{"https://www.pinterest.com/pin/1107041152206328981/sent/?invite_code=abc&sender=123", "1107041152206328981", "", "https://www.pinterest.com/pin/1107041152206328981/"},
		{"https://jp.pinterest.com/pin/858146904010573850/", "858146904010573850", "", "https://www.pinterest.com/pin/858146904010573850/"},
		{"https://www.pinterest.co.uk/pin/664281013778109217", "664281013778109217", "", "https://www.pinterest.com/pin/664281013778109217/"},
		{"https://pinterest.com/pin/dive-into-serenity-video--2885187256207927/", "2885187256207927", "", "https://www.pinterest.com/pin/2885187256207927/"},
	}
	for _, tc := range valid {
		got, err := ParseURL(tc.raw)
		if err != nil {
			t.Fatalf("ParseURL(%q) 失败: %v", tc.raw, err)
		}
		if got.PinID != tc.wantID || got.ShortCode != tc.wantShort || got.Canonical != tc.wantClean {
			t.Fatalf("ParseURL(%q) = %+v，期望 id=%q short=%q clean=%q", tc.raw, got, tc.wantID, tc.wantShort, tc.wantClean)
		}
		if CleanSource(tc.raw) != tc.wantClean {
			t.Fatalf("CleanSource(%q) = %q，期望 %q", tc.raw, CleanSource(tc.raw), tc.wantClean)
		}
	}

	invalid := []string{
		"https://www.pinterest.com/",
		"https://www.pinterest.com/search/pins/?q=cats",
		"https://www.pinterest.com/someuser/",
		"https://www.pinterest.com/someuser/some-board/",
		"https://www.pinterest.com/pin/0/",
		"https://www.pinterest.com/pin/not-numeric/",
		"https://www.pinterest.com:8443/pin/1107041152206328981/",
		"https://user:pass@www.pinterest.com/pin/1107041152206328981/",
		"https://evilpinterest.com/pin/1107041152206328981/",
		"https://pinterest.com.evil.org/pin/1107041152206328981/",
		"https://pin.it/",
		"https://pin.it/a/b",
	}
	for _, raw := range invalid {
		if _, err := ParseURL(raw); !errors.Is(err, extractor.ErrInvalidURL) {
			t.Fatalf("应拒绝非法链接 %q，实际 err=%v", raw, err)
		}
	}

	if !ValidSelection("1107041152206328981", "image", "1107041152206328981:image:img-jpg") {
		t.Fatal("合法选择被拒绝")
	}
	if ValidSelection("1107041152206328981", "image", "999:image:img-jpg") {
		t.Fatal("跨 Pin 伪造 StreamKey 未被拒绝")
	}
}

func TestShortLinkRedirectAndSecurity(t *testing.T) {
	t.Run("正常短链308到302解析原图Pin", func(t *testing.T) {
		e := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			switch {
			case req.URL.Host == "api.pinterest.com" && req.URL.Path == "/url_shortener/JiNmL8uct/redirect/":
				return mockResp(req, http.StatusFound, map[string]string{
					"Location": "https://www.pinterest.com/pin/1107041152206328981/sent/?invite_code=xyz&sfo=1",
				}, ""), nil
			case req.URL.Host == "www.pinterest.com" && req.URL.Path == "/resource/PinResource/get/":
				return mockResp(req, http.StatusOK, map[string]string{"Content-Type": "application/json"}, `{
					"resource_response": {
						"data": {
							"id": "1107041152206328981",
							"seo_title": "FLY HIGH",
							"closeup_attribution": {"full_name": "Sairaj"},
							"images": {
								"736x": {"url": "https://i.pinimg.com/736x/b4/58/52/b458520fd5c0bc09b7143b6cb97d70bf.jpg", "width": 735, "height": 1040},
								"orig": {"url": "https://i.pinimg.com/originals/b4/58/52/b458520fd5c0bc09b7143b6cb97d70bf.jpg", "width": 735, "height": 1040}
							}
						}
					}
				}`), nil
			case req.Method == http.MethodHead && strings.Contains(req.URL.Path, "/originals/"):
				return mockHeadResp(req, http.StatusOK, "image/jpeg", 108482), nil
			default:
				return mockResp(req, http.StatusNotFound, nil, ""), nil
			}
		})
		info, err := e.Extract(t.Context(), "https://pin.it/JiNmL8uct", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("Extract 失败: %v", err)
		}
		if info.ID != "1107041152206328981" || info.SourceURL != "https://www.pinterest.com/pin/1107041152206328981/" || info.Author != "Sairaj" {
			t.Fatalf("元数据异常: %+v", info)
		}
		if len(info.MediaItems) != 1 || info.MediaItems[0].Type != extractor.MediaTypeImage {
			t.Fatalf("应返回 1 项图片媒体: %+v", info.MediaItems)
		}
		item := info.MediaItems[0]
		if !strings.Contains(item.CoverURL, "/736x/") {
			t.Fatalf("预览应优先使用 736x 轻量图，实际 %q", item.CoverURL)
		}
		s := item.ProgressiveStreams[0]
		if !strings.Contains(s.URL, "/originals/") || s.Size != 108482 || s.Container != "jpg" || s.Width != 735 || s.Height != 1040 {
			t.Fatalf("原图规格异常: %+v", s)
		}
	})

	t.Run("短链跳转到非Pinterest外部域名必须拒绝", func(t *testing.T) {
		e := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			return mockResp(req, http.StatusFound, map[string]string{"Location": "https://evil.example/pin/123"}, ""), nil
		})
		if _, err := e.Extract(t.Context(), "https://pin.it/EvilHop", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrAPIDenied) {
			t.Fatalf("外部跳转应返回 ErrAPIDenied，实际 %v", err)
		}
	})

	t.Run("失效短链404映射为ErrResourceExpired", func(t *testing.T) {
		e := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			return mockResp(req, http.StatusNotFound, nil, "not found"), nil
		})
		if _, err := e.Extract(t.Context(), "https://pin.it/Expired9", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrResourceExpired) {
			t.Fatalf("失效短链应返回 ErrResourceExpired，实际 %v", err)
		}
	})

	t.Run("短链指向非单Pin画板拒绝", func(t *testing.T) {
		e := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			return mockResp(req, http.StatusFound, map[string]string{"Location": "https://www.pinterest.com/user/my-board/"}, ""), nil
		})
		if _, err := e.Extract(t.Context(), "https://pin.it/Board123", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrUnsupportedMedia) {
			t.Fatalf("非单 Pin 跳转应返回 ErrUnsupportedMedia，实际 %v", err)
		}
	})
}

func TestVideoGIFStoryCarouselAndErrors(t *testing.T) {
	t.Run("多档直连MP4视频排序且不把封面混入图片项", func(t *testing.T) {
		e := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodHead {
				switch {
				case strings.HasSuffix(req.URL.Path, "_t1.mp4"):
					return mockHeadResp(req, http.StatusOK, "video/mp4", 1400000), nil
				case strings.HasSuffix(req.URL.Path, "720p.mp4"):
					return mockHeadResp(req, http.StatusOK, "video/mp4", 4200000), nil
				}
			}
			return mockResp(req, http.StatusOK, map[string]string{"Content-Type": "application/json"}, `{
				"resource_response": {
					"data": {
						"id": "1084663891475263837",
						"title": "Demo Video",
						"images": {"736x": {"url": "https://i.pinimg.com/736x/aa/bb/cc/thumb.jpg", "width": 640, "height": 1137}},
						"story_pin_data": {
							"pages": [{
								"id": "1001",
								"blocks": [
									{"type": "story_pin_paragraph_block"},
									{"type": "story_pin_video_block", "video": {
										"video_list": {
											"V_EXP3": {"width": 640, "height": 1138, "duration": 14900, "url": "https://v1.pinimg.com/videos/mc/expMp4/a/b/c/v_t1.mp4", "thumbnail": "https://i.pinimg.com/videos/thumbnails/originals/a/b/c/t.jpg"},
											"V_EXP7": {"width": 640, "height": 1138, "duration": 14900, "url": "https://v1.pinimg.com/videos/mc/720p/a/b/c/720p.mp4", "thumbnail": "https://i.pinimg.com/videos/thumbnails/originals/a/b/c/t.jpg"},
											"V_HLSV3_MOBILE": {"width": 640, "height": 1138, "duration": 14900, "url": "https://v1.pinimg.com/videos/mc/hls/a/b/c/v.m3u8"}
										}
									}}
								]
							}]
						}
					}
				}
			}`), nil
		})
		info, err := e.Extract(t.Context(), "https://www.pinterest.com/pin/1084663891475263837/", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("视频解析失败: %v", err)
		}
		if len(info.MediaItems) != 1 || info.MediaItems[0].Type != extractor.MediaTypeVideo {
			t.Fatalf("应仅输出 1 项视频（不混入封面图片）: %+v", info.MediaItems)
		}
		streams := info.MediaItems[0].ProgressiveStreams
		if len(streams) != 2 || streams[0].Size != 4200000 || streams[1].Size != 1400000 {
			t.Fatalf("视频档位应过滤 m3u8 并按真实大小降序: %+v", streams)
		}
		if streams[0].QualityLabel == streams[1].QualityLabel {
			t.Fatalf("同分辨率不同码率档位应区分展示标签: %q vs %q", streams[0].QualityLabel, streams[1].QualityLabel)
		}
	})

	t.Run("仅提供HLS播放列表的视频清晰报不支持", func(t *testing.T) {
		e := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			return mockResp(req, http.StatusOK, map[string]string{"Content-Type": "application/json"}, `{
				"resource_response": {
					"data": {
						"id": "63824519713049795",
						"title": "HLS Only",
						"videos": {"video_list": {"V_HLSV3_MOBILE": {"width": 720, "height": 1280, "url": "https://v1.pinimg.com/videos/iht/hls/a/b/c/x.m3u8"}}}
					}
				}
			}`), nil
		})
		if _, err := e.Extract(t.Context(), "https://www.pinterest.com/pin/63824519713049795/", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrUnsupportedMedia) {
			t.Fatalf("仅 HLS 视频应返回 ErrUnsupportedMedia，实际 %v", err)
		}
	})

	t.Run("真实GIF与多图StoryPin保序及Carousel回退", func(t *testing.T) {
		// 1. GIF Pin
		gifExt := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodHead {
				return mockHeadResp(req, http.StatusOK, "image/gif", 320000), nil
			}
			return mockResp(req, http.StatusOK, map[string]string{"Content-Type": "application/json"}, `{
				"resource_response": {"data": {"id": "777", "title": "Pixel GIF", "images": {
					"236x": {"url": "https://i.pinimg.com/236x/1b/b9/08/a.jpg", "width": 236, "height": 236},
					"orig": {"url": "https://i.pinimg.com/originals/1b/b9/08/a.gif", "width": 400, "height": 400}
				}}}
			}`), nil
		})
		gifInfo, err := gifExt.Extract(t.Context(), "https://www.pinterest.com/pin/777/", extractor.ExtractOptions{})
		if err != nil || len(gifInfo.MediaItems) != 1 || gifInfo.MediaItems[0].Type != extractor.MediaTypeAnimated || gifInfo.MediaItems[0].ProgressiveStreams[0].Container != "gif" {
			t.Fatalf("GIF Pin 解析异常: %+v %v", gifInfo, err)
		}

		// 2. Carousel Pin: slot1 originals 存在(200), slot2 originals 404 回退 736x
		carExt := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodHead {
				if strings.Contains(req.URL.Path, "/originals/s2.jpg") {
					return mockHeadResp(req, http.StatusNotFound, "", 0), nil
				}
				return mockHeadResp(req, http.StatusOK, "image/jpeg", 90000), nil
			}
			return mockResp(req, http.StatusOK, map[string]string{"Content-Type": "application/json"}, `{
				"resource_response": {"data": {"id": "888", "title": "Carousel", "carousel_data": {"carousel_slots": [
					{"id": "10", "images": {"736x": {"url": "https://i.pinimg.com/736x/s1.jpg", "width": 736, "height": 900}}},
					{"id": "20", "images": {"736x": {"url": "https://i.pinimg.com/736x/s2.jpg", "width": 736, "height": 900}}}
				]}}}
			}`), nil
		})
		carInfo, err := carExt.Extract(t.Context(), "https://www.pinterest.com/pin/888/", extractor.ExtractOptions{})
		if err != nil || len(carInfo.MediaItems) != 2 {
			t.Fatalf("Carousel 解析异常: %+v %v", carInfo, err)
		}
		if !strings.Contains(carInfo.MediaItems[0].ProgressiveStreams[0].URL, "/originals/s1.jpg") {
			t.Fatalf("slot1 实测可用时应升级 originals: %+v", carInfo.MediaItems[0])
		}
		if !strings.Contains(carInfo.MediaItems[1].ProgressiveStreams[0].URL, "/736x/s2.jpg") {
			t.Fatalf("slot2 originals 404 时应回退 736x: %+v", carInfo.MediaItems[1])
		}
	})

	t.Run("错误响应404/403/429与取消分类", func(t *testing.T) {
		e404 := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			return mockResp(req, http.StatusNotFound, nil, `{"resource_response":{"error":{"http_status":404,"code":50,"message":"Pin not found."}}}`), nil
		})
		if _, err := e404.Extract(t.Context(), "https://www.pinterest.com/pin/999/", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrResourceExpired) {
			t.Fatalf("404 应返回 ErrResourceExpired，实际 %v", err)
		}

		e403 := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			return mockResp(req, http.StatusForbidden, nil, `{"resource_response":{"error":{"http_status":403,"message":"Private"}}}`), nil
		})
		if _, err := e403.Extract(t.Context(), "https://www.pinterest.com/pin/999/", extractor.ExtractOptions{}); !errors.Is(err, extractor.ErrAPIDenied) {
			t.Fatalf("403 应返回 ErrAPIDenied，实际 %v", err)
		}

		e429 := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			return mockResp(req, http.StatusTooManyRequests, map[string]string{"Retry-After": "12"}, ""), nil
		})
		_, err := e429.Extract(t.Context(), "https://www.pinterest.com/pin/999/", extractor.ExtractOptions{})
		var rl *extractor.RateLimitError
		if !errors.As(err, &rl) || rl.RetryAfter != 12*time.Second {
			t.Fatalf("429 应返回 12s RateLimitError，实际 %v", err)
		}

		cctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := e404.Extract(cctx, "https://www.pinterest.com/pin/999/", extractor.ExtractOptions{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("取消应返回 context.Canceled，实际 %v", err)
		}
	})
}

func TestValidateFile(t *testing.T) {
	dir := t.TempDir()

	// 1. 合法 PNG 通过校验；若声明为 jpg 则拒绝。
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 200, G: 30, B: 30, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngPath := filepath.Join(dir, "sample.png")
	if err := os.WriteFile(pngPath, pngBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateFile(t.Context(), pngPath, extractor.VideoStream{Container: "png", Size: int64(pngBuf.Len())}); err != nil {
		t.Fatalf("合法 PNG 应通过校验: %v", err)
	}
	if err := ValidateFile(t.Context(), pngPath, extractor.VideoStream{Container: "jpg", Size: int64(pngBuf.Len())}); !errors.Is(err, extractor.ErrUnsupportedMedia) {
		t.Fatalf("格式不一致应返回 ErrUnsupportedMedia，实际 %v", err)
	}

	// 2. 合法 GIF 通过校验。
	var gifBuf bytes.Buffer
	pal := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black, color.White})
	if err := gif.Encode(&gifBuf, pal, nil); err != nil {
		t.Fatal(err)
	}
	gifPath := filepath.Join(dir, "anim.gif")
	if err := os.WriteFile(gifPath, gifBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateFile(t.Context(), gifPath, extractor.VideoStream{Container: "gif", Size: int64(gifBuf.Len())}); err != nil {
		t.Fatalf("合法 GIF 应通过校验: %v", err)
	}

	// 3. HTML 错误页冒充图片或 MP4 拒绝；体积截断拒绝。
	htmlPath := filepath.Join(dir, "bad.jpg")
	if err := os.WriteFile(htmlPath, []byte("<html>403 Forbidden</html>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateFile(t.Context(), htmlPath, extractor.VideoStream{Container: "jpg"}); !errors.Is(err, extractor.ErrUnsupportedMedia) {
		t.Fatalf("HTML 错误页应被拒绝，实际 %v", err)
	}
	if err := ValidateFile(t.Context(), pngPath, extractor.VideoStream{Container: "png", Size: int64(pngBuf.Len()) + 100}); !errors.Is(err, downloader.ErrIncompleteDownload) {
		t.Fatalf("截断文件应返回 ErrIncompleteDownload，实际 %v", err)
	}
}

func TestMediaItemLimitSemantics(t *testing.T) {
	t.Run("Carousel 超过 32 项时记入 UnavailableMedia 不静默丢弃", func(t *testing.T) {
		slots := make([]map[string]any, 35)
		for i := range slots {
			slots[i] = map[string]any{
				"id": fmt.Sprintf("slot-%d", i+1),
				"images": map[string]any{
					"736x": map[string]any{
						"url":    fmt.Sprintf("https://i.pinimg.com/736x/aa/bb/cc/c%02d.jpg", i+1),
						"width":  736,
						"height": 736,
					},
				},
			}
		}
		payload, _ := json.Marshal(map[string]any{
			"resource_response": map[string]any{
				"data": map[string]any{
					"id":            "999000111",
					"title":         "Large Carousel",
					"carousel_data": map[string]any{"carousel_slots": slots},
				},
			},
		})
		e := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodHead {
				return mockHeadResp(req, http.StatusOK, "image/jpeg", 4096), nil
			}
			return mockResp(req, http.StatusOK, map[string]string{"Content-Type": "application/json"}, string(payload)), nil
		})
		info, err := e.Extract(t.Context(), "https://www.pinterest.com/pin/999000111/", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("Extract 失败: %v", err)
		}
		if len(info.MediaItems) != maxMediaItems || info.UnavailableMedia != 3 {
			t.Fatalf("应保留 %d 项并报告 3 项未展示，实际 items=%d unavailable=%d", maxMediaItems, len(info.MediaItems), info.UnavailableMedia)
		}
	})

	t.Run("Story Pin 超过 32 项时同样受限并报告未展示计数", func(t *testing.T) {
		pages := make([]map[string]any, 35)
		for i := range pages {
			pages[i] = map[string]any{
				"id": fmt.Sprintf("pg-%d", i+1),
				"blocks": []map[string]any{{
					"type": "story_pin_image_block",
					"image": map[string]any{
						"images": map[string]any{
							"originals": map[string]any{
								"url":    fmt.Sprintf("https://i.pinimg.com/originals/aa/bb/cc/s%02d.jpg", i+1),
								"width":  800,
								"height": 1200,
							},
						},
					},
				}},
			}
		}
		payload, _ := json.Marshal(map[string]any{
			"resource_response": map[string]any{
				"data": map[string]any{
					"id":             "999000222",
					"title":          "Large Story",
					"story_pin_data": map[string]any{"pages": pages},
				},
			},
		})
		e := newTestExtractor(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodHead {
				return mockHeadResp(req, http.StatusOK, "image/jpeg", 4096), nil
			}
			return mockResp(req, http.StatusOK, map[string]string{"Content-Type": "application/json"}, string(payload)), nil
		})
		info, err := e.Extract(t.Context(), "https://www.pinterest.com/pin/999000222/", extractor.ExtractOptions{})
		if err != nil {
			t.Fatalf("Extract 失败: %v", err)
		}
		if len(info.MediaItems) != maxMediaItems || info.UnavailableMedia != 3 {
			t.Fatalf("Story 应保留 %d 项并报告 3 项未展示，实际 items=%d unavailable=%d", maxMediaItems, len(info.MediaItems), info.UnavailableMedia)
		}
	})
}

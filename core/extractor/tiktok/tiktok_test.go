package tiktok

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

const fixtureID = "9876500000000000123"
const fixtureURL = "https://www.tiktok.com/@fixture/video/" + fixtureID
const mediaHostFixture = "v16-webapp-prime.us.tiktok.com"

func TestPageIdentityAndAccess(t *testing.T) {
	body := func(status int, node string) []byte {
		return []byte(fmt.Sprintf(`<script id="__UNIVERSAL_DATA_FOR_REHYDRATION__" type="application/json">{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"statusCode":%d,"itemInfo":{"itemStruct":%s}}}}</script>`, status, node))
	}
	node := fmt.Sprintf(`{"id":%s,"author":{"uniqueId":"fixture"}}`, fixtureID)
	page, err := parsePage(body(0, node), fixtureID)
	if err != nil || string(page.Post.ID) != fixtureID {
		t.Fatalf("帖子 ID 精度或识别错误：%v", err)
	}
	for _, tc := range []struct {
		raw  []byte
		want error
	}{
		{body(10204, "null"), extractor.ErrAPIDenied},
		{body(10231, "null"), extractor.ErrAPIDenied},
		{body(0, strings.Replace(node, `"id"`, `"privateItem":true,"id"`, 1)), extractor.ErrAPIDenied},
		{body(0, strings.Replace(node, `"fixture"`, `"fixture","privateAccount":true`, 1)), extractor.ErrAPIDenied},
		{body(0, strings.Replace(node, fixtureID, "9876500000000000122", 1)), extractor.ErrUnsupportedMedia},
		{append([]byte(`<div id="captcha-verify-container"></div>`), body(0, node)...), extractor.ErrAPIDenied},
	} {
		if _, err := parsePage(tc.raw, fixtureID); !errors.Is(err, tc.want) {
			t.Errorf("预期 %v，实际 %v", tc.want, err)
		}
	}
	legacy := []byte(`<script id="SIGI_STATE">{"ItemModule":{"` + fixtureID + `":` + node + `}}</script>`)
	if p, err := parsePage(legacy, fixtureID); err != nil || p.Structure != "SIGI_STATE" {
		t.Fatalf("旧公开节点读取失败：%v", err)
	}
}

func TestLinksAndRedirects(t *testing.T) {
	canonical := "https://www.tiktok.com/@fixture/photo/" + fixtureID
	current, err := parseTarget(canonical + "?share=1#anchor")
	if err != nil || current.address != canonical {
		t.Fatalf("链接规范化失败：%+v，%v", current, err)
	}
	if alias, ok := photoAlias(current, canonical); !ok || alias.id != fixtureID || alias.kind != "video" {
		t.Fatalf("同帖详情路径识别失败：%+v", alias)
	}
	for _, raw := range []string{
		"https://www.tiktok.com.invalid/@fixture/photo/" + fixtureID, "https://user@www.tiktok.com/@fixture/photo/" + fixtureID,
		"https://www.tiktok.com:443/@fixture/photo/" + fixtureID, "https://www.douyin.com/video/" + fixtureID,
		"https://www.tiktok.com/@fixture/photo/%39" + fixtureID[1:],
	} {
		if CleanSource(raw) != "" {
			t.Errorf("接受了非法链接 %q", raw)
		}
		if _, ok := photoAlias(current, raw); ok {
			t.Errorf("接受了非法详情路径 %q", raw)
		}
	}
	if _, ok := photoAlias(current, strings.Replace(canonical, fixtureID, "9876500000000000124", 1)); ok {
		t.Fatal("详情路径改变了帖子身份")
	}
	for _, raw := range []string{"https://vm.tiktok.com/Share12/", "https://vt.tiktok.com/Share12/", "https://www.tiktok.com/t/Share12/"} {
		start, err := parseTarget(raw)
		if err != nil || start.id != "" {
			t.Fatalf("短链识别错误：%+v", start)
		}
		u, _ := url.Parse(start.address)
		via := []*http.Request{{URL: u}}
		landing, _ := url.Parse("https://www.tiktok.com/@/photo/" + fixtureID + "?share=ignored")
		client := pageClient(start, nil)
		if err := client.CheckRedirect(&http.Request{URL: landing}, via); err != nil || landing.RawQuery != "" {
			t.Fatalf("短链落地校验错误：%v", err)
		}
		home, _ := url.Parse("https://www.tiktok.com/?share=ignored")
		if err := client.CheckRedirect(&http.Request{URL: home}, via); !errors.Is(err, extractor.ErrResourceExpired) {
			t.Fatalf("返回首页的短链未标记过期：%v", err)
		}
	}
}

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixtureResponse(r *http.Request, status int, data []byte) (*http.Response, error) {
	return &http.Response{Request: r, StatusCode: status, ContentLength: int64(len(data)), Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func fixturePost() *post {
	p := &post{ID: fixtureID}
	p.Author.Handle = "fixture"
	return p
}

func TestPhotoOrderIdentityAndPreviewIsolation(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 80, 60))); err != nil {
		t.Fatal(err)
	}
	p := fixturePost()
	p.ImagePost = &struct{ Images []imageEntry }{}
	for _, key := range []string{"firstObject", "duplicateObject", "duplicateObject", "lastObject"} {
		p.ImagePost.Images = append(p.ImagePost.Images, imageEntry{Width: 80, Height: 60,
			Image: addressList{URLs: []string{"https://p16.tiktokcdn-us.com/tos-fixture/" + key + "~original.png?signature=secret"}}})
	}
	newBatch := func() *DownloadBatch {
		b := NewDownloadBatch(fixtureURL)
		b.readPage = func(_ context.Context, t target, jar http.CookieJar) (pageData, target, error) {
			u, _ := url.Parse(fixtureURL)
			jar.SetCookies(u, []*http.Cookie{{Name: "anonymous", Value: "fixture", Domain: ".tiktok.com", Path: "/"}})
			return pageData{Post: p}, t, nil
		}
		b.mediaClient = func(jar http.CookieJar) *http.Client {
			return &http.Client{Jar: jar, Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
				if _, err := r.Cookie("anonymous"); err == nil {
					t.Error("TikTok Cookie 被发送到不同域的图片 CDN")
				}
				return fixtureResponse(r, 200, data.Bytes())
			})}
		}
		b.readSupplement = func(context.Context, target) ([][]string, error) {
			t.Error("图集触发了 yt-dlp")
			return nil, nil
		}
		return b
	}
	ctx := context.Background()
	first, other := newBatch(), newBatch()
	defer first.Close()
	defer other.Close()
	a, err := first.Extract(ctx, extractor.ExtractOptions{})
	if err != nil || len(a.MediaItems) != 2 || a.UnavailableMedia != 2 ||
		a.MediaItems[0].Index != 1 || a.MediaItems[1].Index != 4 {
		t.Fatalf("图集身份或位置错误：%+v，%v", a, err)
	}
	c, err := other.Extract(ctx, extractor.ExtractOptions{})
	if err != nil || c.MediaItems[0].ID != a.MediaItems[0].ID {
		t.Fatalf("不同匿名会话的媒体身份发生变化：%v", err)
	}
	encoded, _ := json.Marshal(a)
	if bytes.Contains(encoded, []byte("signature=")) || bytes.Contains(encoded, []byte("tiktokcdn")) {
		t.Fatal("封面或下载地址进入 IPC 模型")
	}
	if _, _, err := first.Preview(ctx, c.CoverURL); !errors.Is(err, extractor.ErrResourceExpired) {
		t.Fatalf("跨快照封面被接受：%v", err)
	}
	if got, _, err := first.Preview(ctx, a.CoverURL); err != nil || !bytes.Equal(got, data.Bytes()) {
		t.Fatalf("未使用同一匿名会话读取预览：%v", err)
	}
	first.Close()
	if _, _, err := first.Preview(ctx, a.CoverURL); !errors.Is(err, extractor.ErrResourceExpired) {
		t.Fatalf("关闭后仍然读取封面：%v", err)
	}
}

func videoFixture(t *testing.T, dimensions string) []byte {
	t.Helper()
	bin, err := downloader.FindFFmpeg()
	if err != nil {
		t.Skip("FFmpeg 不可用")
	}
	out := filepath.Join(t.TempDir(), "fixture.mp4")
	cmd := exec.Command(bin, "-v", "error", "-f", "lavfi", "-i", "color=s="+dimensions+":r=24",
		"-f", "lavfi", "-i", "sine=frequency=440", "-t", "0.25", "-c:v", "mpeg4", "-c:a", "aac", "-movflags", "+faststart", out)
	if info, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成媒体夹具失败：%v %s", err, info)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestVideoRankingRefreshAndDenied(t *testing.T) {
	high, low := videoFixture(t, "160x90"), videoFixture(t, "96x54")
	for _, tc := range []struct {
		name      string
		status    int
		wantLoads int
		changed   bool
		want      error
	}{
		{"过期后只刷新同一规格", http.StatusGone, 2, false, nil},
		{"拒绝访问不刷新", http.StatusForbidden, 1, false, extractor.ErrAPIDenied},
		{"新会话缺少原规格", http.StatusGone, 2, true, extractor.ErrResourceExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewDownloadBatch(fixtureURL)
			defer b.Close()
			loads := 0
			b.readPage = func(_ context.Context, t target, jar http.CookieJar) (pageData, target, error) {
				loads++
				u, _ := url.Parse(t.address)
				jar.SetCookies(u, []*http.Cookie{{Name: "anonymous", Value: strconv.Itoa(loads), Domain: ".tiktok.com", Path: "/"}})
				p := fixturePost()
				p.Video.PlayAddr = "https://" + mediaHostFixture + "/low?session=" + strconv.Itoa(loads)
				p.Video.DownloadAddr = "https://" + mediaHostFixture + "/high?session=" + strconv.Itoa(loads)
				return pageData{Post: p}, t, nil
			}
			b.mediaClient = func(jar http.CookieJar) *http.Client {
				return &http.Client{Jar: jar, Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
					c, err := r.Cookie("anonymous")
					if err != nil || c.Value != r.URL.Query().Get("session") {
						t.Error("签名媒体和匿名会话被混用")
						return fixtureResponse(r, 403, nil)
					}
					if r.Referer() != fixtureURL {
						t.Errorf("Referer 与解析会话不一致：%q", r.Referer())
					}
					if r.URL.Path == "/low" {
						return fixtureResponse(r, 200, low)
					}
					if c.Value == "1" && r.Header.Get("Range") == "" {
						return fixtureResponse(r, tc.status, nil)
					}
					if tc.changed && c.Value == "2" {
						return fixtureResponse(r, 200, low)
					}
					return fixtureResponse(r, 200, high)
				})}
			}
			b.readSupplement = func(context.Context, target) ([][]string, error) {
				t.Error("原生规格充分或访问拒绝时启动了 yt-dlp")
				return nil, nil
			}
			ctx := context.Background()
			info, err := b.Extract(ctx, extractor.ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			item := info.MediaItems[0]
			choice := item.ProgressiveStreams[0]
			if len(item.ProgressiveStreams) != 2 || choice.Width != 160 || choice.Height != 90 || !choice.HasAudio ||
				item.DownloadPlans[choice.StreamKey].Kind != extractor.DownloadProgressive {
				t.Fatalf("横屏排序或音轨状态错误：%+v", item.ProgressiveStreams)
			}
			file, format, err := b.Download(ctx, item, choice, t.TempDir(), nil)
			if !errors.Is(err, tc.want) || loads != tc.wantLoads || tc.want == nil && (file == "" || format != "mp4") {
				t.Fatalf("下载刷新行为错误：%v，网页读取 %d 次", err, loads)
			}
		})
	}
}

func TestSupplementRunsOnlyForPublicNativeGap(t *testing.T) {
	data := videoFixture(t, "96x54")
	for _, status := range []int{http.StatusOK, http.StatusForbidden} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			b := NewDownloadBatch(fixtureURL)
			defer b.Close()
			b.readPage = func(_ context.Context, t target, _ http.CookieJar) (pageData, target, error) {
				p := fixturePost()
				p.Video.PlayAddr = "https://" + mediaHostFixture + "/native"
				return pageData{Post: p}, t, nil
			}
			b.mediaClient = func(jar http.CookieJar) *http.Client {
				return &http.Client{Jar: jar, Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/native" {
						return fixtureResponse(r, status, []byte("non-MP4"))
					}
					return fixtureResponse(r, 200, data)
				})}
			}
			calls := 0
			b.readSupplement = func(_ context.Context, tgt target) ([][]string, error) {
				calls++
				if tgt.id != fixtureID {
					t.Error("补充解析使用了其他帖子")
				}
				return [][]string{{"https://" + mediaHostFixture + "/fallback"}}, nil
			}
			info, err := b.Extract(context.Background(), extractor.ExtractOptions{})
			if status == http.StatusForbidden {
				if calls != 0 || !errors.Is(err, extractor.ErrAPIDenied) {
					t.Fatalf("访问拒绝触发了补充解析：%d，%v", calls, err)
				}
				return
			}
			if err != nil || calls != 1 || len(info.MediaItems) != 1 {
				t.Fatalf("同帖补充规格不可用：%d，%v", calls, err)
			}
			if _, err := b.Extract(context.Background(), extractor.ExtractOptions{}); err != nil || calls != 1 {
				t.Fatalf("批次重复请求补充解析：%d，%v", calls, err)
			}
		})
	}
}

func TestSupplementAcceptsOnlyExactPostAndDirectMedia(t *testing.T) {
	data := []byte(fmt.Sprintf(`{"id":"%s","formats":[
		{"url":"https://%s/a","ext":"mp4","protocol":"https","vcodec":"h264"},
		{"url":"https://%s/b","ext":"mp4","protocol":"m3u8_native"},
		{"url":"https://%s/c","ext":"mp4","protocol":"https","has_drm":true},
		{"url":"https://other.example/d","ext":"mp4","protocol":"https"}
	]}`, fixtureID, mediaHostFixture, mediaHostFixture, mediaHostFixture))
	if groups, err := parseSupplement(data, fixtureID); err != nil || len(groups) != 1 {
		t.Fatalf("没有筛出唯一的直连文件：%v", err)
	}
	if _, err := parseSupplement(data, "9876500000000000122"); !errors.Is(err, extractor.ErrUnsupportedMedia) {
		t.Fatalf("补充解析接受了其他帖子：%v", err)
	}
}

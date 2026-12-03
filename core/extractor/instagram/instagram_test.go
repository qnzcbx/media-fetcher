package instagram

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
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"media-fetcher/core/extractor"
)

const albumURL = "https://www.instagram.com/p/Album/"
const cdn = "https://scontent.example.cdninstagram.com"
const nativeMPD = `<MPD type="static" mediaPresentationDuration="PT0H0M10.25S">
<BaseURL>https://scontent.example.cdninstagram.com/dash/</BaseURL>
<Period><AdaptationSet contentType="video" mimeType="video/mp4" codecs="avc1.64001f" frameRate="30000/1000">
<SegmentBase indexRange="90-100"><Initialization range="0-89"/></SegmentBase>
<Representation id="vsmall" width="480" height="640" bandwidth="528000"><BaseURL>small.mp4?signature=old</BaseURL></Representation>
<Representation id="vlarge" width="720" height="960" bandwidth="1128000"><BaseURL>large.mp4?signature=old</BaseURL></Representation>
</AdaptationSet><AdaptationSet contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2">
<Representation id="audio" bandwidth="64000"><BaseURL>a.mp4</BaseURL></Representation></AdaptationSet></Period></MPD>`

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixturePage(t *testing.T, nodes ...map[string]any) []byte {
	t.Helper()
	post := map[string]any{"code": "Album", "media_type": 8, "user": map[string]string{"username": "fixture"}, "carousel_media": nodes}
	data, err := json.Marshal(map[string]any{"require": []any{map[string]any{"xig_polaris_media": map[string]any{"code": "Album", "if_not_gated_logged_out": post}}}})
	if err != nil {
		t.Fatal(err)
	}
	return []byte(`<script type="application/json">` + string(data) + `</script>`)
}

func fixtureImage(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func asImage(code, address string) map[string]any {
	return map[string]any{"code": code, "media_type": 1, "original_width": 80, "original_height": 60,
		"image_versions2": map[string]any{"candidates": []map[string]any{
			{"url": cdn + "/crop.png", "width": 120, "height": 120}, {"url": address, "width": 80, "height": 60},
		}}}
}

func asVideo(code, mpd string) map[string]any {
	return map[string]any{"code": code, "media_type": 2, "has_audio": true, "video_dash_manifest": mpd}
}

func response(r *http.Request, status int, raw []byte) *http.Response {
	return &http.Response{StatusCode: status, ContentLength: int64(len(raw)), Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(raw)), Request: r}
}

func TestNativeAlbumAndDASH(t *testing.T) {
	page := fixturePage(t, asImage("Still", cdn+"/still.png"), asVideo("Clip", nativeMPD))
	full := fixtureImage(t, 80, 60)
	var calls atomic.Int32
	e := &Extractor{
		fetch: func(context.Context, target) ([]byte, error) { return page, nil },
		client: &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/still.png" {
				return nil, fmt.Errorf("非预期图片探测")
			}
			return response(r, 200, full), nil
		})},
		supplement: func(context.Context, target) (map[string][]dashTrack, error) { calls.Add(1); return nil, nil },
	}
	report, err := e.Extract(context.Background(), albumURL+"?igsh=tracking", extractor.ExtractOptions{})
	if err != nil || calls.Load() != 0 || len(report.MediaItems) != 2 {
		t.Fatalf("解析失败或误启动 yt-dlp：%+v %v %d", report, err, calls.Load())
	}
	still, clip := report.MediaItems[0], report.MediaItems[1]
	if still.ID != "Still" || clip.ID != "Clip" || clip.PostID != "Album" || clip.Index != 2 || still.ProgressiveStreams[0].Width != 80 {
		t.Fatalf("原始顺序、身份或图片构图错误：%+v %+v", still, clip)
	}
	s := clip.ProgressiveStreams[0]
	p := clip.DownloadPlans[s.StreamKey]
	if len(clip.ProgressiveStreams) != 2 || s.StreamKey != "dash:vlarge:audio" || s.FrameRate != "30" || s.SizeEstimate != 1527250 ||
		!s.HasAudio || p.Kind != extractor.DownloadMux || !strings.HasSuffix(p.Main.URL, "/large.mp4?signature=old") || !strings.HasSuffix(p.Audio.URL, "/a.mp4") {
		t.Fatalf("DASH 继承、排序或组合大小不符：%+v %+v", s, p)
	}
	encoded, _ := json.Marshal(report)
	if bytes.Contains(encoded, []byte("signature=old")) {
		t.Fatal("下载计划中的签名地址进入 IPC 模型")
	}
	page = bytes.ReplaceAll(page, []byte("signature=old"), []byte("signature=new"))
	next, err := e.Extract(context.Background(), albumURL, extractor.ExtractOptions{})
	if err != nil || !strings.HasSuffix(next.MediaItems[1].DownloadPlans[s.StreamKey].Main.URL, "signature=new") {
		t.Fatalf("签名变化导致选择无法匹配：%v", err)
	}
}

func TestPublicPageSelection(t *testing.T) {
	page := func(root, node string) []byte {
		return []byte(`<script type="application/json">{"xig_polaris_media":{"code":"` + root +
			`","if_not_gated_logged_out":` + node + `},"recommendation":{"code":"Album","media_type":1}}</script>`)
	}
	for _, tc := range []struct {
		name, root, node string
		want             error
	}{
		{"明确禁止匿名访问", "Album", "null", extractor.ErrAPIDenied},
		{"私密账号", "Album", `{"code":"Album","media_type":1,"user":{"is_private":true}}`, extractor.ErrAPIDenied},
		{"其他父帖", "Other", `{"code":"Album","media_type":1}`, extractor.ErrUnsupportedMedia},
		{"公开节点身份不一致", "Album", `{"code":"Other","media_type":1}`, extractor.ErrUnsupportedMedia},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := New()
			e.fetch = func(context.Context, target) ([]byte, error) { return page(tc.root, tc.node), nil }
			e.supplement = func(context.Context, target) (map[string][]dashTrack, error) {
				t.Fatal("缺少目标公开节点时启动了 yt-dlp")
				return nil, nil
			}
			if _, err := e.Extract(context.Background(), albumURL, extractor.ExtractOptions{}); !errors.Is(err, tc.want) {
				t.Fatalf("错误分类为 %v，预期 %v", err, tc.want)
			}
			if _, err := e.Extract(context.Background(), albumURL, extractor.ExtractOptions{AccountID: "fixture"}); !errors.Is(err, errLogin) {
				t.Fatalf("Instagram 只允许匿名解析：%v", err)
			}
		})
	}
	largePK := page("Album", `{"code":"Album","media_type":8,"carousel_media":[{"pk":9867000000000000123},{"pk":"9867000000000000124"}]}`)
	node, err := publicPost(largePK, "Album")
	if err != nil {
		t.Fatal(err)
	}
	if node.Carousel[0].mediaID() != "pk:9867000000000000123" || node.Carousel[1].mediaID() != "pk:9867000000000000124" {
		t.Fatal("轮播 PK 被舍入或转为科学计数法")
	}
}

func TestPostLinkAndHTTPStatus(t *testing.T) {
	for _, prefix := range []string{"p", "reel", "tv"} {
		link := "https://www.instagram.com/" + prefix + "/Ab-c_123/"
		if got := CleanSource(strings.Replace(link, "www.instagram", "instagram", 1) + "?igsh=tracking#share"); got != link {
			t.Errorf("分享链接规范化为 %q，预期 %q", got, link)
		}
	}
	for _, link := range []string{"http://www.instagram.com/p/Abc/", "https://www.instagram.com.evil/p/Abc/",
		"https://guest@www.instagram.com/p/Abc/", "https://www.instagram.com/p/Abc/embed/",
		"https://www.instagram.com:443/p/Abc/", "https://www.instagram.com/p/%41bc/"} {
		if _, err := parseURL(link); !errors.Is(err, extractor.ErrInvalidURL) {
			t.Errorf("非法链接未拒绝：%q，%v", link, err)
		}
	}
	for status, want := range map[int]error{
		401: errLogin, 403: extractor.ErrAPIDenied, 404: extractor.ErrResourceExpired,
		410: extractor.ErrResourceExpired, 429: errRate, 503: extractor.ErrNetworkFailed,
	} {
		if err := statusError(status); !errors.Is(err, want) {
			t.Errorf("HTTP %d 分类为 %v，预期 %v", status, err, want)
		}
	}
}

func TestDASHProtocolBoundaries(t *testing.T) {
	for _, raw := range []string{
		strings.Replace(nativeMPD, `type="static"`, `type="dynamic"`, 1),
		strings.Replace(nativeMPD, "<Period>", "<Period><SegmentTemplate media=\"seg-$Number$.m4s\"/>", 1),
		strings.Replace(nativeMPD, "<Period>", "<Period><SegmentList/>", 1),
		strings.Replace(nativeMPD, "https://scontent.example.cdninstagram.com/dash/", "https://127.0.0.1/", 1),
		strings.Replace(nativeMPD, `Initialization range="0-89"`, `Initialization sourceURL="https://other.test/init" range="0-89"`, 1),
	} {
		if r := parseDASH(raw); !r.unsupported || len(r.video) != 0 {
			t.Fatalf("接受了不支持的 MPD：%+v", r)
		}
	}
	reader := parseDASH(strings.Replace(nativeMPD, "<Period>", "<Period><ContentProtection/>", 1))
	if !reader.protected || len(reader.video) != 0 {
		t.Fatal("接受了受保护 MPD")
	}
}

func TestSupplementBindsPostAndEntry(t *testing.T) {
	data := []byte(`{"id":"Album","entries":[null,{"id":"Clip","formats":[
	{"format_id":"dash-extra","url":"https://scontent.example.cdninstagram.com/video","protocol":"https","ext":"mp4","width":900,"height":1200,"vcodec":"avc1","acodec":"none"},
	{"format_id":"dash-a","url":"https://scontent.example.cdninstagram.com/audio","protocol":"https","ext":"m4a","vcodec":"none","acodec":"mp4a.40.2"},
	{"format_id":"dash-no","url":"https://scontent.example.cdninstagram.com/video","protocol":"http_dash_segments","ext":"mp4","vcodec":"avc1","acodec":"none"},
	{"format_id":"dash-no2","url":"https://scontent.example.cdninstagram.com/video","protocol":"https","fragments":[{}],"ext":"mp4","vcodec":"avc1","acodec":"none"}]}]}`)
	if parseTool(data, "Other") != nil || len(parseTool(data, "Album")["Clip"]) != 2 {
		t.Fatal("兜底身份或协议校验失败")
	}
	dynamic := strings.Replace(nativeMPD, `type="static"`, `type="dynamic"`, 1)
	e := New()
	e.fetch = func(context.Context, target) ([]byte, error) {
		return fixturePage(t, asVideo("Clip", dynamic), asVideo("Other", dynamic)), nil
	}
	calls := 0
	e.supplement = func(context.Context, target) (map[string][]dashTrack, error) {
		calls++
		return parseTool(data, "Album"), nil
	}
	info, err := e.Extract(context.Background(), albumURL, extractor.ExtractOptions{})
	if err != nil || calls != 1 || info.UnavailableMedia != 1 || len(info.MediaItems) != 1 ||
		info.MediaItems[0].ID != "Clip" || info.MediaItems[0].ProgressiveStreams[0].StreamKey != "dash:extra:a" {
		t.Fatalf("兜底未与公开帖子精确匹配：%+v %v", info, err)
	}
}

func TestRefreshOnlySameSelection(t *testing.T) {
	body := fixtureImage(t, 80, 60)
	e := New()
	requests := 0
	e.fetch = func(context.Context, target) ([]byte, error) {
		requests++
		return fixturePage(t, asImage("Still", cdn+"/new.png")), nil
	}
	client := &http.Client{Timeout: time.Second, Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		switch r.URL.Path {
		case "/old.png":
			return response(r, 404, nil), nil
		case "/denied.png":
			return response(r, 403, nil), nil
		default:
			return response(r, 200, body), nil
		}
	})}
	e.client = client
	b := NewDownloadBatch(e, albumURL)
	b.client = client
	stream := extractor.VideoStream{StreamKey: "image:80x60:png", Container: "png"}
	plan := func(location string) extractor.MediaDownloadPlan {
		return extractor.MediaDownloadPlan{Kind: extractor.DownloadImage,
			Main: extractor.MediaDownloadTrack{URL: cdn + location, Width: 80, Height: 60}}
	}
	item := extractor.MediaItem{ID: "Still", PostID: "Album", DownloadPlans: map[string]extractor.MediaDownloadPlan{stream.StreamKey: plan("/denied.png")}}
	if _, _, err := b.Download(context.Background(), item, stream, t.TempDir(), nil); !errors.Is(err, extractor.ErrAPIDenied) || requests != 0 {
		t.Fatalf("拒绝访问时不应刷新：%v，%d", err, requests)
	}
	item.DownloadPlans[stream.StreamKey] = plan("/old.png")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := b.Download(canceled, item, stream, t.TempDir(), nil); !errors.Is(err, context.Canceled) || requests != 0 {
		t.Fatalf("取消后仍尝试刷新：%v", err)
	}
	out, format, err := b.Download(context.Background(), item, stream, t.TempDir(), nil)
	if err != nil || format != "png" || requests != 1 || filepath.Base(filepath.Dir(out)) != "refreshed" {
		t.Fatalf("未能刷新同一规格：%s %s %v %d", out, format, err, requests)
	}
	item.ID = "Wrong"
	if _, _, err := b.Download(context.Background(), item, stream, t.TempDir(), nil); !errors.Is(err, extractor.ErrResourceExpired) || requests != 1 {
		t.Fatalf("刷新结果替换了媒体身份：%v", err)
	}
}

func TestExpiredSupplementRefreshesOnce(t *testing.T) {
	for _, tc := range []struct {
		name            string
		expiredStatus   int
		loseTrack       bool
		wantSupplement  int
		wantNewRequests int
		wantErr         error
	}{
		{"复用刷新后的补充结果", http.StatusGone, false, 2, 2, extractor.ErrAPIDenied},
		{"拒绝替换原选轨道", http.StatusGone, true, 2, 0, extractor.ErrResourceExpired},
		{"访问受限时停止", http.StatusForbidden, false, 1, 0, extractor.ErrAPIDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := New()
			page := fixturePage(t, asVideo("Clip", ""), asVideo("Next", ""))
			e.fetch = func(context.Context, target) ([]byte, error) { return page, nil }
			calls := 0
			e.supplement = func(_ context.Context, tgt target) (map[string][]dashTrack, error) {
				calls++
				if tgt.code != "Album" {
					t.Fatalf("错误父帖 %s", tgt.code)
				}
				address := cdn + "/old"
				if calls == 2 {
					address = cdn + "/new"
				}
				items := make(map[string][]dashTrack)
				for _, id := range []string{"Clip", "Next"} {
					videoID := "v"
					if calls == 2 && tc.loseTrack {
						videoID = "other"
					}
					items[id] = []dashTrack{
						{id: videoID, kind: "video", track: extractor.MediaDownloadTrack{URL: address + "/" + id, Codec: "h264", Width: 720, Height: 960}},
						{id: "a", kind: "audio", track: extractor.MediaDownloadTrack{URL: address + "/a", Codec: "aac"}},
					}
				}
				return items, nil
			}
			oldRequests, newRequests := 0, 0
			e.client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Path, "/old/") {
					oldRequests++
					return response(r, tc.expiredStatus, nil), nil
				}
				newRequests++
				return response(r, http.StatusForbidden, nil), nil
			})}
			b := NewDownloadBatch(e, albumURL)
			b.client = e.client
			info, err := b.Extract(context.Background(), extractor.ExtractOptions{})
			if err != nil || len(info.MediaItems) != 2 {
				t.Fatalf("补充解析失败：%v", err)
			}
			if _, err := b.Extract(context.Background(), extractor.ExtractOptions{}); err != nil || calls != 1 {
				t.Fatalf("正常解析未复用批次缓存：%v，次数 %d", err, calls)
			}
			for _, item := range info.MediaItems {
				_, _, err := b.Download(context.Background(), item, item.ProgressiveStreams[0], t.TempDir(), nil)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("%s 下载返回 %v，预期 %v", item.ID, err, tc.wantErr)
				}
			}
			if oldRequests != 2 || newRequests != tc.wantNewRequests || calls != tc.wantSupplement {
				t.Fatalf("批次缓存使用错误：旧地址请求 %d，新地址请求 %d，补充解析 %d", oldRequests, newRequests, calls)
			}
		})
	}
}

func TestDASHSilentVariantsKeepDistinctChoices(t *testing.T) {
	silent := false
	dash := parseDASH(nativeMPD)
	alternate := dash.video[0]
	alternate.id, alternate.track.URL, alternate.bandwidth = "valt", cdn+"/alt", alternate.bandwidth+10
	dash.video = append(dash.video, alternate)
	item := extractor.MediaItem{Type: extractor.MediaTypeVideo}
	setVariants(&item, mergeVariants(dashVariants(postNode{HasAudio: &silent}, dash), dashVariants(postNode{HasAudio: &silent}, dash)))
	labels := make(map[string]bool)
	for _, stream := range item.ProgressiveStreams {
		if stream.HasAudio || item.DownloadPlans[stream.StreamKey].Kind != extractor.DownloadSilent || labels[stream.QualityLabel] {
			t.Fatalf("无声计划状态或画质标签错误：%+v", stream)
		}
		labels[stream.QualityLabel] = true
	}
	if len(labels) != 3 {
		t.Fatalf("规格丢失或重复：%v", labels)
	}
}

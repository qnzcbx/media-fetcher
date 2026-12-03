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
		p.Kind != extractor.DownloadMux || !strings.HasSuffix(p.Main.URL, "/large.mp4?signature=old") || !strings.HasSuffix(p.Audio.URL, "/a.mp4") {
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

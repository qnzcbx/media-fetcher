package main

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicCarousel(t *testing.T) {
	const fixture = `<script type="application/json">
	{"require":[["boot",{"result":{"data":{"xig_polaris_media":{
	"code":"Example","if_not_gated_logged_out":{
	"code":"Example","pk":9867000000000000123,"media_type":8,"user":{"username":"sample"},
	"caption":{"text":"说明\n文字"},"carousel_media":[
	{"code":"Photo","pk":"9867000000000000124","media_type":1,"original_width":1080,"original_height":1350,
	"image_versions2":{"candidates":[{"url":"https://scontent.test.cdninstagram.com/photo?sig=first","width":1080,"height":1350},
	{"url":"https://cdninstagram.com.invalid/photo"},{"url":"http://scontent.test.cdninstagram.com/photo"}]}},
	{"code":"Clip","media_type":2,"has_audio":true,
	"video_versions":[{"type":101,"url":"https://scontent.test.cdninstagram.com/video?sig=first"},{"type":102,"url":"https://scontent.test.cdninstagram.com/video?sig=first"}],
	"video_dash_manifest":"<MPD><Period><AdaptationSet mimeType='video/mp4'><Representation id='v' width='720' height='1280'/></AdaptationSet><AdaptationSet contentType='audio'><Representation id='a' codecs='mp4a.40.2'/></AdaptationSet></Period></MPD>"}]
	}}}}}]]}</script>`
	report, err := parsePublicPage([]byte(fixture), "Example")
	if err != nil {
		t.Fatal(err)
	}
	if report.PostID != "Example" || report.PK != "9867000000000000123" || report.Author != "sample" || report.Title != "说明 文字" {
		t.Fatalf("帖子属性不符：%+v", report)
	}
	if len(report.Items) != 2 || report.Items[0].Kind != "image" || report.Items[1].Kind != "video" || report.Items[1].Index != 2 {
		t.Fatalf("轮播顺序错误：%+v", report.Items)
	}
	photo, clip := report.Items[0], report.Items[1]
	if len(photo.Candidates) != 1 || photo.Candidates[0].Width != 1080 ||
		len(clip.Candidates) != 1 || clip.Candidates[0].Type != 101 || clip.Candidates[0].Width != 0 ||
		len(clip.DASH) != 2 || clip.DASH[0].MIME != "video/mp4" || clip.DASH[1].MIME != "audio" {
		t.Fatalf("候选规格不符：%+v %+v", photo, clip)
	}
	next, err := parsePublicPage([]byte(strings.ReplaceAll(fixture, "sig=first", "sig=refreshed")), "Example")
	if err != nil || next.PostID != report.PostID || next.Items[0].MediaID != photo.MediaID || next.Items[1].MediaID != clip.MediaID {
		t.Fatalf("签名更换造成媒体身份变化：%+v %v", next, err)
	}
	exported, err := json.Marshal(report)
	if err != nil || strings.Contains(string(exported), "sig=first") {
		t.Fatalf("输出未隔离 CDN 签名：%v", err)
	}
}

func TestGatingAndURL(t *testing.T) {
	gated := []byte(`<script type="application/json">
	{"data":{"xig_polaris_media":{"code":"Hidden","if_not_gated_logged_out":null},
	"other":{"code":"Hidden","media_type":1,"display_uri":"https://scontent.test.cdninstagram.com/other"}}}
	</script>`)
	if _, err := parsePublicPage(gated, "Hidden"); err == nil || !strings.HasPrefix(err.Error(), "access_restricted:") {
		t.Fatalf("没有识别访问限制：%v", err)
	}
	if _, err := parsePublicPage(gated, "Other"); err == nil || !strings.HasPrefix(err.Error(), "no_public_media:") {
		t.Fatalf("错误绑定了其他帖的负载：%v", err)
	}
	for _, path := range []string{"p", "reel", "tv"} {
		target, code, err := parsePostURL("https://www.instagram.com/" + path + "/Ab-c_123?igsh=tracking#share")
		if err != nil || code != "Ab-c_123" || target.RawQuery != "" || target.Fragment != "" {
			t.Fatalf("链接规范化失败：%v %s %v", target, code, err)
		}
	}
	for _, invalid := range []string{"http://www.instagram.com/p/Abc/", "https://www.instagram.com.evil/p/Abc/",
		"https://guest@www.instagram.com/p/Abc/", "https://www.instagram.com/p/Abc/embed/",
		"https://www.instagram.com:443/p/Abc/", "https://www.instagram.com/p/%41bc/"} {
		if _, _, err := parsePostURL(invalid); err == nil {
			t.Errorf("接受了不支持的链接：%s", invalid)
		}
	}
	for _, tc := range []struct {
		status int
		next   string
		kind   string
	}{{302, "/accounts/login/?next=secret", "login_required"},
		{302, "/challenge/start", "access_challenge"}, {404, "", "not_found"},
		{403, "", "access_denied"}, {429, "", "rate_limited"}, {503, "", "upstream_error"}} {
		if err := checkPageStatus(tc.status, tc.next); err == nil || !strings.HasPrefix(err.Error(), tc.kind+":") ||
			strings.Contains(err.Error(), "secret") {
			t.Errorf("HTTP %d 错误分类不正确：%v", tc.status, err)
		}
	}
}

func TestImageFileInspection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "download.mp4")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 35, 60))); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	result, err := inspectFile(context.Background(), path, "image")
	if err != nil || result.Format != "png" || result.Width != 35 || result.Height != 60 || result.Bytes == 0 {
		t.Fatalf("文件实际规格不符：%+v %v", result, err)
	}
	if _, err := inspectFile(context.Background(), path, "video"); err == nil {
		t.Fatal("把伪装成 MP4 的图片识别为视频")
	}
	entry := &item{Kind: "image", Width: 1440, Height: 810}
	full, crop := fileDetails{Width: 1280, Height: 720}, fileDetails{Width: 1080, Height: 1080}
	if !better(full, crop, entry) {
		t.Fatal("错误地以方形裁切替代完整构图")
	}
}

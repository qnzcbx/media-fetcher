package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"media-fetcher/core/extractor"
)

const fixtureID = "9876500000000000123"

func hydration(status, item string) []byte {
	return []byte(`<script type="application/json" id="__UNIVERSAL_DATA_FOR_REHYDRATION__">
	{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"statusCode":` + status + `,"itemInfo":{"itemStruct":` + item + `}}}}</script>`)
}

func TestPublicPageAndPhotoOrder(t *testing.T) {
	item := `{"id":` + fixtureID + `,"desc":"示例  标题","author":{"uniqueId":"fixture"},
		"video":{"playAddr":"https://v16-webapp-prime.us.tiktok.com/clip?secret=old"},
		"imagePost":{"images":[
			{"imageWidth":646,"imageHeight":811,"imageURL":{"urlList":["https://p16.tiktokcdn-us.com/object~image.jpeg?secret=old"]}},
			{"imageWidth":811,"imageHeight":646,"imageURL":{"urlList":["https://p19.tiktokcdn-us.com/second~image.jpeg?secret=old"]}},
			{"imageWidth":400,"imageHeight":400,"imageURL":{"urlList":["https://p19.tiktokcdn-us.com.invalid/image"]}}]},
		"music":{"id":"9876500000000000124","playUrl":"https://v16m.tiktokcdn-us.com/track?secret=old"}}`
	page, err := parsePage(hydration("0", item), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	r := describe(page.Post, target{id: fixtureID}, page.Structure)
	if r.PostID != fixtureID || r.Title != "示例 标题" || len(r.Video) != 0 || len(r.Photos) != 3 ||
		r.Photos[0].Width != 646 || r.Photos[1].Width != 811 || r.Photos[2].Index != 3 || r.Photos[2].URLs != 0 ||
		r.Photos[0].AssetKey == "" || r.Photos[0].AssetKey == r.Photos[1].AssetKey ||
		r.MusicID != "9876500000000000124" || !r.MusicCandidate {
		t.Fatalf("公开图集识别错误：%+v", r)
	}
	encoded, err := json.Marshal(r)
	if err != nil || strings.Contains(string(encoded), "secret=") {
		t.Fatal("报告泄露了临时媒体地址")
	}
	if key := photoAssetKey([]string{
		"https://p16.tiktokcdn-us.com/object~image.jpeg?secret=new",
		"https://p19.tiktokcdn-us.com/object~other.webp?secret=other",
	}); key != r.Photos[0].AssetKey {
		t.Fatal("图集对象键随 CDN 及签名更新而变化")
	}
}

func TestPublicPageRestrictions(t *testing.T) {
	post := `{"id":"` + fixtureID + `","author":{"uniqueId":"fixture"}}`
	for _, tc := range []struct {
		raw  []byte
		want error
	}{
		{hydration("10204", "null"), extractor.ErrAPIDenied},
		{hydration("10231", "null"), extractor.ErrAPIDenied},
		{hydration("0", strings.Replace(post, `"fixture"`, `"fixture","privateAccount":true`, 1)), extractor.ErrAPIDenied},
		{hydration("0", strings.Replace(post, `"id"`, `"privateItem":true,"id"`, 1)), extractor.ErrAPIDenied},
		{hydration("0", strings.Replace(post, fixtureID, "9876500000000000122", 1)), extractor.ErrUnsupportedMedia},
		{append([]byte(`<div id="captcha-verify-container"></div>`), hydration("0", post)...), extractor.ErrAPIDenied},
	} {
		if _, err := parsePage(tc.raw, fixtureID); !errors.Is(err, tc.want) {
			t.Errorf("预期 %v，实际 %v", tc.want, err)
		}
	}
	legacy := []byte(`<script id="SIGI_STATE">{"ItemModule":{"` + fixtureID + `":` + post + `}}</script>`)
	if p, err := parsePage(legacy, fixtureID); err != nil || p.Structure != "SIGI_STATE" {
		t.Fatalf("旧页面节点回退失败：%v", err)
	}
}

func TestNativeVideoCandidates(t *testing.T) {
	item := `{"id":"` + fixtureID + `","author":{"uniqueId":"fixture"},"video":{
		"width":576,"height":324,"duration":22,"codecType":"h264",
		"cover":"https://p16.tiktokcdn-us.com/cover","downloadAddr":"https://v16-webapp-prime.us.tiktok.com/download",
		"playAddr":"https://v16-webapp-prime.us.tiktok.com/play","PlayAddrStruct":{"DataSize":"200"},
		"bitrateInfo":[
			{"Bitrate":100000,"Format":"mp4","CodecType":"h265_hvc1",
				"PlayAddr":{"Width":1920,"Height":1080,"DataSize":"255","UrlList":["https://v16-webapp-prime.us.tiktok.com/high"]}},
			{"Bitrate":80000,"Format":"mp4","CodecType":"h264",
				"PlayAddr":{"Width":1920,"Height":1080,"DataSize":"222","UrlList":["https://v16-webapp-prime.us.tiktok.com/avc"]}}
		]}}`
	page, err := parsePage(hydration("0", item), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	r := describe(page.Post, target{id: fixtureID}, page.Structure)
	if !r.Cover || r.Duration != 22 || len(r.Video) != 4 || r.Video[0].Width != 1920 || r.Video[0].Height != 1080 ||
		r.Video[0].Codec != "h265_hvc1" || r.Video[1].Codec != "h264" || r.Video[0].Bitrate <= r.Video[1].Bitrate ||
		r.Video[0].Size != 255 || r.Video[2].Source != "playAddr" || r.Video[3].Source != "downloadAddr" || r.Video[3].Width != 0 {
		t.Fatalf("页面规格或资源来源未正确保留：%+v", r.Video)
	}
}

func TestTikTokLinkBoundaries(t *testing.T) {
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
		"https://www.tiktok.com/@fixture/photo/%39" + fixtureID[1:], "https://vt.tiktok.com/@fixture/video/" + fixtureID,
	} {
		if _, err := parseTarget(raw); !errors.Is(err, extractor.ErrInvalidURL) {
			t.Errorf("接受了非法链接 %q", raw)
		}
		if _, ok := photoAlias(current, raw); ok {
			t.Errorf("接受了非法详情路径 %q", raw)
		}
	}
	if _, ok := photoAlias(current, strings.Replace(canonical, fixtureID, "9876500000000000124", 1)); ok {
		t.Fatal("详情路径改变了帖子身份")
	}
	for _, host := range []string{"vm.tiktok.com", "vt.tiktok.com"} {
		start, err := parseTarget("https://" + host + "/Share12/")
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

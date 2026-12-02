package twitter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

func TestTarget(t *testing.T) {
	for _, raw := range []string{"https://x.com/i/status/100", "分享 https://twitter.com/name/status/100/video/2?s=20。", "https://x.com/i/web/status/100"} {
		if _, err := parseTarget(raw); err != nil {
			t.Fatal(raw, err)
		}
	}
	for _, raw := range []string{"https://x.com.example.org/i/status/100", "https://x.com:99/i/status/100", "https://name@x.com/i/status/100", "https://x.com/i/status/100/video/0", "https://x.com/i/status/100/photo/1", "https://x.com/i/status/100%2fvideo/2"} {
		if _, err := parseTarget(raw); err == nil {
			t.Fatal(raw)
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

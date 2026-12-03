package downloader

import (
	"errors"
	"testing"

	"media-fetcher/core/extractor"
)

func TestSelectTracksRequiresExplicitVideoKey(t *testing.T) {
	media := &extractor.MediaInfo{VideoStreams: []extractor.VideoStream{{ID: 299, Codec: "avc1"}}}
	if _, _, err := SelectTracks(media, 299, "avc1", "expired-key", -1, ""); !errors.Is(err, extractor.ErrResourceExpired) {
		t.Fatalf("指定的 Key 已失效，不能回退到仅 ID 和编码匹配的轨道: %v", err)
	}
	if video, _, err := SelectTracks(media, 299, "avc1", "", -1, ""); err != nil || video != &media.VideoStreams[0] {
		t.Fatalf("平台未提供 Key 时仍应支持 ID 和编码选择: %v", err)
	}
}

package desktop

import (
	"context"
	"errors"
	mediacore "media-fetcher/core/media"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/tiktok"
)

func TestTikTokPreviewSnapshotLifecycle(t *testing.T) {
	now := time.Now()
	s := &DesktopService{snapshotNow: func() time.Time { return now }}
	old := tiktok.NewDownloadBatch("")
	defer old.Close()
	stale := s.resetExtractSnapshot()
	valid := s.resetExtractSnapshot()
	pending, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !s.setTikTokPending(valid, cancel) {
		t.Fatal("无法关联进行中的 TikTok 解析")
	}
	if s.saveTikTokPreview(stale, old) {
		t.Fatal("上一轮解析覆盖了当前快照")
	}
	if !s.saveTikTokPreview(valid, old) || s.tiktokPreview() != old {
		t.Fatal("预览未绑定当前快照")
	}
	if pending.Err() != context.Canceled {
		t.Fatal("解析完成后未解除进行中的任务")
	}
	now = now.Add(defaultExtractSnapshotTTL)
	if s.tiktokPreview() != nil {
		t.Fatal("仍可取得过期的预览批次")
	}
	if _, err := old.Extract(context.Background(), extractor.ExtractOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("快照过期后批次仍未关闭：%v", err)
	}
	batch := tiktok.NewDownloadBatch("")
	defer batch.Close()
	if !s.saveTikTokPreview(s.resetExtractSnapshot(), batch) {
		t.Fatal("无法保存新批次")
	}
	if _, err := s.FetchPreviewBase64("https://p16.tiktokcdn-us.com/arbitrary", tiktok.SiteID); !errors.Is(err, extractor.ErrResourceExpired) {
		t.Fatalf("预览接口接受了任意 URL：%v", err)
	}
	s.ClearExtractSnapshot()
	if s.tiktokPreview() != nil {
		t.Fatal("资源弹窗关闭后仍保留预览")
	}
}

func TestTikTokMediaSelection(t *testing.T) {
	p := DownloadParams{URL: "https://vt.tiktok.com/Share12/", Mode: "complete", VideoID: -1, AudioID: -1,
		MediaSelections: []mediacore.MediaSelection{{PostID: "9876500000000000123", MediaID: "image-" + strings.Repeat("a", 64), StreamKey: "image:646x811:jpg"}}}
	if err := validateDownload(p, "tiktok"); err != nil {
		t.Fatalf("有效短链图集选择被拒绝：%v", err)
	}
	if name := strings.Repeat("a", 32) + "-" + p.MediaSelections[0].MediaID + ".jpg"; filepath.Base(name) != name || !filepath.IsLocal(name) {
		t.Fatalf("媒体 ID 无法用在本地缩略图名：%q", name)
	}
	p.MediaSelections[0].StreamKey = "https://p16.tiktokcdn-us.com/arbitrary"
	if err := validateDownload(p, "tiktok"); err == nil {
		t.Fatal("下载选择接受了任意 URL")
	}
}

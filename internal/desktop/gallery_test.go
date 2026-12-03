package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	mediacore "media-fetcher/core/media"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/vault"
)

func TestBlueskyPreviewType(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	if typ, err := checkedPreviewType("image/png", pngData.Bytes()); err != nil || typ != "image/png" {
		t.Fatalf("合法图片无法识别：%q %v", typ, err)
	}
	if _, err := checkedPreviewType("image/jpeg", pngData.Bytes()); err == nil {
		t.Fatal("接受了 MIME 不符的内容")
	}
	if _, err := checkedPreviewType("image/png", pngData.Bytes()[:35]); err == nil {
		t.Fatal("接受了截断图片")
	}
}

func TestGalleryVideoThumbnailFallbackAndRepair(t *testing.T) {
	bin, err := downloader.FindFFmpeg()
	if err != nil {
		t.Skip("FFmpeg 不可用")
	}
	path := filepath.Join(t.TempDir(), "portrait.mp4")
	if out, err := exec.Command(bin, "-v", "error",
		"-f", "lavfi", "-i", "color=black:s=320x640:r=10:d=0.4",
		"-f", "lavfi", "-i", "color=red:s=320x640:r=10:d=0.4",
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0", "-an", "-c:v", "mpeg4", path).CombinedOutput(); err != nil {
		t.Fatalf("生成短视频：%v %s", err, out)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	service := &DesktopService{historyDir: t.TempDir()}
	base := DownloadRecord{ID: "fallback", Kind: "video", Animated: true, Status: "done", FinalPath: path,
		FileIdentity: fileIdentity(info), CreatedAt: time.Now()}
	assertThumbnail := func(data string, w, h int, wantRed bool) {
		t.Helper()
		encoded, ok := strings.CutPrefix(data, "data:image/jpeg;base64,")
		body, err := base64.StdEncoding.DecodeString(encoded)
		if !ok || err != nil {
			t.Fatalf("预期 JPEG data URL，得到 %d 字节：%v", len(data), err)
		}
		frame, _, err := image.Decode(bytes.NewReader(body))
		if err != nil || frame.Bounds().Dx() != w || frame.Bounds().Dy() != h {
			t.Fatalf("缩略图尺寸或格式不符：%dx%d, %v", w, h, err)
		}
		if wantRed {
			r, g, b, _ := frame.At(w/2, h/2).RGBA()
			if r < 20000 || r <= g || r <= b {
				t.Fatal("未跳过黑色片头")
			}
		}
	}
	record, err := service.saveRecord(ctx, base, "data:image/jpeg;base64,AAAA")
	if err != nil || record.Thumbnail == "" {
		t.Fatalf("在线封面失败时未保存视频缩略图：%+v %v", record, err)
	}
	data, err := service.GalleryThumbnail(record.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertThumbnail(data, 180, 360, true)
	if err := os.Remove(filepath.Join(service.historyDir, "thumbnails", record.Thumbnail)); err != nil {
		t.Fatal(err)
	}

	old := base
	old.ID = "no-thumbnail"
	missing := base
	missing.ID = "missing-video"
	missing.FinalPath = filepath.Join(filepath.Dir(path), "absent.mp4")
	if err := writeHistory(service.historyDir, []DownloadRecord{record, old, missing}); err != nil {
		t.Fatal(err)
	}
	restarted := &DesktopService{historyDir: service.historyDir}
	for _, id := range []string{record.ID, old.ID} {
		data, err := restarted.GalleryThumbnail(id)
		if err != nil {
			t.Fatal(err)
		}
		assertThumbnail(data, 180, 360, true)
	}
	if data, err := restarted.GalleryThumbnail(missing.ID); err != nil || data != "" {
		t.Fatalf("丢失视频应保留占位：%d 字节 %v", len(data), err)
	}
	again := &DesktopService{historyDir: service.historyDir}
	records, err := again.DownloadHistory()
	if err != nil || len(records) != 3 {
		t.Fatalf("重新加载历史失败：%v", err)
	}
	for _, rec := range records {
		if rec.ID != missing.ID && rec.Thumbnail != rec.ID+".jpg" {
			t.Fatalf("恢复结果未持久化：%+v", rec)
		}
	}

	online := base
	online.ID = "online"
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 5, 3))); err != nil {
		t.Fatal(err)
	}
	saved, err := again.saveRecord(ctx, online, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngData.Bytes()))
	if err != nil || saved.Thumbnail == "" {
		t.Fatalf("有效在线封面未保存：%v", err)
	}
	data, err = again.GalleryThumbnail(online.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertThumbnail(data, 5, 3, false)

	t.Run("修复期间移除记录", func(t *testing.T) {
		removed := base
		removed.ID = "removed-during-repair"
		if err := writeHistory(again.historyDir, []DownloadRecord{removed}); err != nil {
			t.Fatal(err)
		}
		for range cap(videoThumbnailSlots) {
			videoThumbnailSlots <- struct{}{}
		}
		release := func() {
			for range cap(videoThumbnailSlots) {
				<-videoThumbnailSlots
			}
		}
		released := false
		defer func() {
			if !released {
				release()
			}
		}()
		finished := make(chan string, 1)
		go func() {
			data, _ := again.GalleryThumbnail(removed.ID)
			finished <- data
		}()
		deadline := time.Now().Add(3 * time.Second)
		for {
			again.historyMu.Lock()
			started := again.thumbnailJobs[removed.ID] != nil
			again.historyMu.Unlock()
			if started {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("未启动缩略图修复")
			}
			time.Sleep(5 * time.Millisecond)
		}
		if err := again.RemoveDownloadRecord(removed.ID); err != nil {
			t.Fatal(err)
		}
		release()
		released = true
		if data := <-finished; data != "" {
			t.Fatal("已移除的记录返回了新缩略图")
		}
		if _, err := os.Stat(filepath.Join(again.historyDir, "thumbnails", removed.ID+".jpg")); !os.IsNotExist(err) {
			t.Fatalf("遗留无归属缩略图：%v", err)
		}
		if records, err := again.DownloadHistory(); err != nil || len(records) != 0 {
			t.Fatalf("已移除的记录被重新创建：%+v %v", records, err)
		}
	})
}

type galleryFixture struct{ images []extractor.ImageItem }

func (galleryFixture) SiteID() string    { return "lofter" }
func (galleryFixture) Match(string) bool { return true }
func (f galleryFixture) Extract(context.Context, string, extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	return &extractor.MediaInfo{ID: "post", SiteID: "lofter", Title: "测试", Images: f.images}, nil
}

func TestGalleryPartialDownloadAndRestart(t *testing.T) {
	var fixture bytes.Buffer
	if err := png.Encode(&fixture, image.NewRGBA(image.Rect(0, 0, 500, 250))); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/good" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(fixture.Bytes())
	}))
	defer server.Close()
	cred, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("gallery"))
	if err != nil {
		t.Fatal(err)
	}
	registry := extractor.NewRegistry()
	registry.Register(galleryFixture{[]extractor.ImageItem{
		{Index: 1, URL: server.URL + "/good", Filename: "1.png"},
		{Index: 2, URL: server.URL + "/bad", Filename: "2.png"},
		{Index: 3, URL: server.URL + "/good", Filename: "3.png"},
	}})
	dir, out := t.TempDir(), t.TempDir()
	service := &DesktopService{registry: registry, credService: cred, historyDir: dir}
	params := DownloadParams{
		Mode:      "images",
		TaskID:    "0123456789abcdef0123456789abcdef",
		URL:       "https://example.lofter.com/post/abc_def?private=fixture",
		OutputDir: out, SelectedImage: []int{1, 2}, VideoID: -1, AudioID: -1,
	}
	params.result = &mediacore.BatchResult{}
	err = service.doDownload(context.Background(), params)
	if !errors.Is(err, downloader.ErrInvalidHTTPStatus) || params.result.Succeeded != 1 || params.result.Failed != 1 {
		t.Fatalf("部分成功结果：%+v, %v", params.result, err)
	}
	restarted := &DesktopService{historyDir: dir}
	records, err := restarted.DownloadHistory()
	if err != nil || len(records) != 1 {
		t.Fatalf("history: %+v, %v", records, err)
	}
	record := records[0]
	if record.ResourceID != 1 || record.Status != "done" || record.SourceURL != "https://example.lofter.com/post/abc_def" || record.Thumbnail == "" {
		t.Fatalf("unexpected record %+v", record)
	}
	if data, err := restarted.GalleryThumbnail(record.ID); err != nil || data == "" {
		t.Fatalf("thumbnail unavailable: %v", err)
	}
	if err := restarted.RemoveDownloadRecord(record.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(record.FinalPath); err != nil {
		t.Fatal("original media must stay", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "thumbnails", record.Thumbnail)); !os.IsNotExist(err) {
		t.Fatal("unused thumbnail retained", err)
	}
	if records, err := restarted.DownloadHistory(); err != nil || len(records) != 0 {
		t.Fatalf("removed history: %+v, %v", records, err)
	}
	if files, err := os.ReadDir(out); err != nil || len(files) != 1 {
		t.Fatalf("unexpected output files: %+v, %v", files, err)
	}
}

func TestGallerySourceKeepsOnlyPart(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "bilibili video keeps part",
			in:   "https://www.bilibili.com/video/BV1xx411c7mD?p=2&token=fixture#noise",
			want: "https://www.bilibili.com/video/BV1xx411c7mD?p=2",
		},
		{
			name: "bilibili bangumi strips noise",
			in:   "https://www.bilibili.com/bangumi/play/ep748435/?from_spmid=abc&token=1",
			want: "https://www.bilibili.com/bangumi/play/ep748435/",
		},
		{
			name: "youtube watch keeps v only",
			in:   "https://www.youtube.com/watch?v=aqz-KE-bpKQ&list=PL123&si=tracking&t=30#frag",
			want: "https://www.youtube.com/watch?v=aqz-KE-bpKQ",
		},
		{
			name: "youtube watch drops invalid v",
			in:   "https://www.youtube.com/watch?v=invalid!id&si=abc",
			want: "https://www.youtube.com/watch",
		},
		{
			name: "youtu.be strips tracking query",
			in:   "https://youtu.be/aqz-KE-bpKQ?si=secret&t=12",
			want: "https://youtu.be/aqz-KE-bpKQ",
		},
		{
			name: "youtube shorts strips tracking query",
			in:   "https://www.youtube.com/shorts/aqz-KE-bpKQ?feature=share&si=xyz",
			want: "https://www.youtube.com/shorts/aqz-KE-bpKQ",
		},
		{
			name: "strips userinfo credentials",
			in:   "https://user:pass@www.youtube.com/watch?v=aqz-KE-bpKQ",
			want: "https://www.youtube.com/watch?v=aqz-KE-bpKQ",
		},
	}
	for _, tc := range cases {
		if got := mediacore.CleanSource(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

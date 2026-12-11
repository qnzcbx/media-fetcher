package app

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
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/tiktok"
	"media-fetcher/core/media"
	coreruntime "media-fetcher/core/runtime"
	"media-fetcher/pkg/vault"
)

func TestPreviewRejectsNonImageAndIsolatesCache(t *testing.T) {
	var bitmap bytes.Buffer
	if err := png.Encode(&bitmap, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		name, mime string
		data       []byte
		accepted   bool
	}{
		{"png", "image/png", bitmap.Bytes(), true},
		{"wrong MIME", "image/jpeg", bitmap.Bytes(), false},
		{"arbitrary body", "image/png", []byte("ordinary fixture text"), false},
		{"truncated PNG", "image/png", bitmap.Bytes()[:40], false},
		{"too large", "image/png", make([]byte, (2<<20)+1), false},
	} {
		t.Run(entry.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{entry.mime}}, Body: io.NopCloser(bytes.NewReader(entry.data))}
			preview, err := readPreview(resp)
			if entry.accepted != (err == nil) || entry.accepted && !strings.HasPrefix(preview, "data:image/png;base64,") {
				t.Fatalf("预览结果 = %q, %v", preview, err)
			}
		})
	}
	s := &AppService{}
	raw := "https://i0.hdslb.com/bfs/archive/cover.png"
	s.storePreview(previewKey{"bilibili", raw}, "bilibili fixture")
	s.storePreview(previewKey{"lofter", raw}, "lofter fixture")
	if got, err := s.FetchPreviewBase64(raw, "bilibili"); err != nil || got != "bilibili fixture" {
		t.Fatalf("站点缓存隔离失败：%q, %v", got, err)
	}
	for _, variant := range []string{strings.TrimPrefix(raw, "https:"), strings.Replace(raw, "https:", "http:", 1)} {
		if got, err := s.FetchPreviewBase64(variant, "bilibili"); err != nil || got != "bilibili fixture" {
			t.Fatalf("封面协议别名未复用缓存：%q %v", got, err)
		}
	}
	for _, site := range []string{"lofter", "unknown", "tiktok"} {
		if _, err := s.FetchPreviewBase64(raw, site); err == nil {
			t.Fatalf("%s 绕过了地址或会话检查", site)
		}
	}
	generation := s.resetExtractSnapshot()
	s.saveExtractSnapshotForGeneration(generation, "https://user.lofter.com/post/a_b", "", &extractor.MediaInfo{
		SiteID: "lofter", Images: []extractor.ImageItem{{URL: raw}},
	})
	if got, err := s.FetchPreviewBase64(raw, "lofter"); err != nil || got != "lofter fixture" {
		t.Fatalf("解析作品中的外部图片预览失败：%q %v", got, err)
	}
	s.ClearExtractSnapshot()
	if _, err := s.FetchPreviewBase64(raw, "lofter"); err == nil {
		t.Fatal("重置后外部预览绕过授权")
	}
}

func TestMediaTaskOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, stage, code string
		result            media.BatchResult
		err               error
		failed, pending   int
	}{
		{"成功", "finished", "", media.BatchResult{Succeeded: 2}, nil, 0, 0},
		{"部分成功", "partial", "network", media.BatchResult{Succeeded: 1, Failed: 1}, extractor.ErrNetworkFailed, 1, 0},
		{"全失败", "error", "access_denied", media.BatchResult{Failed: 2}, extractor.ErrAPIDenied, 2, 0},
		{"解析失败", "error", "resource_expired", media.BatchResult{Pending: 2}, extractor.ErrResourceExpired, 2, 0},
		{"取消", "cancelled", "cancelled", media.BatchResult{Succeeded: 1, Pending: 1}, context.Canceled, 0, 1},
		{"子项取消", "partial", "cancelled", media.BatchResult{Succeeded: 1, Failed: 1}, context.Canceled, 1, 0},
		{"历史警告", "finished", "", media.BatchResult{Succeeded: 1, HistoryWarnings: 1}, nil, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.stage == "cancelled" {
				cancel()
			}
			out := taskProgress(ctx, tc.result, tc.err)
			if out.Stage != tc.stage || out.ErrorCode != tc.code || out.Result.Failed != tc.failed || out.Result.Pending != tc.pending ||
				out.Result.Succeeded != tc.result.Succeeded || out.Result.HistoryWarnings != tc.result.HistoryWarnings {
				t.Fatalf("终态 = %+v，计数 = %+v", out, out.Result)
			}
		})
	}
	for _, pair := range []struct {
		code string
		err  error
	}{
		{"credential_expired", extractor.ErrCredentialExpired},
		{"resource_expired", extractor.ErrResourceExpired},
		{"resource_expired", &downloader.HTTPStatusError{Code: 410}},
		{"rate_limit", &extractor.RateLimitError{StatusCode: 429, RetryAfter: 5 * time.Second}},
		{"rate_limit", &downloader.HTTPStatusError{Code: 429}},
		{"network", &downloader.HTTPStatusError{Code: 500}},
		{"network", &downloader.HTTPStatusError{Code: 502}},
		{"network", &downloader.HTTPStatusError{Code: 503}},
		{"content_protected", extractor.ErrContentProtected},
		{"access_denied", &downloader.HTTPStatusError{Code: 403}},
		{"unsupported_media", extractor.ErrUnsupportedMedia},
		{"runtime_unsupported", fmt.Errorf("%w: %w", downloader.ErrFFmpegNotFound, coreruntime.ErrUnsupportedRuntime)},
		{"runtime_unavailable", downloader.ErrFFmpegNotFound},
		{"output_failed", &outputFailure{errors.New("目录不可写")}},
	} {
		wrapped := fmt.Errorf("解析失败: %w", pair.err)
		got := classifyMediaError(wrapped)
		if got.code != pair.code || !errors.Is(got, pair.err) {
			t.Fatalf("错误 = %v，期望类别 %s", got, pair.code)
		}
	}
	code, userMsg, detail := classifyDownloadError(fmt.Errorf("%w: https://secret.example/x?cookie=abc token=xyz123", extractor.ErrContentProtected))
	if code != "content_protected" || strings.Contains(userMsg, "extractor:") || strings.Contains(detail, "https://") || strings.Contains(detail, "xyz123") {
		t.Fatalf("下载错误分类或脱敏异常: code=%q msg=%q detail=%q", code, userMsg, detail)
	}
	partial := taskProgress(t.Context(), media.BatchResult{Succeeded: 1, Failed: 1, HistoryWarnings: 1}, extractor.ErrNetworkFailed)
	if partial.Stage != "partial" || !strings.Contains(partial.Message, "历史记录保存失败") {
		t.Fatalf("部分成功遗漏历史警告：%+v", partial)
	}
}

func TestExtractJSONExcludesTrackExecutionData(t *testing.T) {
	const secret = "must-stay-in-go"
	stream := extractor.VideoStream{ID: 80, StreamKey: "video-key", URL: secret, BackupURLs: []string{secret}, Headers: map[string]string{"Referer": secret}, ChunkSize: 1024}
	media := MediaInfoResponse{VideoStreams: []extractor.VideoStream{stream}, MediaItems: []extractor.MediaItem{{ProgressiveStreams: []extractor.VideoStream{stream}}},
		AudioStreams: []extractor.AudioStream{{StreamKey: "audio-key", URL: secret, BackupURLs: []string{secret}, Headers: map[string]string{"Referer": secret}}}}
	data, err := json.Marshal(media)
	if err != nil || bytes.Contains(data, []byte(secret)) || !bytes.Contains(data, []byte("video-key")) || !bytes.Contains(data, []byte("audio-key")) {
		t.Fatalf("媒体响应泄露执行数据或缺少展示数据：%s, %v", data, err)
	}
}

func TestPublishedFileSurvivesHistoryFailure(t *testing.T) {
	history, dest := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(history, "history.json"), 0700); err != nil {
		t.Fatal(err)
	}
	var bitmap bytes.Buffer
	if err := png.Encode(&bitmap, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dest, "cover.png")
	if err := os.WriteFile(path, bitmap.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	s := &AppService{historyDir: history}
	params := DownloadParams{TaskID: "1234567890abcdef1234567890abcdef"}
	info := &extractor.MediaInfo{SiteID: "lofter", Title: "fixture"}
	if warning := s.completeDownload(t.Context(), params, info, "1", "image", path, 1, false, time.Now()); !warning {
		t.Fatal("未报告历史保存失败")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, bitmap.Bytes()) {
		t.Fatalf("已交付文件变化：%v", err)
	}
	if summary := s.takeTaskCompletion(params.TaskID); summary.Count != 1 {
		t.Fatalf("已交付文件未纳入成功计数：%+v", summary)
	}
}

func TestFailedOldDownloadPreservesNewSnapshot(t *testing.T) {
	const oldURL = "https://www.youtube.com/watch?v=aqz-KE-bpKQ"
	const newURL = "https://www.youtube.com/watch?v=aBcdEFg1234"
	for _, scenario := range []string{"YouTube", "TikTok pending", "TikTok preview"} {
		t.Run(scenario, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/old" {
					close(entered)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				http.Error(w, "fixture expiry", http.StatusGone)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			creds, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("snapshot-ownership"))
			if err != nil {
				t.Fatal(err)
			}
			ext := &countingExtractor{siteID: "youtube", onExtract: func(n int32, rawURL string) (*extractor.MediaInfo, error) {
				path := "/fresh"
				if n == 1 {
					path = "/old"
				}
				return &extractor.MediaInfo{SiteID: "youtube", SourceURL: rawURL, Title: "fixture",
					VideoStreams: []extractor.VideoStream{{ID: 80, Codec: "avc1", URL: server.URL + path}}}, nil
			}}
			reg := extractor.NewRegistry()
			reg.Register(ext)
			s := &AppService{registry: reg, credService: creds}
			defer s.ClearExtractSnapshot()
			if _, err := s.Extract(oldURL, ""); err != nil {
				t.Fatal(err)
			}
			params := DownloadParams{snapshot: s.snapshot, URL: oldURL, Mode: "video", VideoID: 80, VideoCodec: "avc1", AudioID: -1, OutputDir: t.TempDir()}
			done := make(chan error, 1)
			go func() { done <- s.doDownload(ctx, params) }()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("旧任务提前退出：%v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			var pending context.Context
			var batch *tiktok.DownloadBatch
			switch scenario {
			case "YouTube":
				if _, err := s.Extract(newURL, ""); err != nil {
					t.Fatal(err)
				}
			case "TikTok pending":
				generation := s.resetExtractSnapshot()
				wait, cancelWait := context.WithCancel(context.Background())
				defer cancelWait()
				pending = wait
				if !s.setTikTokPending(generation, cancelWait) {
					t.Fatal("无法设置待解析会话")
				}
			case "TikTok preview":
				generation := s.resetExtractSnapshot()
				batch = tiktok.NewDownloadBatch("https://www.tiktok.com/@example/video/7500000000000000000")
				defer batch.Close()
				if !s.saveTikTokPreview(generation, batch) {
					t.Fatal("无法设置预览会话")
				}
			}
			close(release)
			select {
			case err := <-done:
				if !errors.Is(err, downloader.ErrInvalidHTTPStatus) {
					t.Fatalf("旧任务错误 = %v", err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			switch scenario {
			case "YouTube":
				if s.lookupExtractSnapshot("youtube", newURL, "") == nil {
					t.Fatal("旧下载清除了新快照")
				}
			case "TikTok pending":
				if pending.Err() != nil {
					t.Fatal("旧下载取消了新的 TikTok 解析")
				}
			case "TikTok preview":
				if s.tiktokPreview() != batch {
					t.Fatal("旧下载关闭了新预览会话")
				}
			}
		})
	}
}

package desktop

import (
	"bytes"
	"context"
	mediacore "media-fetcher/core/media"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/vault"
)

type twitterBatchFixture struct {
	media *extractor.MediaInfo
	calls atomic.Int32
}

func (*twitterBatchFixture) SiteID() string    { return "twitter" }
func (*twitterBatchFixture) Match(string) bool { return true }
func (f *twitterBatchFixture) Extract(context.Context, string, extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	f.calls.Add(1)
	return f.media, nil
}

func TestTwitterBatchOrderCancellationAndHistory(t *testing.T) {
	ffmpeg, err := downloader.FindFFmpeg()
	if err != nil {
		t.Skip("FFmpeg 不可用")
	}
	source := filepath.Join(t.TempDir(), "silent.mp4")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=s=64x64:r=10",
		"-t", "1", "-an", "-c:v", "mpeg4", source).CombinedOutput(); err != nil {
		t.Fatalf("生成无声 MP4: %v %s", err, out)
	}
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		cancel bool
		count  int
	}{
		{name: "单项失败后继续", count: 2},
		{name: "取消剩余任务", cancel: true, count: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			touched := make(chan string, 4)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				touched <- r.URL.Path
				if r.URL.Path == "/201" || test.cancel && r.URL.Path == "/202" {
					if test.cancel {
						<-r.Context().Done()
					} else {
						http.NotFound(w, r)
					}
					return
				}
				http.ServeContent(w, r, "silent.mp4", time.Time{}, bytes.NewReader(original))
			}))
			defer server.Close()
			cred, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("twitter-desktop"))
			if err != nil {
				t.Fatal(err)
			}
			const post = "https://x.com/i/web/status/100"
			const taskID = "1234567890abcdef1234567890abcdef"
			media := &extractor.MediaInfo{ID: "100", SiteID: "twitter"}
			params := DownloadParams{URL: post, OutputDir: t.TempDir(), VideoID: -1, AudioID: -1, Mode: "complete", TaskID: taskID}
			for _, id := range []string{"200", "201", "202"} {
				sel := mediacore.MediaSelection{PostID: "100", MediaID: id, StreamKey: "100:" + id + ":http-500"}
				params.MediaSelections = append(params.MediaSelections, sel)
				media.MediaItems = append(media.MediaItems, extractor.MediaItem{
					ID: id, PostID: "100", SourceURL: post, Title: id,
					ProgressiveStreams: []extractor.VideoStream{
						{StreamKey: sel.StreamKey, URL: server.URL + "/" + id, Size: int64(len(original)), Animated: id == "200"},
					},
				})
			}
			crossed := params.MediaSelections[0]
			crossed.StreamKey = params.MediaSelections[1].StreamKey
			if _, _, err := mediacore.MatchSelection("twitter", media, crossed); err == nil {
				t.Fatal("接受了其他媒体的画质键")
			}
			fixture := &twitterBatchFixture{media: media}
			reg := extractor.NewRegistry()
			reg.Register(fixture)
			svc := &DesktopService{registry: reg, credService: cred, historyDir: t.TempDir()}
			if err := svc.StartDownload(params); err != nil {
				t.Fatal(err)
			}
			defer svc.CancelDownload(params.TaskID)
			if test.cancel {
				// 先等已发布输出，剩余请求可能已与第一项同时开始。
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				for {
					history, _ := svc.DownloadHistory()
					if len(history) > 0 {
						break
					}
					select {
					case <-ctx.Done():
						t.Fatal("第一项未发布")
					case <-time.After(15 * time.Millisecond):
					}
				}
				if !svc.hasActiveDownload() || svc.StartDownload(params) == nil {
					t.Fatal("批次下载期间接受了重复任务标识")
				}
				_ = svc.CancelDownload(params.TaskID)
			}
			svc.waitDownloadStopped(10 * time.Second)
			if svc.hasActiveDownload() || fixture.calls.Load() != 1 {
				t.Fatal("整组任务未共享一次活动状态和解析")
			}
			history, err := svc.DownloadHistory()
			if err != nil || len(history) != test.count {
				t.Fatalf("独立历史记录数量不符: %+v, %v", history, err)
			}
			if history[0].ID != taskID+"-200" {
				t.Fatal("下载历史未保持媒体次序")
			}
			sawAnimated := false
			for _, rec := range history {
				sawAnimated = sawAnimated || rec.ID == taskID+"-200" && rec.Animated
				if rec.Thumbnail != rec.ID+".jpg" {
					t.Fatalf("X MP4 缺少本地抽帧缩略图：%+v", rec)
				}
				saved, err := os.ReadFile(rec.FinalPath)
				if err != nil || !bytes.Equal(saved, original) {
					t.Fatalf("无声 MP4 没有原样保存: %v", err)
				}
			}
			if !sawAnimated {
				t.Fatalf("未保留动图身份: %+v", history)
			}
		})
	}
}

func TestBlueskyCollectionSelectionIdentity(t *testing.T) {
	const postID = "at://did:plc:z72i7hdynmk6r22z27h6tvur/app.bsky.feed.post/test"
	const blob = "bafkreih7qpo7ef7hhtm7ehi7paimlieddrn5argpq4eayz6teez2qbsr7m"
	first := mediacore.MediaSelection{PostID: postID, MediaID: "1-" + blob, StreamKey: "1-" + blob + ":blob"}
	second := mediacore.MediaSelection{PostID: postID, MediaID: "2-" + blob, StreamKey: "2-" + blob + ":cdn"}
	media := &extractor.MediaInfo{SiteID: "bluesky", ID: postID}
	for _, sel := range []mediacore.MediaSelection{first, second} {
		media.MediaItems = append(media.MediaItems, extractor.MediaItem{ID: sel.MediaID, PostID: postID,
			ProgressiveStreams: []extractor.VideoStream{{StreamKey: sel.StreamKey, URL: "https://media.example.com/blob"}}})
	}
	if err := mediacore.ValidateSelections([]mediacore.MediaSelection{first, second}, "bluesky"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mediacore.MatchSelection("bluesky", media, first); err != nil {
		t.Fatal(err)
	}
	wrong := first
	wrong.StreamKey = second.StreamKey
	if _, _, err := mediacore.MatchSelection("bluesky", media, wrong); err == nil {
		t.Fatal("接受了其他图片的规格键")
	}
	wrong = first
	wrong.PostID += "another"
	if _, _, err := mediacore.MatchSelection("bluesky", media, wrong); err == nil {
		t.Fatal("接受了其他帖子的媒体")
	}
	if mediacore.ValidateSelections([]mediacore.MediaSelection{first, first}, "bluesky") == nil {
		t.Fatal("接受了重复的媒体选择")
	}
}

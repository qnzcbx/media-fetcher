package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"media-fetcher/core/extractor"
)

func TestDownloadMediaPlanImage(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 35, 35, 95))); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oversized":
			w.Header().Set("Content-Length", strconv.Itoa((24<<20)+1))
		case "/truncated":
			_, _ = w.Write(pngData.Bytes()[:40])
		default:
			_, _ = w.Write(pngData.Bytes())
		}
	}))
	defer server.Close()
	plan := extractor.MediaDownloadPlan{Kind: extractor.DownloadImage, Main: extractor.MediaDownloadTrack{
		URL: server.URL + "/image.mp4", Width: 35, Height: 60,
	}}
	dir := t.TempDir()
	if path, format, err := DownloadMediaPlan(context.Background(), server.Client(), plan, dir, "", nil); err != nil || path == "" || format != "png" {
		t.Fatalf("实际图片格式识别失败：%s，%v", format, err)
	}
	t.Run("可选图片前缀校验", func(t *testing.T) {
		signed := plan
		signed.Main.PrefixBytes = 32
		signed.Main.PrefixHash = fmt.Sprintf("%x", sha256.Sum256(pngData.Bytes()[:32]))
		if path, format, err := DownloadMediaPlan(context.Background(), server.Client(), signed, t.TempDir(), "", nil); err != nil || path == "" || format != "png" {
			t.Fatalf("有效前缀影响了图片解码：%s，%v", format, err)
		}
		signed.Main.PrefixBytes++
		path, format, err := DownloadMediaPlan(context.Background(), server.Client(), signed, t.TempDir(), "", nil)
		if path != "" || format != "" || !errors.Is(err, extractor.ErrResourceExpired) {
			t.Fatalf("前缀校验失配时返回了可发布结果：%q，%q，%v", path, format, err)
		}
	})
	for _, test := range []struct {
		name string
		kind extractor.MediaDownloadKind
		path string
		size int64
		w    int
		want error
	}{
		{"尺寸不符", extractor.DownloadImage, "/image.mp4", 0, 36, nil},
		{"残缺图片", extractor.DownloadImage, "/truncated", 0, 35, nil},
		{"图片冒充视频", extractor.DownloadSilent, "/image.mp4", 0, 35, nil},
		{"传输长度不符", extractor.DownloadImage, "/image.mp4", int64(pngData.Len() + 1), 35, ErrIncompleteDownload},
		{"远端响应超出大小限制", extractor.DownloadImage, "/oversized", 0, 35, ErrIncompleteDownload},
		{"已知大小超限的 Range 轨道", extractor.DownloadImage, "/image.mp4", (24 << 20) + 1, 35, extractor.ErrUnsupportedMedia},
	} {
		t.Run(test.name, func(t *testing.T) {
			bad := plan
			bad.Kind, bad.Main.URL, bad.Main.Width, bad.Main.Size = test.kind, server.URL+test.path, test.w, test.size
			bad.Main.Range = test.size > 24<<20
			path, format, err := DownloadMediaPlan(context.Background(), server.Client(), bad, t.TempDir(), "", nil)
			if err == nil || path != "" || format != "" || test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("异常媒体校验结果有误：%q，%q，%v", path, format, err)
			}
		})
	}
	t.Run("传输取消", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		dir := t.TempDir()
		path, _, err := DownloadMediaPlan(ctx, server.Client(), plan, dir, "", func(string, int64, int64, int64, int64) { cancel() })
		remaining, readErr := os.ReadDir(dir)
		if path != "" || !errors.Is(err, context.Canceled) || readErr != nil || len(remaining) != 0 {
			t.Fatalf("取消后有输出或残留文件：%s，%v，%v，%v", path, err, remaining, readErr)
		}
	})
}

func TestDownloadMediaPlanMP4(t *testing.T) {
	ff, err := FindFFmpeg()
	if err != nil {
		t.Skip("FFmpeg 不可用")
	}
	dir := t.TempDir()
	video := filepath.Join(dir, "video.mp4")
	audio := filepath.Join(dir, "audio.m4a")
	progressive := filepath.Join(dir, "progressive.mp4")
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(ff, append([]string{"-v", "error"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("生成 MP4 测试夹具失败：%v，%s", err, out)
		}
	}
	run("-f", "lavfi", "-i", "color=s=64x64:r=10", "-t", "1", "-an", "-c:v", selectTestH264Encoder(t, ff), video)
	run("-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "1", "-vn", "-c:a", "aac", audio)
	run("-i", video, "-i", audio, "-c", "copy", progressive)
	server := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer server.Close()
	base := extractor.MediaDownloadPlan{Main: extractor.MediaDownloadTrack{
		URL: server.URL + "/video.mp4", Codec: "avc1", Width: 64, Height: 64,
	}}
	for _, test := range []struct {
		name, video, audio string
		kind               extractor.MediaDownloadKind
		wantAudio, wantErr bool
	}{
		{"无声视频", "/video.mp4", "", extractor.DownloadSilent, false, false},
		{"完整有声视频", "/progressive.mp4", "", extractor.DownloadProgressive, true, false},
		{"独立轨道无损封装", "/video.mp4", "/audio.m4a", extractor.DownloadMux, true, false},
		{"有声计划缺少音轨", "/video.mp4", "", extractor.DownloadProgressive, false, true},
		{"无声计划收到有声文件", "/progressive.mp4", "", extractor.DownloadSilent, false, true},
		{"分离音轨响应带视频", "/video.mp4", "/progressive.mp4", extractor.DownloadMux, false, true},
		{"分离音轨下载失败", "/video.mp4", "/missing.m4a", extractor.DownloadMux, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan := base
			plan.Kind, plan.Main.URL = test.kind, server.URL+test.video
			if test.audio != "" {
				plan.Audio = extractor.MediaDownloadTrack{URL: server.URL + test.audio, Codec: "mp4a.40.2"}
			}
			var stages []string
			path, format, err := DownloadMediaPlan(context.Background(), server.Client(), plan, t.TempDir(), "", func(stage string, _, _, _, _ int64) {
				if len(stages) == 0 || stages[len(stages)-1] != stage {
					stages = append(stages, stage)
				}
			})
			if test.wantErr {
				if err == nil || path != "" || format != "" {
					t.Fatalf("计划返回了无效文件：%q，%q，%v", path, format, err)
				}
				return
			}
			if err != nil || format != "mp4" {
				t.Fatalf("媒体计划执行失败：%q，%v", format, err)
			}
			info, err := ProbeMedia(context.Background(), path)
			if err != nil || firstStreamCodec(info, "video") != "h264" ||
				(firstStreamCodec(info, "audio") == "aac") != test.wantAudio {
				t.Fatalf("输出轨道不符：%+v，%v", info, err)
			}
			if test.kind == extractor.DownloadMux && !reflect.DeepEqual(stages, []string{"video", "audio", "muxing"}) {
				t.Fatalf("分离轨道阶段不符：%v", stages)
			}
		})
	}
}

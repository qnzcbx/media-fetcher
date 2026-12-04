package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/instagram"
)

type offlineExtractor struct{ base string }

func (offlineExtractor) SiteID() string      { return "lofter" }
func (offlineExtractor) Match(u string) bool { return strings.HasPrefix(u, "https://fixture.invalid/") }
func (e offlineExtractor) Extract(_ context.Context, u string, _ extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	media := &extractor.MediaInfo{SiteID: e.SiteID(), ID: "fixture", Title: "clip"}
	audio := "/audio"
	switch strings.TrimPrefix(u, "https://fixture.invalid/") {
	case "parse-error":
		return nil, errors.New("离线解析失败")
	case "images", "partial", "all-fail":
		kind := strings.TrimPrefix(u, "https://fixture.invalid/")
		first, second := "/image", "/image"
		if kind != "images" {
			second = "/missing"
		}
		if kind == "all-fail" {
			first = "/missing"
		}
		media.Images = []extractor.ImageItem{
			{Index: 1, Filename: "one.png", URL: e.base + first},
			{Index: 2, Filename: "two.png", URL: e.base + second},
		}
		return media, nil
	case "audio-error":
		audio = "/missing"
	case "mux-error":
		audio = "/broken"
	case "publish-error":
		audio = "/remove-output-dir"
	case "cancel":
		audio = "/block"
	}
	media.VideoStreams = []extractor.VideoStream{{Codec: "mpeg4", URL: e.base + "/video"}}
	media.AudioStreams = []extractor.AudioStream{{Codec: "aac", URL: e.base + audio}}
	return media, nil
}

// 在子进程中执行与 main 相同的命令分发，只替换解析器输入。
func TestCLIProcess(t *testing.T) {
	if os.Getenv("MFETCH_TEST_CLI") != "1" {
		return
	}
	at := slices.Index(os.Args, "--")
	if at < 0 {
		t.Fatal("缺少子进程参数")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	if os.Getenv("MFETCH_TEST_CANCEL") == "1" {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			cancel()
		}()
	}
	code := run(ctx, os.Args[at+1:], func(*auth.CredentialService) *extractor.Registry {
		reg := extractor.NewRegistry()
		reg.Register(offlineExtractor{os.Getenv("MFETCH_TEST_MEDIA")})
		return reg
	})
	cancel()
	os.Exit(code)
}

func TestCLIOfflineDownload(t *testing.T) {
	video, audio := makeOfflineTracks(t)
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	blocked := make(chan struct{}, 1)
	removeOutput := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/video":
			_, _ = w.Write(video)
		case "/audio":
			_, _ = w.Write(audio)
		case "/remove-output-dir":
			// 此服务器忽略 Range，只在完整 GET 时模拟下载目录失效。
			if r.Header.Get("Range") == "" {
				select {
				case dir := <-removeOutput:
					if err := os.Remove(dir); err != nil {
						t.Error(err)
						http.Error(w, "夹具无法移除空目录", http.StatusInternalServerError)
						return
					}
				case <-r.Context().Done():
					return
				}
			}
			_, _ = w.Write(audio)
		case "/image":
			_, _ = w.Write(pngBytes.Bytes())
		case "/broken":
			_, _ = io.WriteString(w, "不是音频")
		case "/block":
			blocked <- struct{}{}
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	for _, test := range []struct {
		name, target, existing, published string
		flags, trackTypes                 []string
		code                              int
		message                           string
	}{
		{name: "双轨顺延", target: "tracks", existing: "clip.mp4", published: "clip (1).mp4", trackTypes: []string{"video", "audio"}},
		{name: "仅视频顺延", target: "tracks", flags: []string{"-video-only"}, existing: "clip.mp4", published: "clip (1).mp4", trackTypes: []string{"video"}},
		{name: "仅音频顺延", target: "tracks", flags: []string{"-audio-only", "-audio-format", "m4a"}, existing: "clip.m4a", published: "clip (1).m4a", trackTypes: []string{"audio"}},
		{name: "图片顺延", target: "images", existing: "fixture_one.png", published: "fixture_one (1).png"},
		{name: "音轨失败", target: "audio-error", code: 1, message: "音频下载失败"},
		{name: "封装失败", target: "mux-error", existing: "clip.mp4", code: 1, message: "合并失败"},
		{name: "发布目录失效", target: "publish-error", code: 1, message: "文件发布失败"},
		{name: "取消", target: "cancel", code: 1, message: "操作已取消"},
		{name: "图集部分成功", target: "partial", published: "fixture_one.png", code: 1, message: "成功 1 项，失败 1 项"},
		{name: "图集全失败", target: "all-fail", code: 1, message: "成功 0 项，失败 2 项"},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := t.TempDir()
			original := []byte("已有用户文件")
			if test.existing != "" {
				if err := os.WriteFile(filepath.Join(output, test.existing), original, 0600); err != nil {
					t.Fatal(err)
				}
			}
			args := append([]string{"download", "-output", output, "-video", "0", "-audio", "0"}, test.flags...)
			args = append(args, "https://fixture.invalid/"+test.target)
			var waitForCancel <-chan struct{}
			if test.target == "cancel" {
				waitForCancel = blocked
			}
			if test.target == "publish-error" {
				removeOutput <- output
			}
			log := runCLIProcess(t, args, server.URL, test.code, waitForCancel)
			if !strings.Contains(log, test.message) {
				t.Fatalf("输出缺少 %q：%s", test.message, log)
			}
			var expected []string
			if test.existing != "" {
				expected = append(expected, test.existing)
				got, err := os.ReadFile(filepath.Join(output, test.existing))
				if err != nil || sha256.Sum256(got) != sha256.Sum256(original) {
					t.Fatalf("原文件已变化：%v", err)
				}
			}
			if test.published != "" {
				expected = append(expected, test.published)
				final := filepath.Join(output, test.published)
				if !strings.Contains(log, final) {
					t.Fatalf("未报告实际路径 %s：%s", final, log)
				}
				if len(test.trackTypes) != 0 {
					probe, err := downloader.ProbeMedia(context.Background(), final)
					if err != nil {
						t.Fatal(err)
					}
					var types []string
					for _, stream := range probe.Streams {
						types = append(types, stream.Type)
					}
					if probe.Seconds() <= 0 || !slices.Equal(types, test.trackTypes) {
						t.Fatalf("输出轨道或时长异常：%+v", probe)
					}
				} else {
					got, err := os.ReadFile(final)
					if err != nil || !bytes.Equal(got, pngBytes.Bytes()) {
						t.Fatalf("图片内容无效：%v", err)
					}
				}
			}
			if test.target == "images" {
				expected = append(expected, "fixture_two.png")
			}
			if test.target == "publish-error" {
				if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("失效的输出目录被重新创建：%v", err)
				}
				return
			}
			checkCLIEntries(t, output, expected)
		})
	}
}

func TestCLIExitCodes(t *testing.T) {
	for _, test := range []struct {
		args []string
		code int
	}{
		{[]string{"download"}, 1}, {[]string{"download", "not-a-url"}, 1},
		{[]string{"download", "-unknown"}, 1}, {[]string{"download", "https://fixture.invalid/parse-error"}, 1},
		{[]string{"extract"}, 1}, {[]string{"extract", "https://fixture.invalid/parse-error"}, 1},
		{[]string{"download", "--help"}, 0}, {[]string{"help"}, 0}, {[]string{"version"}, 0},
	} {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			runCLIProcess(t, test.args, "", test.code, nil)
		})
	}
}

func TestCLICollectionPartialAndTotalFailure(t *testing.T) {
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	for _, success := range []bool{true, false} {
		t.Run(fmt.Sprintf("first item succeeds=%t", success), func(t *testing.T) {
			work, dest := t.TempDir(), t.TempDir()
			for _, name := range []string{"TEMP", "TMP", "TMPDIR"} {
				t.Setenv(name, work)
			}
			sentinel := []byte("已有图片")
			original := filepath.Join(dest, "one.png")
			if err := os.WriteFile(original, sentinel, 0600); err != nil {
				t.Fatal(err)
			}
			items := []extractor.MediaItem{{Title: "one"}, {Title: "two"}}
			for i := range items {
				items[i].ProgressiveStreams = []extractor.VideoStream{{StreamKey: "selected", Container: "png"}}
			}
			var order []string
			download := func(_ context.Context, item extractor.MediaItem, stream extractor.VideoStream, dir string, _ downloader.MediaPlanProgress) (string, string, error) {
				order = append(order, item.Title)
				if stream.StreamKey != "selected" {
					t.Fatal("下载规格发生变化")
				}
				if !success || item.Title == "two" {
					return "", "", errors.New("模拟集合单项失败")
				}
				file := filepath.Join(dir, "source.png")
				return file, "png", os.WriteFile(file, imageData.Bytes(), 0600)
			}
			ctx := context.Background()
			err := downloadBatch(ctx, len(items), func(i int) error {
				return downloadCollectionItem(ctx, instagram.SiteID, nil, items[i], dest, "complete", "", -1, "selected", download)
			})
			if err == nil || !slices.Equal(order, []string{"one", "two"}) {
				t.Fatalf("集合执行结果 = %v，顺序 = %v", err, order)
			}
			got, err := os.ReadFile(original)
			if err != nil || !bytes.Equal(got, sentinel) {
				t.Fatalf("已有集合图片已变化：%v", err)
			}
			expected := []string{"one.png"}
			if success {
				expected = append(expected, "one (1).png")
				got, err := os.ReadFile(filepath.Join(dest, "one (1).png"))
				if err != nil || !bytes.Equal(got, imageData.Bytes()) {
					t.Fatalf("已发布的图片未保留：%v", err)
				}
			}
			checkCLIEntries(t, dest, expected)
			checkCLIEntries(t, work, nil)
		})
	}
}

func runCLIProcess(t *testing.T, args []string, base string, wantCode int, beforeCancel <-chan struct{}) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	temp, app := t.TempDir(), t.TempDir()
	cmd := exec.CommandContext(ctx, exe, append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), "MFETCH_TEST_CLI=1", "MFETCH_TEST_MEDIA="+base,
		"APPDATA="+app, "LOCALAPPDATA="+app, "XDG_CONFIG_HOME="+app,
		"TEMP="+temp, "TMP="+temp, "TMPDIR="+temp, "NO_PROXY=127.0.0.1",
		"HTTP_PROXY=http://127.0.0.1:9", "HTTPS_PROXY=http://127.0.0.1:9")
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if beforeCancel != nil {
		cmd.Env = append(cmd.Env, "MFETCH_TEST_CANCEL=1")
		stdin, pipeErr := cmd.StdinPipe()
		if pipeErr != nil {
			t.Fatal(pipeErr)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-beforeCancel:
			_ = stdin.Close()
		case <-ctx.Done():
			_ = stdin.Close()
			_ = cmd.Wait()
			t.Fatal("取消前未到达音轨请求")
		}
		err = cmd.Wait()
	} else {
		err = cmd.Run()
	}
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	if code != wantCode {
		t.Fatalf("退出码 = %d，期望 %d：%s", code, wantCode, output.String())
	}
	checkCLIEntries(t, temp, nil)
	return output.String()
}

func checkCLIEntries(t *testing.T, dir string, expected []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(expected)
	if !slices.Equal(names, expected) {
		t.Fatalf("%s 中的文件 = %v，期望 %v", dir, names, expected)
	}
}

func makeOfflineTracks(t *testing.T) ([]byte, []byte) {
	t.Helper()
	ffmpeg, err := downloader.FindFFmpeg()
	if err != nil {
		t.Skipf("FFmpeg 与 ffprobe 不可用：%v", err)
	}
	dir := t.TempDir()
	makeTrack := func(name, input, codecFlag, codec string) []byte {
		path := filepath.Join(dir, name)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", input, codecFlag, codec, path).CombinedOutput(); err != nil {
			t.Fatal(fmt.Errorf("生成 %s: %w: %s", name, err, out))
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	return makeTrack("video.mp4", "color=s=64x64:r=5:d=1", "-c:v", "mpeg4"),
		makeTrack("audio.m4a", "sine=frequency=440:duration=1", "-c:a", "aac")
}

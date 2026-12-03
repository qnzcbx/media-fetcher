package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"media-fetcher/core/downloader"
)

type fileDetails struct {
	Format  string   `json:"format"`
	Bytes   int64    `json:"bytes"`
	Width   int      `json:"width"`
	Height  int      `json:"height"`
	Seconds float64  `json:"duration_seconds,omitempty"`
	FPS     string   `json:"frame_rate,omitempty"`
	Video   string   `json:"video_codec,omitempty"`
	Audio   []string `json:"audio_codecs,omitempty"`
	SHA256  string   `json:"sha256"`
}

func verifyItem(ctx context.Context, source *url.URL, entry *item) error {
	if len(entry.Candidates) == 0 || len(entry.Candidates) > 24 {
		return errors.New("no_candidates: 没有直连候选或候选数量超出实验上限")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	work, err := os.MkdirTemp("", "mfetch-instagram-poc-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	client := &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 || !allowedCDN(req.URL) {
				return errors.New("redirect_blocked: CDN 跳转超出允许范围")
			}
			return nil
		},
	}
	d := downloader.New(client)
	limit := int64(12 << 20)
	if entry.Kind == "video" {
		limit = 80 << 20
	}
	for i := range entry.Candidates {
		if ctx.Err() != nil {
			break
		}
		variant := &entry.Candidates[i]
		filename, err := d.Download(ctx, nil, variant.address, downloader.DownloadOptions{
			OutputDir: work, Filename: fmt.Sprintf("candidate-%02d", i+1),
			Referer: source.String(), MaxBytes: limit,
		})
		if err != nil {
			variant.Error = describeDownloadError(err)
			continue
		}
		actual, err := inspectFile(ctx, filename, entry.Kind)
		_ = os.Remove(filename)
		if err != nil {
			variant.Error = err.Error()
			continue
		}
		variant.Actual = &actual
		if entry.Kind == "video" && entry.HasAudio != nil && *entry.HasAudio && len(actual.Audio) == 0 {
			continue
		}
		if entry.Best == 0 || better(actual, *entry.Candidates[entry.Best-1].Actual, entry) {
			entry.Best = i + 1
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if entry.Best == 0 {
		return errors.New("no_verified_candidate: 没有通过完整性校验的候选")
	}
	return nil
}

func describeDownloadError(err error) string {
	switch {
	case errors.Is(err, downloader.ErrInvalidHTTPStatus):
		return err.Error() // 此错误只包含预期和实际 HTTP 状态。
	case errors.Is(err, downloader.ErrIncompleteDownload):
		return "incomplete_download: 文件长度不符、传输中断或超过上限"
	case errors.Is(err, context.DeadlineExceeded):
		return "network_timeout: CDN 请求超时"
	case errors.Is(err, context.Canceled):
		return "canceled: 已取消"
	default:
		return "download_failed: CDN 连接或临时文件写入失败"
	}
}

func better(a, b fileDetails, entry *item) bool {
	if entry.Kind == "image" && entry.Width > 0 && entry.Height > 0 {
		// 同时返回原构图和方形裁切时，优先比较原构图候选。
		matchesSource := func(f fileDetails) bool {
			delta := int64(f.Width)*int64(entry.Height) - int64(f.Height)*int64(entry.Width)
			tolerance := 2 * int64(max(entry.Width, entry.Height))
			return delta >= -tolerance && delta <= tolerance
		}
		if aFull, bFull := matchesSource(a), matchesSource(b); aFull != bFull {
			return aFull
		}
	}
	if (len(a.Audio) > 0) != (len(b.Audio) > 0) {
		return len(a.Audio) > 0
	}
	if min(a.Width, a.Height) != min(b.Width, b.Height) {
		return min(a.Width, a.Height) > min(b.Width, b.Height)
	}
	return int64(a.Width)*int64(a.Height) > int64(b.Width)*int64(b.Height)
}

func inspectFile(ctx context.Context, filename, kind string) (fileDetails, error) {
	f, err := os.Open(filename)
	if err != nil {
		return fileDetails{}, errors.New("invalid_file: 无法打开候选文件")
	}
	defer f.Close()
	out := fileDetails{}
	if kind == "image" {
		cfg, _, err := image.DecodeConfig(f)
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 32_000_000 {
			return out, errors.New("invalid_image: 文件无法识别或像素数超过上限")
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return out, errors.New("invalid_file: 无法读取图片")
		}
		decoded, format, err := image.Decode(f)
		if err != nil {
			return out, errors.New("invalid_image: 图片解码失败")
		}
		out.Format, out.Width, out.Height = format, decoded.Bounds().Dx(), decoded.Bounds().Dy()
	} else {
		var prefix [12]byte
		if _, err := io.ReadFull(f, prefix[:]); err != nil || string(prefix[4:8]) != "ftyp" {
			return out, errors.New("invalid_video: 文件没有 ISO BMFF 标识")
		}
		probe, err := downloader.ProbeMedia(ctx, filename)
		if err != nil || !strings.Contains(","+probe.Format.Name+",", ",mp4,") {
			return out, errors.New("invalid_video: ffprobe 无法确认 MP4 容器")
		}
		for _, stream := range probe.Streams {
			switch stream.Type {
			case "video":
				out.Width, out.Height, out.Video, out.FPS = stream.Width, stream.Height, stream.Codec, stream.FrameRate
			case "audio":
				out.Audio = append(out.Audio, stream.Codec)
			}
		}
		if out.Width < 1 || out.Height < 1 || out.Video == "" || probe.Seconds() <= 0 {
			return out, errors.New("invalid_video: 文件缺少有效视频轨或时长")
		}
		out.Format, out.Seconds = "mp4", probe.Seconds()
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return out, errors.New("invalid_file: 无法重读候选文件")
	}
	hash := sha256.New()
	out.Bytes, err = io.Copy(hash, f)
	if err != nil {
		return out, errors.New("invalid_file: 校验候选文件失败")
	}
	out.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return out, nil
}

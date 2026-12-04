package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"
	"media-fetcher/core/extractor"
)

type MediaPlanProgress func(stage string, bytes, total, overallBytes, overallTotal int64)
type MediaPlanDownload func(context.Context, extractor.MediaItem, extractor.VideoStream, string, MediaPlanProgress) (string, string, error)

// DownloadMediaPlan 下载并校验媒体所需的实际轨道，文件保留在任务临时目录。
func DownloadMediaPlan(ctx context.Context, client *http.Client, plan extractor.MediaDownloadPlan, dir, referer string, report MediaPlanProgress) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	limit := int64(500 << 20)
	switch plan.Kind {
	case extractor.DownloadImage:
		limit = 24 << 20
	case extractor.DownloadProgressive, extractor.DownloadSilent, extractor.DownloadMux:
	default:
		return "", "", extractor.ErrUnsupportedMedia
	}
	total := int64(-1)
	if plan.Main.Size > 0 && (plan.Kind != extractor.DownloadMux || plan.Audio.Size > 0) {
		total = plan.Main.Size + plan.Audio.Size
	}
	var finished int64
	d := New(client)
	fetch := func(t extractor.MediaDownloadTrack, stage, filename string) (string, error) {
		if t.URL == "" || t.Size > limit {
			return "", extractor.ErrUnsupportedMedia
		}
		options := DownloadOptions{OutputDir: dir, Filename: filename, Referer: referer, ExpectedSize: t.Size, MaxBytes: limit, Resume: PersistentWorkspace(ctx)}
		if t.Range && t.Size > 0 {
			options.ChunkSize = 2 << 20
			options.MaxRetries = 1
		}
		if report != nil {
			options.OnProgress = func(n, size int64) { report(stage, n, size, finished+n, total) }
		}
		path, err := d.Download(ctx, nil, t.URL, options)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if t.Size > 0 && info.Size() != t.Size {
			return "", ErrIncompleteDownload
		}
		finished += info.Size()
		return path, nil
	}
	stage := "video"
	if plan.Kind == extractor.DownloadImage {
		stage = "images"
	}
	main, err := fetch(plan.Main, stage, "primary")
	if err != nil {
		return "", "", err
	}
	if plan.Kind == extractor.DownloadImage {
		format, err := checkImage(main, plan.Main)
		if err != nil {
			return "", "", err
		}
		return main, format, nil
	}
	if err := checkMP4(ctx, main, plan.Main, 1, plan.Kind == extractor.DownloadProgressive); err != nil {
		return "", "", err
	}
	switch plan.Kind {
	case extractor.DownloadProgressive, extractor.DownloadSilent:
		return main, "mp4", nil
	case extractor.DownloadMux:
		audio, err := fetch(plan.Audio, "audio", "audio")
		if err != nil {
			return "", "", err
		}
		if err = checkMP4(ctx, audio, plan.Audio, 0, true); err != nil {
			return "", "", err
		}
		if report != nil {
			report("muxing", 0, 0, finished, total)
		}
		out := filepath.Join(dir, "merged.mp4")
		if err = MuxVideoAudio(ctx, "", main, audio, out); err != nil {
			return "", "", err
		}
		return out, "mp4", nil
	default:
		return "", "", extractor.ErrUnsupportedMedia
	}
}

// checkTrackPrefix 校验探测时记录的文件前缀，不改变后续解码的读取位置。
func checkTrackPrefix(file io.ReaderAt, track extractor.MediaDownloadTrack) error {
	if track.PrefixBytes == 0 && track.PrefixHash == "" {
		return nil
	}
	if track.PrefixBytes <= 0 {
		return extractor.ErrResourceExpired
	}
	length := int64(track.PrefixBytes)
	h := sha256.New()
	n, err := io.Copy(h, io.NewSectionReader(file, 0, length))
	if err != nil || n != length || hex.EncodeToString(h.Sum(nil)) != track.PrefixHash {
		return extractor.ErrResourceExpired
	}
	return nil
}

func checkImage(path string, track extractor.MediaDownloadTrack) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := checkTrackPrefix(f, track); err != nil {
		return "", err
	}
	cfg, format, err := image.DecodeConfig(f)
	if err != nil || cfg.Width != track.Width || cfg.Height != track.Height || int64(cfg.Width)*int64(cfg.Height) > 32_000_000 {
		return "", errors.New("图片内容与所选分辨率不一致")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if _, _, err = image.Decode(f); err != nil {
		return "", errors.New("图片解码失败")
	}
	if format == "jpeg" {
		format = "jpg"
	}
	return format, nil
}

func checkMP4(ctx context.Context, path string, track extractor.MediaDownloadTrack, videoCount int, hasAudio bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	var magic [12]byte
	_, err = io.ReadFull(f, magic[:])
	if err != nil || string(magic[4:8]) != "ftyp" {
		f.Close()
		return errors.New("下载文件不是 MP4 轨道")
	}
	err = checkTrackPrefix(f, track)
	f.Close()
	if err != nil {
		return err
	}
	info, err := ProbeMedia(ctx, path)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || info.Seconds() <= 0 || !strings.Contains(","+info.Format.Name+",", ",mp4,") {
		return errors.New("无法验证 MP4 轨道和时长")
	}
	vid, aud := 0, 0
	for _, s := range info.Streams {
		switch s.Type {
		case "video":
			vid++
			if s.Width != track.Width || s.Height != track.Height || NormalizeVideoCodec(s.Codec) != NormalizeVideoCodec(track.Codec) {
				return errors.New("视频轨与所选分辨率或编码不一致")
			}
		case "audio":
			aud++
			if videoCount == 0 && NormalizeAudioCodec(s.Codec) != NormalizeAudioCodec(track.Codec) {
				return errors.New("音频轨与所选编码不一致")
			}
		}
	}
	if vid != videoCount || (aud > 0) != hasAudio {
		return errors.New("文件的音视频轨道与所选规格不一致")
	}
	return nil
}

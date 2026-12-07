package downloader

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	coreruntime "media-fetcher/core/runtime"
)

// ExtractVideoFrame 从已发布的本地视频读取一帧 PNG，仅供生成缩略图。
func ExtractVideoFrame(ctx context.Context, path string, edge int) ([]byte, error) {
	bin, err := FindFFmpeg()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	scale := fmt.Sprintf("scale=w='min(%d,iw)':h='min(%d,ih)':force_original_aspect_ratio=decrease:reset_sar=1", edge, edge)
	extract := func(filter string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, bin, "-nostdin", "-v", "error",
			"-protocol_whitelist", "file", "-format_whitelist", "mov,matroska,webm",
			"-max_pixels", "33554432", "-threads", "2", "-t", "3", "-i", path,
			"-map", "0:V:0", "-filter_threads", "1", "-vf", filter,
			"-frames:v", "1", "-threads", "1", "-c:v", "png", "-f", "image2pipe", "pipe:1")
		coreruntime.HideWindow(cmd)
		release, err := LimitProcessing(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
		return cmd.Output()
	}

	// 先在前三秒寻找非黑画面，没有合适画面时保留有效的第一帧。
	data, err := extract(scale + ",blackframe=amount=0:threshold=24,metadata=mode=select:key=lavfi.blackframe.pblack:value=98:function=less")
	// 随包构建没有 blackframe，可用亮度统计继续避开黑色片头。
	if ctx.Err() == nil && missingThumbnailFilter(err, "blackframe") {
		data, err = extract(scale + ",signalstats,metadata=mode=select:key=lavfi.signalstats.YAVG:value=24:function=greater")
	}
	if ctx.Err() == nil && (err == nil && len(data) == 0 || missingThumbnailFilter(err, "signalstats") || missingThumbnailFilter(err, "metadata")) {
		data, err = extract(scale)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("视频没有可用画面")
	}
	return data, nil
}

func missingThumbnailFilter(err error, name string) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}
	return strings.Contains(string(exit.Stderr), "No such filter: '"+name+"'")
}

// RenderHEICToJPEG 使用随包 FFmpeg 在内存中将本地 HEIC/HEIF 静态图像解码为 JPEG 字节流，
// 仅供桌面端应用内查看与缩略图展示，绝不修改磁盘上的原始 .heic/.heif 文件。
// 注意：
// 1. 故意不指定 -map 0:v:0，以便 FFmpeg 自动合成 HEIC 分块图（Tile Grid stream_group）的主画面；
// 2. 故意不附加简单滤镜 -vf，因为 FFmpeg 9.x 的 Tile Grid 合成使用内部复杂滤镜图，同时附加 -vf 会报 Invalid argument；
//    缩略图场景由调用方 makeThumbnail 在 Go 侧缩放，大图查看由 WebView2 直接渲染原分辨率 JPEG。
func RenderHEICToJPEG(ctx context.Context, path string, _ int) ([]byte, error) {
	bin, err := FindFFmpeg()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	args := []string{
		"-nostdin", "-v", "error",
		"-protocol_whitelist", "file",
		"-format_whitelist", "mov",
		"-max_pixels", "67108864",
		"-threads", "2",
		"-i", path,
		"-frames:v", "1",
		"-c:v", "mjpeg",
		"-pix_fmt", "yuvj420p",
		"-q:v", "2",
		"-f", "image2pipe",
		"pipe:1",
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	coreruntime.HideWindow(cmd)
	release, err := LimitProcessing(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	data, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("HEIC 图像解码失败: %w", err)
	}
	if len(data) < 3 || data[0] != 0xFF || data[1] != 0xD8 || data[2] != 0xFF {
		return nil, errors.New("HEIC 解码输出非有效 JPEG 画面")
	}
	return data, nil
}

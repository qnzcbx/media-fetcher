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

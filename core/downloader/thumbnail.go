package downloader

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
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
		return cmd.Output()
	}

	// 先在前三秒寻找非黑画面，没有合适画面时保留有效的第一帧。
	data, err := extract(scale + ",blackframe=amount=0:threshold=24,metadata=mode=select:key=lavfi.blackframe.pblack:value=98:function=less")
	if err == nil && len(data) == 0 {
		data, err = extract(scale)
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("视频没有可用画面")
	}
	return data, nil
}

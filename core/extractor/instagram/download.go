package instagram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

// DownloadBatch 在一个顺序批次中共用链接刷新和补充解析。
type DownloadBatch struct {
	ext           *Extractor
	source        string
	client        *http.Client
	refreshed     bool
	latest        *extractor.MediaInfo
	refreshErr    error
	supplemented  bool
	tracks        map[string][]dashTrack
	supplementErr error
}

func NewDownloadBatch(ext *Extractor, source string) *DownloadBatch {
	return &DownloadBatch{ext: ext, source: source, client: MediaClient(3 * time.Minute)}
}

func (b *DownloadBatch) Extract(ctx context.Context, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	ext := *b.ext
	ext.supplement = b.supplemental
	return ext.Extract(ctx, b.source, opt)
}

func (b *DownloadBatch) supplemental(ctx context.Context, t target) (map[string][]dashTrack, error) {
	if !b.supplemented {
		b.supplemented = true
		b.tracks, b.supplementErr = b.ext.supplement(ctx, t)
	}
	return b.tracks, b.supplementErr
}

func (b *DownloadBatch) retrieve(ctx context.Context, plan extractor.MediaDownloadPlan, dir string, report downloader.MediaPlanProgress) (string, string, error) {
	for _, track := range []*extractor.MediaDownloadTrack{&plan.Main, &plan.Audio} {
		if track.URL == "" {
			continue
		}
		if !IsMediaURL(track.URL) {
			return "", "", extractor.ErrAPIDenied
		}
		if plan.Kind == extractor.DownloadImage || track.Size > 0 && track.Range {
			continue
		}
		p, err := probePrefix(ctx, b.ext.client, b.source, track.URL, 1024)
		if err == nil {
			if track.Size > 0 && p.total > 0 && track.Size != p.total {
				return "", "", extractor.ErrResourceExpired
			}
			if p.total > 0 {
				track.Size = p.total
			}
			track.Range = p.ranged
		} else if !errors.Is(err, extractor.ErrNetworkFailed) {
			return "", "", err
		}
	}
	path, format, err := downloader.DownloadMediaPlan(ctx, b.client, plan, dir, b.source, report)
	if err == nil || ctx.Err() != nil {
		return path, format, err
	}
	var status *downloader.HTTPStatusError
	if errors.As(err, &status) {
		return "", "", statusError(status.Code)
	}
	if errors.Is(err, extractor.ErrResourceExpired) || errors.Is(err, extractor.ErrAPIDenied) {
		return "", "", err
	}
	if errors.Is(err, downloader.ErrIncompleteDownload) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "", "", fmt.Errorf("%w：Instagram 媒体传输未完成", extractor.ErrNetworkFailed)
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) {
		return "", "", networkError(ctx, err, "下载 Instagram 媒体")
	}
	// 输出路径和已知媒体校验错误只包含本地信息。网络错误统一脱敏。
	if strings.Contains(err.Error(), ": HTTP ") || strings.Contains(err.Error(), ": 流读取") {
		return "", "", networkError(ctx, err, "下载 Instagram 媒体")
	}
	return "", "", err
}

func retryable(err error) bool {
	return errors.Is(err, extractor.ErrNetworkFailed) || errors.Is(err, extractor.ErrResourceExpired)
}

func (b *DownloadBatch) Download(ctx context.Context, item extractor.MediaItem, stream extractor.VideoStream, work string, report downloader.MediaPlanProgress) (string, string, error) {
	plan, ok := item.DownloadPlans[stream.StreamKey]
	if !ok {
		return "", "", extractor.ErrResourceExpired
	}
	run := func(attempt string, p extractor.MediaDownloadPlan) (string, string, error) {
		dir := filepath.Join(work, attempt)
		if err := os.Mkdir(dir, 0700); err != nil {
			return "", "", err
		}
		path, format, err := b.retrieve(ctx, p, dir, report)
		if err == nil && format != stream.Container {
			return "", "", extractor.ErrResourceExpired
		}
		return path, format, err
	}
	path, format, err := run("first", plan)
	if err == nil || ctx.Err() != nil || !retryable(err) {
		return path, format, err
	}
	if !b.refreshed {
		b.refreshed = true
		b.latest, b.refreshErr = b.Extract(ctx, extractor.ExtractOptions{})
	}
	if b.refreshErr != nil {
		return "", "", b.refreshErr
	}
	if b.latest.SiteID != SiteID || b.latest.ID != item.PostID {
		return "", "", extractor.ErrResourceExpired
	}
	var refreshed extractor.MediaItem
	for _, r := range b.latest.MediaItems {
		if r.ID == item.ID && r.PostID == item.PostID {
			refreshed = r
			break
		}
	}
	fresh, exists := refreshed.DownloadPlans[stream.StreamKey]
	if !exists || !sameMediaPlan(plan, fresh) {
		return "", "", fmt.Errorf("%w：Instagram 所选媒体或画质已失效", extractor.ErrResourceExpired)
	}
	path, format, err = run("refreshed", fresh)
	if err == nil || ctx.Err() != nil || !errors.Is(err, extractor.ErrNetworkFailed) || !strings.HasPrefix(stream.StreamKey, "dash:") ||
		!shortcode.MatchString(item.ID) {
		return path, format, err
	}
	t, parseErr := parseURL(b.source)
	if parseErr != nil {
		return "", "", parseErr
	}
	tracks, supplementErr := b.supplemental(ctx, t)
	if supplementErr != nil {
		return "", "", supplementErr
	}
	// 音频状态继承原计划，兜底必须命中完全相同的表示 ID 和媒体项。
	audible := fresh.Kind == extractor.DownloadMux
	for _, spec := range b.ext.fallbackVariants(ctx, t, postNode{HasAudio: &audible}, dashInfo{}, tracks[item.ID]) {
		if spec.stream.StreamKey == stream.StreamKey && sameMediaPlan(fresh, spec.plan) {
			return run("fallback", spec.plan)
		}
	}
	return "", "", fmt.Errorf("%w：Instagram 补充解析未返回所选原规格", extractor.ErrResourceExpired)
}

func sameMediaPlan(a, b extractor.MediaDownloadPlan) bool {
	return a.Kind == b.Kind && a.Main.Width == b.Main.Width && a.Main.Height == b.Main.Height &&
		downloader.NormalizeVideoCodec(a.Main.Codec) == downloader.NormalizeVideoCodec(b.Main.Codec) &&
		downloader.NormalizeAudioCodec(a.Audio.Codec) == downloader.NormalizeAudioCodec(b.Audio.Codec)
}

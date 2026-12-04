package instagram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

// DownloadBatch 在一个顺序批次中共用链接刷新和补充解析。
type DownloadBatch struct {
	ext                 *Extractor
	source              string
	client              *http.Client
	refreshed           bool
	latest              *extractor.MediaInfo
	refreshErr          error
	supplemented        bool
	supplementRefreshed bool
	supplementReparsed  bool
	tracks              map[string][]dashTrack
	supplementErr       error
}

func NewDownloadBatch(ext *Extractor, source string) *DownloadBatch {
	return &DownloadBatch{ext: ext, source: source, client: MediaClient(3 * time.Minute)}
}

func (b *DownloadBatch) Extract(ctx context.Context, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	return b.extract(ctx, opt, false)
}

func (b *DownloadBatch) extract(ctx context.Context, opt extractor.ExtractOptions, refreshSupplement bool) (*extractor.MediaInfo, error) {
	ext := *b.ext
	ext.supplement = b.supplemental
	if refreshSupplement {
		ext.supplement = b.refreshSupplemental
	}
	return ext.Extract(ctx, b.source, opt)
}

func (b *DownloadBatch) supplemental(ctx context.Context, t target) (map[string][]dashTrack, error) {
	if !b.supplemented {
		b.supplemented = true
		b.tracks, b.supplementErr = b.ext.supplement(ctx, t)
	}
	return b.tracks, b.supplementErr
}

func (b *DownloadBatch) refreshSupplemental(ctx context.Context, t target) (map[string][]dashTrack, error) {
	if !b.supplementRefreshed {
		b.supplementRefreshed = true
		b.supplemented = false
	}
	return b.supplemental(ctx, t)
}

func (b *DownloadBatch) usesSupplement(mediaID string, plan extractor.MediaDownloadPlan) bool {
	return slices.ContainsFunc(b.tracks[mediaID], func(track dashTrack) bool {
		return track.track.URL == plan.Main.URL || track.track.URL == plan.Audio.URL
	})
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
	if err == nil || ctx.Err() != nil || downloader.IsRateLimited(err) {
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
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	plan, ok := item.DownloadPlans[stream.StreamKey]
	if !ok {
		return "", "", extractor.ErrResourceExpired
	}
	run := func(attempt string, p extractor.MediaDownloadPlan) (string, string, error) {
		dir, err := downloader.WorkSubdirectory(work, attempt)
		if err != nil {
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
	expired := errors.Is(err, extractor.ErrResourceExpired)
	cached := b.usesSupplement(item.ID, plan)
	alreadyRefreshed := b.refreshed
	if !b.refreshed {
		b.refreshed = true
		b.latest, b.refreshErr = b.extract(ctx, extractor.ExtractOptions{}, expired && cached)
	}
	if b.refreshErr != nil {
		return "", "", b.refreshErr
	}
	fresh, exists := b.refreshedPlan(item, stream.StreamKey)
	if !exists && alreadyRefreshed && expired && cached && !b.supplementRefreshed && !b.supplementReparsed {
		// 之前的批次快照可能在直连探测时丢弃了这项过期规格。
		b.supplementReparsed = true
		b.latest, b.refreshErr = b.extract(ctx, extractor.ExtractOptions{}, true)
		if b.refreshErr != nil {
			return "", "", b.refreshErr
		}
		fresh, exists = b.refreshedPlan(item, stream.StreamKey)
	}
	if !exists || !sameMediaPlan(plan, fresh) {
		return "", "", fmt.Errorf("%w：Instagram 所选媒体或画质已失效", extractor.ErrResourceExpired)
	}
	// 重新解析仍可能读到批次内的旧补充结果，避免再请求同一组过期地址。
	if !expired || !sameTrackURLs(plan, fresh) {
		path, format, err = run("refreshed", fresh)
	}
	if err == nil || ctx.Err() != nil || !retryable(err) || !shortcode.MatchString(item.ID) {
		return path, format, err
	}
	cached = cached || b.usesSupplement(item.ID, fresh)
	nativeDASHFailed := errors.Is(err, extractor.ErrNetworkFailed) && strings.HasPrefix(stream.StreamKey, "dash:")
	if !cached && !nativeDASHFailed && (!b.supplementRefreshed || item.Type != extractor.MediaTypeVideo) {
		return path, format, err
	}
	t, parseErr := parseURL(b.source)
	if parseErr != nil {
		return "", "", parseErr
	}
	loadTracks := b.supplemental
	if cached {
		loadTracks = b.refreshSupplemental
	}
	tracks, supplementErr := loadTracks(ctx, t)
	if supplementErr != nil {
		return "", "", supplementErr
	}
	spec, variantErr := b.ext.retryVariant(ctx, t, stream.StreamKey, fresh.Kind, tracks[item.ID])
	if variantErr != nil {
		return "", "", variantErr
	}
	if !sameMediaPlan(fresh, spec.plan) {
		return "", "", fmt.Errorf("%w：Instagram 补充解析未返回所选原规格", extractor.ErrResourceExpired)
	}
	if sameTrackURLs(fresh, spec.plan) || expired && sameTrackURLs(plan, spec.plan) {
		return path, format, err
	}
	return run("fallback", spec.plan)
}

func sameTrackURLs(a, b extractor.MediaDownloadPlan) bool {
	return a.Main.URL == b.Main.URL && a.Audio.URL == b.Audio.URL
}

func (b *DownloadBatch) refreshedPlan(item extractor.MediaItem, key string) (extractor.MediaDownloadPlan, bool) {
	if b.latest.SiteID == SiteID && b.latest.ID == item.PostID {
		for _, r := range b.latest.MediaItems {
			if r.ID == item.ID && r.PostID == item.PostID {
				plan, ok := r.DownloadPlans[key]
				return plan, ok
			}
		}
	}
	return extractor.MediaDownloadPlan{}, false
}

func sameMediaPlan(a, b extractor.MediaDownloadPlan) bool {
	return a.Kind == b.Kind && a.Main.Width == b.Main.Width && a.Main.Height == b.Main.Height &&
		downloader.NormalizeVideoCodec(a.Main.Codec) == downloader.NormalizeVideoCodec(b.Main.Codec) &&
		downloader.NormalizeAudioCodec(a.Audio.Codec) == downloader.NormalizeAudioCodec(b.Audio.Codec)
}

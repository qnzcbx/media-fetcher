package tiktok

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/ytdlp"
	coreruntime "media-fetcher/core/runtime"
)

func ytdlpCandidates(ctx context.Context, t target) ([][]string, error) {
	bin, err := coreruntime.ResolveYTDLP(coreruntime.Options{})
	if err != nil {
		return nil, fmt.Errorf("%w：TikTok 补充解析组件不可用", extractor.ErrUnsupportedMedia)
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()
	data, diag, err := ytdlp.Run(ctx, bin.Path, []string{
		"--ignore-config", "--no-config-locations", "--no-cookies", "--no-cookies-from-browser", "--no-plugin-dirs",
		"--no-cache-dir", "--no-js-runtimes", "--use-extractors", "tiktok", "--no-playlist", "--socket-timeout", "10",
		"--retries", "0", "--extractor-retries", "0", "--skip-download", "--dump-single-json", "--", t.address})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		msg := strings.ToLower(diag)
		for _, denied := range []string{"401", "403", "429", "log in", "login", "captcha", "region", "private", "blocked"} {
			if strings.Contains(msg, denied) {
				return nil, fmt.Errorf("%w：TikTok 补充解析受到访问限制", extractor.ErrAPIDenied)
			}
		}
		return nil, fmt.Errorf("%w：TikTok 补充解析未完成", extractor.ErrNetworkFailed)
	}
	return parseSupplement(data, t.id)
}

func parseSupplement(data []byte, post string) ([][]string, error) {
	var root struct {
		ID      json.Number
		Formats []struct {
			URL, Protocol, Ext, VCodec string
			Manifest                   string `json:"manifest_url"`
			Fragments                  []json.RawMessage
			DRM                        json.RawMessage `json:"has_drm"`
		}
	}
	if json.Unmarshal(data, &root) != nil || string(root.ID) != post || len(root.Formats) > 128 {
		return nil, fmt.Errorf("%w：TikTok 补充结果与公开帖子不符", extractor.ErrUnsupportedMedia)
	}
	var groups [][]string
	seen := make(map[string]bool)
	for i := len(root.Formats) - 1; i >= 0 && len(groups) < maxVideoCandidates; i-- {
		f := root.Formats[i]
		if f.Protocol == "https" && f.Ext == "mp4" && f.VCodec != "none" && f.Manifest == "" && len(f.Fragments) == 0 &&
			(len(f.DRM) == 0 || string(f.DRM) == "false" || string(f.DRM) == "null") && mediaURL(f.URL) && !seen[f.URL] {
			groups = append(groups, []string{f.URL})
			seen[f.URL] = true
		}
	}
	if len(groups) == 0 {
		return nil, fmt.Errorf("%w：TikTok 补充解析未返回可验证的直连 MP4", extractor.ErrUnsupportedMedia)
	}
	return groups, nil
}

func (b *DownloadBatch) supplement(ctx context.Context, t target) ([]variant, error) {
	b.supplemented = true
	groups, err := b.readSupplement(ctx, t)
	if err != nil {
		return nil, err
	}
	return b.probeVideos(ctx, groups)
}

func retryable(err error) bool {
	return errors.Is(err, extractor.ErrResourceExpired) || errors.Is(err, extractor.ErrNetworkFailed)
}

func mediaError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if downloader.IsRateLimited(err) {
		return err
	}
	var status *downloader.HTTPStatusError
	if errors.As(err, &status) {
		return statusError(status.Code)
	}
	var requestErr *url.Error
	if errors.As(err, &requestErr) || errors.Is(err, downloader.ErrIncompleteDownload) {
		return networkError(ctx, err)
	}
	if errors.Is(err, downloader.ErrInvalidContentRange) || errors.Is(err, downloader.ErrRangeMismatch) {
		return extractor.ErrResourceExpired
	}
	return err
}

func (b *DownloadBatch) retrieve(ctx context.Context, spec variant, work string, progress downloader.MediaPlanProgress) (string, string, error) {
	plan := spec.plan
	lastErr := extractor.ErrResourceExpired
	for i, address := range append([]string{plan.Main.URL}, spec.mirrors...) {
		if i > 0 {
			data, err := prefix(ctx, b.client, b.ref, address, plan.Main.PrefixBytes)
			if err != nil {
				if !retryable(err) {
					return "", "", err
				}
				lastErr = err
				continue
			}
			if data.total != plan.Main.Size || len(data.data) != plan.Main.PrefixBytes ||
				fmt.Sprintf("%x", sha256.Sum256(data.data)) != plan.Main.PrefixHash {
				continue
			}
			plan.Main.Range = data.ranged
		}
		plan.Main.URL = address
		dir, err := downloader.WorkSubdirectory(work, fmt.Sprintf("candidate-%d", i))
		if err != nil {
			return "", "", err
		}
		file, format, err := downloader.DownloadMediaPlan(ctx, b.client, plan, dir, b.ref, progress)
		if err == nil && format == spec.stream.Container {
			return file, format, nil
		}
		if err == nil {
			err = extractor.ErrResourceExpired
		}
		lastErr = mediaError(ctx, err)
		if !retryable(lastErr) {
			return "", "", lastErr
		}
	}
	return "", "", lastErr
}

func (b *DownloadBatch) selectedVariant(item extractor.MediaItem, key string) (variant, bool) {
	spec, ok := b.variants[item.ID][key]
	if ok && spec.plan.Kind == extractor.DownloadImage {
		// 快照中的指纹用于核对原图；刷新会话不能把替换内容变成新的校验基准。
		selected := item.DownloadPlans[key].Main
		ok = spec.plan.Main.PrefixBytes == selected.PrefixBytes && spec.plan.Main.PrefixHash == selected.PrefixHash
	}
	return spec, ok
}

func (b *DownloadBatch) Download(ctx context.Context, item extractor.MediaItem, stream extractor.VideoStream, work string, progress downloader.MediaPlanProgress) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if b.refreshErr != nil {
		return "", "", b.refreshErr
	}
	if b.info == nil || b.info.ID != item.PostID || !ValidSelection(item.PostID, item.ID, stream.StreamKey) {
		return "", "", extractor.ErrResourceExpired
	}
	old, ok := b.selectedVariant(item, stream.StreamKey)
	if !ok {
		return "", "", extractor.ErrResourceExpired
	}
	file, format, err := b.retrieve(ctx, old, work, progress)
	if err == nil || !retryable(err) || b.refreshed {
		return file, format, err
	}
	b.refreshed = true
	if _, b.refreshErr = b.load(ctx, item.PostID); b.refreshErr != nil {
		return "", "", b.refreshErr
	}
	fresh, ok := b.selectedVariant(item, stream.StreamKey)
	if !ok {
		return "", "", fmt.Errorf("%w：TikTok 所选媒体或规格已失效", extractor.ErrResourceExpired)
	}
	// 地址可能保持不变，重新验证后的匿名会话仍有一次下载机会。
	file, format, err = b.retrieve(ctx, fresh, work, progress)
	if !errors.Is(err, extractor.ErrNetworkFailed) || item.Type != extractor.MediaTypeVideo || b.supplemented {
		return file, format, err
	}
	t, parseErr := parseTarget(b.info.SourceURL)
	if parseErr != nil {
		return "", "", parseErr
	}
	specs, supplementErr := b.supplement(ctx, t)
	if supplementErr != nil {
		return "", "", supplementErr
	}
	for _, spec := range specs {
		if spec.stream.StreamKey == stream.StreamKey && spec.plan.Main.URL != fresh.plan.Main.URL {
			return b.retrieve(ctx, spec, work, progress)
		}
	}
	return "", "", fmt.Errorf("%w：TikTok 补充解析未找到所选视频规格", extractor.ErrResourceExpired)
}

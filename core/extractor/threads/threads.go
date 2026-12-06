package threads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

// Extractor 实现纯 Go 匿名 Threads 原生解析器（图片、视频、Carousel 轮播、普通正文与 Text Attachment 长文）。
type Extractor struct {
	fetch  func(context.Context, target) (pageResponse, error)
	client *http.Client
	probe  func(context.Context, string, string, int) (prefixData, error)
}

func New() *Extractor {
	pageClient := &http.Client{
		Transport: newPageTransport(nil),
		Timeout:   18 * time.Second,
	}
	e := &Extractor{
		fetch: func(ctx context.Context, t target) (pageResponse, error) {
			return fetchPage(ctx, pageClient, t)
		},
		client: MediaClient(10 * time.Second),
	}
	e.probe = e.probePrefix
	return e
}

func (*Extractor) SiteID() string        { return SiteID }
func (*Extractor) Match(raw string) bool { _, err := parseURL(raw); return err == nil }

type variant struct {
	stream         extractor.VideoStream
	plan           extractor.MediaDownloadPlan
	audioCodec     string
	audioBandwidth int64
}

type itemResult struct {
	item     extractor.MediaItem
	variants []variant
	err      error
}

type prefixData struct {
	data   []byte
	total  int64
	ranged bool
}

func (e *Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opt.RequireAuth || opt.AccountID != "" {
		return nil, fmt.Errorf("%w：Threads 当前仅支持匿名公开访问", extractor.ErrAPIDenied)
	}
	t, err := parseURL(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()

	page, err := e.fetch(ctx, t)
	if err != nil {
		return nil, err
	}
	post, resolvedCode, err := extractPagePost(page.body, t.code, page.finalURL)
	if err != nil {
		return nil, err
	}

	user := strings.TrimSpace(post.User.Username)
	if user == "" {
		user = t.user
	}
	canonical := t.source
	if user != "" {
		canonical = "https://www.threads.com/@" + user + "/post/" + resolvedCode
	} else if resolvedCode != "" {
		canonical = "https://www.threads.com/t/" + resolvedCode
	}
	resolvedTarget := target{user: user, code: resolvedCode, source: canonical}

	author := strings.TrimSpace(post.User.FullName)
	if author == "" {
		author = user
	}

	// 收集本帖自身媒体（单图、单视频、Carousel 轮播或 GIF）；严格遵循最多 32 项上限且不静默丢弃超限计数。
	nodes, overflow := collectOwnMediaNodes(post)

	// 先确定基础标题（后续若存在正文/长文标题会进一步精化）。
	baseTitle := postFallbackTitle(post, author, resolvedCode)

	results := make([]itemResult, len(nodes))
	seenIDs := make(map[string]int, len(nodes))
	for _, n := range nodes {
		seenIDs[n.mediaID()]++
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, n := range nodes {
		id := n.mediaID()
		if id == "" || seenIDs[id] != 1 {
			results[i].err = fmt.Errorf("%w：Threads 媒体身份缺失或重复", extractor.ErrUnsupportedMedia)
			continue
		}
		wg.Add(1)
		go func(idx int, node postNode, mediaID string) {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				results[idx].err = ctx.Err()
				return
			}
			item := extractor.MediaItem{
				ID:        mediaID,
				PostID:    resolvedCode,
				Index:     idx + 1,
				Title:     baseTitle,
				SourceURL: canonical,
			}
			if len(nodes) > 1 {
				item.Title = fmt.Sprintf("%s %02d", baseTitle, idx+1)
			}
			results[idx] = e.nativeItem(ctx, resolvedTarget, item, node)
		}(i, n, id)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var (
		readyItems  []extractor.MediaItem
		unavailable = overflow
		firstErr    error
	)
	for _, r := range results {
		if len(r.variants) == 0 {
			unavailable++
			firstErr = firstError(firstErr, r.err)
			continue
		}
		setVariants(&r.item, r.variants)
		readyItems = append(readyItems, r.item)
	}

	// 构建公共 ArticleWork（普通帖子正文 + Text Attachment 长文本附件 + 关联图片顺序）。
	article := buildArticleWork(post, canonical, readyItems)
	title := baseTitle
	if article != nil && article.Title != "" {
		title = article.Title
		// 同步更新单/多项媒体标题以与最终标题一致。
		for i := range readyItems {
			if len(readyItems) > 1 {
				readyItems[i].Title = fmt.Sprintf("%s %02d", title, readyItems[i].Index)
			} else {
				readyItems[i].Title = title
			}
		}
	}

	if len(readyItems) == 0 && article == nil {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("%w：该 Threads 帖子没有可下载的图片、视频或公开正文", extractor.ErrUnsupportedMedia)
	}

	info := &extractor.MediaInfo{
		SiteID:           SiteID,
		ID:               resolvedCode,
		Title:            title,
		Author:           author,
		SourceURL:        canonical,
		IsAnonymous:      true,
		MediaItems:       readyItems,
		UnavailableMedia: unavailable,
		Article:          article,
	}
	if len(readyItems) > 0 {
		info.Type = readyItems[0].Type
		info.CoverURL = readyItems[0].CoverURL
	} else {
		info.Type = extractor.MediaTypeDocument
		info.CoverURL = article.CoverURL
	}
	return info, nil
}

func collectOwnMediaNodes(post *postNode) ([]postNode, int) {
	if post == nil {
		return nil, 0
	}
	if post.MediaType == 8 && len(post.Carousel) > 0 {
		overflow := 0
		list := post.Carousel
		if len(list) > maxMediaItems {
			overflow = len(list) - maxMediaItems
			list = list[:maxMediaItems]
		}
		return list, overflow
	}
	if post.MediaType == 1 || post.MediaType == 2 {
		return []postNode{*post}, 0
	}
	if post.GiphyMedia != nil {
		if node, ok := giphyToNode(post); ok {
			return []postNode{node}, 0
		}
	}
	// 部分帖子 media_type 并非 1/2/8，但自身仍直接携带 video_versions 或 image_versions2。
	if len(post.Videos) > 0 || post.DASHManifest != "" {
		cp := *post
		cp.MediaType = 2
		return []postNode{cp}, 0
	}
	if post.Images != nil && len(post.Images.Candidates) > 0 {
		cp := *post
		cp.MediaType = 1
		return []postNode{cp}, 0
	}
	return nil, 0
}

func giphyToNode(post *postNode) (postNode, bool) {
	g := post.GiphyMedia
	if g == nil {
		return postNode{}, false
	}
	var imgURL string
	var w, h int
	if g.FirstPartyCDNProxiedImages != nil && g.FirstPartyCDNProxiedImages.FixedHeight != nil {
		fh := g.FirstPartyCDNProxiedImages.FixedHeight
		imgURL = fh.URL
		if imgURL == "" {
			imgURL = fh.WebP
		}
		w, _ = strconv.Atoi(fh.Width)
		h, _ = strconv.Atoi(fh.Height)
	}
	if !IsMediaURL(imgURL) {
		return postNode{}, false
	}
	id := "gif:" + post.Code
	if shortcodeRe.MatchString(g.ID) {
		id = "gif:" + g.ID
	}
	node := postNode{
		Code:           id,
		MediaType:      1,
		OriginalWidth:  w,
		OriginalHeight: h,
		Images: &struct {
			Candidates []imageCandidate `json:"candidates"`
		}{
			Candidates: []imageCandidate{{URL: imgURL, Width: w, Height: h}},
		},
	}
	return node, true
}

func (e *Extractor) nativeItem(ctx context.Context, t target, item extractor.MediaItem, n postNode) itemResult {
	item.CoverURL = pickPreviewCover(n)
	out := itemResult{item: item}

	switch n.MediaType {
	case 1:
		out.item.Type = extractor.MediaTypeImage
		best, err := e.imageVariant(ctx, t, n)
		if err != nil {
			out.err = err
		} else {
			if best.stream.Container == "gif" {
				out.item.Type = extractor.MediaTypeAnimated
			}
			out.variants = []variant{best}
		}

	case 2:
		out.item.Type = extractor.MediaTypeVideo
		dInfo := parseDASH(n.DASHManifest)
		if dInfo.protected {
			out.err = fmt.Errorf("%w：Threads 视频受 DRM 保护", extractor.ErrUnsupportedMedia)
			break
		}
		out.item.DurationSeconds = n.VideoDuration
		if out.item.DurationSeconds <= 0 {
			out.item.DurationSeconds = dInfo.duration
		}
		out.variants = dashVariants(n, dInfo)

		seenPath := make(map[string]bool)
		probedCount := 0
		for _, v := range n.Videos {
			if !IsMediaURL(v.URL) {
				continue
			}
			u, err := url.Parse(v.URL)
			if err != nil {
				continue
			}
			pathKey := u.Host + u.EscapedPath()
			if seenPath[pathKey] {
				continue
			}
			seenPath[pathKey] = true
			probedCount++

			spec, sec, err := e.directVideo(ctx, t, n, v.URL)
			if err == nil {
				out.variants = mergeVariants(out.variants, []variant{spec})
				if out.item.DurationSeconds <= 0 && sec > 0 {
					out.item.DurationSeconds = sec
				}
			} else {
				out.err = firstError(out.err, err)
			}
			if out.item.DurationSeconds <= 0 {
				if efgDur := durationFromEFG(v.URL); efgDur > 0 {
					out.item.DurationSeconds = efgDur
				}
			}
			if probedCount >= 3 || errors.Is(err, extractor.ErrAPIDenied) {
				break
			}
		}

		if len(out.variants) == 0 && out.err == nil {
			if dInfo.unsupported {
				out.err = fmt.Errorf("%w：Threads 视频仅提供当前暂不支持的分段流", extractor.ErrUnsupportedMedia)
			} else {
				out.err = fmt.Errorf("%w：Threads 未提供可下载的直连 MP4 视频规格", extractor.ErrUnsupportedMedia)
			}
		}

	default:
		out.err = fmt.Errorf("%w：暂不支持 Threads 媒体类型 %d", extractor.ErrUnsupportedMedia, n.MediaType)
	}
	return out
}

func pickPreviewCover(n postNode) string {
	if n.Images == nil || len(n.Images.Candidates) == 0 {
		return ""
	}
	var fallback string
	var best string
	bestScore := math.MaxInt
	for _, c := range n.Images.Candidates {
		if !IsCoverURL(c.URL) {
			continue
		}
		if fallback == "" {
			fallback = c.URL
		}
		if c.Width >= 320 && c.Width <= 720 {
			diff := absInt(c.Width - 540)
			if diff < bestScore {
				bestScore = diff
				best = c.URL
			}
		}
	}
	if best != "" {
		return best
	}
	return fallback
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (e *Extractor) imageVariant(ctx context.Context, t target, n postNode) (variant, error) {
	if n.Images == nil || len(n.Images.Candidates) == 0 {
		return variant{}, fmt.Errorf("%w：Threads 未提供图片候选地址", extractor.ErrUnsupportedMedia)
	}
	candidates := slices.Clone(n.Images.Candidates)
	sort.SliceStable(candidates, func(i, j int) bool {
		area := func(c imageCandidate) int64 {
			if c.Width <= 0 || c.Height <= 0 {
				return int64(n.OriginalWidth) * int64(n.OriginalHeight)
			}
			if !fullAspect(c.Width, c.Height, n) {
				return -1
			}
			return int64(c.Width) * int64(c.Height)
		}
		return area(candidates[i]) > area(candidates[j])
	})

	var (
		best    variant
		failure error
		seen    = make(map[string]bool)
	)
	for _, c := range candidates {
		if len(seen) >= 4 {
			break
		}
		if seen[c.URL] || !IsMediaURL(c.URL) {
			continue
		}
		seen[c.URL] = true
		p, err := e.probe(ctx, t.source, c.URL, 64<<10)
		if err != nil {
			failure = firstError(failure, err)
			if errors.Is(err, extractor.ErrAPIDenied) {
				break
			}
			continue
		}
		cfg, format, err := decodeImageFormat(p.data)
		if err != nil || !fullAspect(cfg.Width, cfg.Height, n) {
			continue
		}
		if int64(cfg.Width)*int64(cfg.Height) <= int64(best.stream.Width)*int64(best.stream.Height) {
			continue
		}
		key := fmt.Sprintf("image:%dx%d:%s", cfg.Width, cfg.Height, format)
		label := fmt.Sprintf("%s · %d×%d", strings.ToUpper(format), cfg.Width, cfg.Height)
		best = variant{
			stream: extractor.VideoStream{
				StreamKey:       key,
				QualityGroupKey: "img-" + format,
				QualityLabel:    label,
				URL:             c.URL,
				Container:       format,
				MIMEType:        imageMIME(format),
				Width:           cfg.Width,
				Height:          cfg.Height,
				Size:            p.total,
			},
			plan: extractor.MediaDownloadPlan{
				Kind: extractor.DownloadImage,
				Main: extractor.MediaDownloadTrack{
					URL:    c.URL,
					Size:   p.total,
					Range:  p.ranged,
					Width:  cfg.Width,
					Height: cfg.Height,
				},
			},
		}
		if n.OriginalWidth > 0 && n.OriginalHeight > 0 && cfg.Width == n.OriginalWidth && cfg.Height == n.OriginalHeight {
			break
		}
	}
	if best.stream.StreamKey != "" {
		return best, nil
	}
	if failure != nil {
		return variant{}, failure
	}
	return variant{}, fmt.Errorf("%w：Threads 未提供有效完整图片", extractor.ErrUnsupportedMedia)
}

func fullAspect(w, h int, n postNode) bool {
	if n.OriginalWidth <= 0 || n.OriginalHeight <= 0 {
		return true
	}
	delta := int64(w)*int64(n.OriginalHeight) - int64(h)*int64(n.OriginalWidth)
	rounding := 2 * int64(max(n.OriginalWidth, n.OriginalHeight))
	return delta >= -rounding && delta <= rounding
}

func decodeImageFormat(data []byte) (image.Config, string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if format == "jpeg" {
		format = "jpg"
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 32_000_000 {
		return image.Config{}, "", fmt.Errorf("%w：无效的 Threads 图片内容", extractor.ErrUnsupportedMedia)
	}
	return cfg, format, nil
}

func imageMIME(format string) string {
	switch format {
	case "jpg", "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	default:
		return "application/octet-stream"
	}
}

func (e *Extractor) directVideo(ctx context.Context, t target, n postNode, address string) (variant, float64, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	p, err := e.probe(probeCtx, t.source, address, 512<<10)
	if err != nil {
		return variant{}, 0, err
	}
	meta, err := probeMP4Bytes(probeCtx, p.data)
	if err != nil {
		return variant{}, 0, extractor.ErrUnsupportedMedia
	}
	var v extractor.VideoStream
	hasAudio := false
	audioCodec := ""
	var audioBandwidth int64
	for _, s := range meta.Streams {
		switch s.Type {
		case "video":
			v.Width, v.Height, v.Codec = s.Width, s.Height, s.Codec
			v.FrameRate = normalizeFPS(s.FrameRate)
			if br, err := strconv.ParseInt(strings.TrimSpace(s.BitRate), 10, 64); err == nil && br > 0 {
				v.Bandwidth = br
			}
		case "audio":
			hasAudio = true
			if audioCodec == "" {
				audioCodec = downloader.NormalizeAudioCodec(s.Codec)
			}
			if br, err := strconv.ParseInt(strings.TrimSpace(s.BitRate), 10, 64); err == nil && br > audioBandwidth {
				audioBandwidth = br
			}
		}
	}
	if v.Width <= 0 || v.Height <= 0 || downloader.NormalizeVideoCodec(v.Codec) == "" {
		return variant{}, 0, extractor.ErrUnsupportedMedia
	}
	if n.HasAudio != nil && !*n.HasAudio && hasAudio {
		return variant{}, 0, extractor.ErrUnsupportedMedia
	}
	kind := extractor.DownloadProgressive
	if !hasAudio {
		kind = extractor.DownloadSilent
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(p.data))
	v.StreamKey = "mp4:" + hash
	v.URL = address
	v.Container = "mp4"
	v.MIMEType = "video/mp4"
	v.HasAudio = hasAudio
	v.Size = p.total
	plan := extractor.MediaDownloadPlan{
		Kind: kind,
		Main: extractor.MediaDownloadTrack{
			URL:         address,
			Codec:       v.Codec,
			Size:        p.total,
			Range:       p.ranged,
			Width:       v.Width,
			Height:      v.Height,
			PrefixBytes: len(p.data),
			PrefixHash:  hash,
		},
	}
	return variant{
		stream:         v,
		plan:           plan,
		audioCodec:     audioCodec,
		audioBandwidth: audioBandwidth,
	}, meta.Seconds(), nil
}

func dashVariants(n postNode, d dashInfo) []variant {
	if len(d.video) == 0 {
		return nil
	}
	silent := n.HasAudio != nil && !*n.HasAudio
	var audio dashTrack
	if !silent {
		for _, a := range d.audio {
			if downloader.NormalizeAudioCodec(a.track.Codec) == "aac" && (audio.id == "" || a.bandwidth > audio.bandwidth) {
				audio = a
			}
		}
		if audio.id == "" {
			if len(d.audio) == 0 {
				silent = true
			} else {
				return nil
			}
		}
	}
	var results []variant
	for _, v := range d.video {
		codec := downloader.NormalizeVideoCodec(v.track.Codec)
		if codec != "avc" && codec != "hevc" && codec != "av1" && codec != "mpeg4" {
			continue
		}
		key := "dash:" + v.id
		kind := extractor.DownloadSilent
		if !silent {
			key += ":" + audio.id
			kind = extractor.DownloadMux
		}
		s := extractor.VideoStream{
			StreamKey: key,
			URL:       v.track.URL,
			Container: "mp4",
			MIMEType:  "video/mp4",
			Width:     v.track.Width,
			Height:    v.track.Height,
			Codec:     v.track.Codec,
			FrameRate: v.fps,
			Bandwidth: v.bandwidth,
			HasAudio:  kind == extractor.DownloadMux,
		}
		if v.track.Size > 0 && (silent || audio.track.Size > 0) {
			s.Size = v.track.Size + audio.track.Size
		} else if v.bandwidth > 0 && v.bandwidth <= 1_000_000_000 && d.duration > 0 {
			s.SizeEstimate = int64(float64(v.bandwidth+audio.bandwidth) * d.duration / 8)
		}
		results = append(results, variant{
			stream:         s,
			plan:           extractor.MediaDownloadPlan{Kind: kind, Main: v.track, Audio: audio.track},
			audioCodec:     downloader.NormalizeAudioCodec(audio.track.Codec),
			audioBandwidth: audio.bandwidth,
		})
	}
	return results
}

func isDirectMP4Variant(v variant) bool {
	return strings.HasPrefix(v.stream.StreamKey, "mp4:") && v.plan.Kind != extractor.DownloadMux
}

func sameFrameRate(a, b string) bool {
	fa, ea := strconv.ParseFloat(strings.TrimSpace(a), 64)
	fb, eb := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if ea != nil || eb != nil || fa <= 0 || fb <= 0 {
		return strings.TrimSpace(a) == strings.TrimSpace(b)
	}
	return math.Abs(fa-fb) <= 0.5
}

func withinRelativeTolerance(a, b int64, ratio float64, absFloor int64) bool {
	if a <= 0 || b <= 0 {
		return false
	}
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	limit := int64(math.Ceil(float64(max(a, b)) * ratio))
	if absFloor > limit {
		limit = absFloor
	}
	return diff <= limit
}

// equivalentVideoVariant 仅在编解码、宽高、帧率、音轨有无、音频编码与码率以及总大小
// 均处于容器封装误差范围内时判定两条视频流等价，避免误删真实不同画质或音质的规格。
func equivalentVideoVariant(a, b variant) bool {
	sa, sb := a.stream, b.stream
	if sa.Container != "mp4" || sb.Container != "mp4" {
		return false
	}
	if sa.Width <= 0 || sa.Height <= 0 || sa.Width != sb.Width || sa.Height != sb.Height {
		return false
	}
	if sa.HasAudio != sb.HasAudio {
		return false
	}
	ca, cb := downloader.NormalizeVideoCodec(sa.Codec), downloader.NormalizeVideoCodec(sb.Codec)
	if ca == "" || ca != cb {
		return false
	}
	if !sameFrameRate(sa.FrameRate, sb.FrameRate) {
		return false
	}
	if sa.HasAudio {
		if a.audioCodec != "" && b.audioCodec != "" && a.audioCodec != b.audioCodec {
			return false
		}
		if a.audioBandwidth > 0 && b.audioBandwidth > 0 && !withinRelativeTolerance(a.audioBandwidth, b.audioBandwidth, 0.08, 4000) {
			return false
		}
	}
	// 必须具备可比对的视频码率，绝不单凭分辨率或近似文件大小合并规格。
	if !withinRelativeTolerance(sa.Bandwidth, sb.Bandwidth, 0.05, 0) {
		return false
	}
	if sa.Size > 0 && sb.Size > 0 && !withinRelativeTolerance(sa.Size, sb.Size, 0.05, 0) {
		return false
	}
	return true
}

func preferVariant(candidate, existing variant) bool {
	// 等价的直连 MP4 与 DASH 混流优先保留直连 MP4，减少 FFmpeg 混流开销。
	candDirect, existDirect := isDirectMP4Variant(candidate), isDirectMP4Variant(existing)
	if candDirect != existDirect {
		return candDirect
	}
	if candidate.stream.Bandwidth != existing.stream.Bandwidth {
		return candidate.stream.Bandwidth > existing.stream.Bandwidth
	}
	return candidate.stream.Size > existing.stream.Size
}

func mergeVariants(left, right []variant) []variant {
	for _, spec := range right {
		matched := -1
		for i, other := range left {
			if other.stream.StreamKey == spec.stream.StreamKey ||
				(other.plan.Main.URL == spec.plan.Main.URL && other.plan.Audio.URL == spec.plan.Audio.URL) ||
				equivalentVideoVariant(other, spec) {
				matched = i
				break
			}
		}
		if matched >= 0 {
			if preferVariant(spec, left[matched]) {
				left[matched] = spec
			}
			continue
		}
		left = append(left, spec)
	}
	return left
}

func formatBitrateLabel(bps int64) string {
	if bps >= 1_000_000 {
		return fmt.Sprintf("%.1f Mbps", float64(bps)/1_000_000)
	}
	if bps >= 1_000 {
		return fmt.Sprintf("%d kbps", int64(math.Round(float64(bps)/1_000)))
	}
	return ""
}

func disambiguateVideoLabels(variants []variant, streams []extractor.VideoStream) {
	groups := make(map[string][]int)
	for i, s := range streams {
		groups[s.QualityLabel] = append(groups[s.QualityLabel], i)
	}
	for _, indices := range groups {
		if len(indices) <= 1 {
			continue
		}
		codecs := make(map[string]bool)
		audios := make(map[bool]bool)
		bitrates := make(map[string]bool)
		audioBitrates := make(map[int64]bool)
		for _, idx := range indices {
			codecs[downloader.NormalizeVideoCodec(streams[idx].Codec)] = true
			audios[streams[idx].HasAudio] = true
			if bl := formatBitrateLabel(streams[idx].Bandwidth); bl != "" {
				bitrates[bl] = true
			}
			if variants[idx].audioBandwidth > 0 {
				audioBitrates[variants[idx].audioBandwidth/1000] = true
			}
		}
		for _, idx := range indices {
			var extras []string
			if len(audios) > 1 && !streams[idx].HasAudio {
				extras = append(extras, "无声")
			}
			if len(codecs) > 1 {
				if c := strings.ToUpper(downloader.NormalizeVideoCodec(streams[idx].Codec)); c != "" {
					extras = append(extras, c)
				}
			}
			if len(bitrates) > 1 {
				if bl := formatBitrateLabel(streams[idx].Bandwidth); bl != "" {
					extras = append(extras, bl)
				}
			} else if len(audioBitrates) > 1 && variants[idx].audioBandwidth > 0 {
				extras = append(extras, fmt.Sprintf("音频 %dk", int64(math.Round(float64(variants[idx].audioBandwidth)/1000))))
			}
			if len(extras) > 0 {
				streams[idx].QualityLabel += " · " + strings.Join(extras, " · ")
			}
		}
	}
}

func setVariants(item *extractor.MediaItem, variants []variant) {
	sort.SliceStable(variants, func(i, j int) bool {
		a, b := variants[i].stream, variants[j].stream
		if sa, sb := min(a.Width, a.Height), min(b.Width, b.Height); sa != sb {
			return sa > sb
		}
		if a.Width*a.Height != b.Width*b.Height {
			return a.Width*a.Height > b.Width*b.Height
		}
		if a.HasAudio != b.HasAudio {
			return a.HasAudio
		}
		fa, _ := strconv.ParseFloat(a.FrameRate, 64)
		fb, _ := strconv.ParseFloat(b.FrameRate, 64)
		if fa != fb {
			return fa > fb
		}
		if a.Bandwidth != b.Bandwidth {
			return a.Bandwidth > b.Bandwidth
		}
		if da, db := isDirectMP4Variant(variants[i]), isDirectMP4Variant(variants[j]); da != db {
			return da
		}
		return a.Size > b.Size
	})
	item.ProgressiveStreams = make([]extractor.VideoStream, len(variants))
	item.DownloadPlans = make(map[string]extractor.MediaDownloadPlan, len(variants))
	for i, v := range variants {
		s := v.stream
		s.ID = i + 1
		if item.Type == extractor.MediaTypeVideo && s.QualityLabel == "" {
			shortSide := min(s.Width, s.Height)
			if shortSide > 0 {
				s.QualityLabel = fmt.Sprintf("%dp", shortSide)
				if fps, _ := strconv.ParseFloat(s.FrameRate, 64); fps >= 48 && fps <= 1000 {
					s.QualityLabel += strconv.Itoa(int(math.Round(fps)))
				}
			} else {
				s.QualityLabel = "MP4"
			}
			s.QualityGroupKey = fmt.Sprintf("%dx%d@%s", s.Width, s.Height, s.FrameRate)
		}
		item.ProgressiveStreams[i] = s
		item.DownloadPlans[s.StreamKey] = v.plan
	}
	if item.Type == extractor.MediaTypeVideo {
		disambiguateVideoLabels(variants, item.ProgressiveStreams)
	}
}

func (e *Extractor) probePrefix(ctx context.Context, source, address string, limit int) (prefixData, error) {
	if !IsMediaURL(address) {
		return prefixData{}, extractor.ErrAPIDenied
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return prefixData{}, extractor.ErrUnsupportedMedia
	}
	downloader.ApplySafeHeaders(req, nil, "", source)
	req.Header.Set("Range", "bytes=0-"+strconv.Itoa(limit-1))
	resp, err := e.client.Do(req)
	if err != nil {
		return prefixData{}, networkError(ctx, err, "探测 Threads 媒体")
	}
	defer resp.Body.Close()

	out := prefixData{total: max(int64(0), resp.ContentLength)}
	var want int64
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusPartialContent:
		s, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes 0-")
		if !ok {
			return prefixData{}, extractor.ErrUnsupportedMedia
		}
		endText, totalText, _ := strings.Cut(s, "/")
		end, e1 := strconv.ParseInt(endText, 10, 64)
		total, e2 := strconv.ParseInt(totalText, 10, 64)
		if e1 != nil || e2 != nil || end < 0 || end >= int64(limit) || total <= end {
			return prefixData{}, extractor.ErrUnsupportedMedia
		}
		out.ranged, out.total, want = true, total, end+1
	default:
		return prefixData{}, statusError(resp.StatusCode)
	}
	out.data, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)))
	if err != nil || len(out.data) == 0 || (want > 0 && int64(len(out.data)) != want) {
		return prefixData{}, networkError(ctx, err, "读取 Threads 媒体")
	}
	return out, nil
}

func probeMP4Bytes(ctx context.Context, data []byte) (downloader.MediaProbe, error) {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return downloader.MediaProbe{}, extractor.ErrUnsupportedMedia
	}
	f, err := os.CreateTemp("", "mfetch-threads-probe-*.mp4")
	if err != nil {
		return downloader.MediaProbe{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return downloader.MediaProbe{}, extractor.ErrUnsupportedMedia
	}
	return downloader.ProbeMedia(ctx, f.Name())
}

func postFallbackTitle(post *postNode, author, code string) string {
	capText := ""
	if post.Caption != nil {
		capText = strings.Join(strings.Fields(post.Caption.Text), " ")
	}
	if r := []rune(capText); len(r) > 64 {
		capText = strings.TrimSpace(string(r[:64])) + "…"
	}
	switch {
	case author != "" && capText != "":
		return author + " - " + capText
	case capText != "":
		return capText
	case author != "":
		return author + " - Threads " + code
	default:
		return "Threads " + code
	}
}

func firstError(err, next error) error {
	if err == nil || errors.Is(next, extractor.ErrAPIDenied) {
		return next
	}
	return err
}

// --- 批次下载与过期链接刷新（复用公共 MediaDownloadPlan 与 FFmpeg 无损混流） ---

// DownloadBatch 在单次任务中共享 Threads 媒体下载客户端与 CDN 签名过期后的单次刷新。
type DownloadBatch struct {
	ext        *Extractor
	source     string
	client     *http.Client
	refreshed  bool
	latest     *extractor.MediaInfo
	refreshErr error
}

func NewDownloadBatch(ext *Extractor, source string) *DownloadBatch {
	return &DownloadBatch{
		ext:    ext,
		source: source,
		client: MediaClient(3 * time.Minute),
	}
}

func (b *DownloadBatch) Extract(ctx context.Context, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	return b.ext.Extract(ctx, b.source, opt)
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
	if err == nil || ctx.Err() != nil || (!errors.Is(err, extractor.ErrNetworkFailed) && !errors.Is(err, extractor.ErrResourceExpired)) {
		return path, format, err
	}

	// 媒体 CDN 签名过期或临时网络失败时，单次重新解析并严格核对相同帖子、媒体与规格键。
	if !b.refreshed {
		b.refreshed = true
		b.latest, b.refreshErr = b.ext.Extract(ctx, b.source, extractor.ExtractOptions{})
	}
	if b.refreshErr != nil {
		return "", "", b.refreshErr
	}
	fresh, exists := b.matchRefreshedPlan(item, stream.StreamKey)
	if !exists {
		return "", "", extractor.ErrResourceExpired
	}
	return run("retry", fresh)
}

func (b *DownloadBatch) matchRefreshedPlan(item extractor.MediaItem, key string) (extractor.MediaDownloadPlan, bool) {
	if b.latest == nil || b.latest.ID != item.PostID {
		return extractor.MediaDownloadPlan{}, false
	}
	for _, cand := range b.latest.MediaItems {
		if cand.ID != item.ID || cand.Type != item.Type {
			continue
		}
		if p, ok := cand.DownloadPlans[key]; ok {
			return p, true
		}
	}
	return extractor.MediaDownloadPlan{}, false
}

func (b *DownloadBatch) retrieve(ctx context.Context, plan extractor.MediaDownloadPlan, dir string, report downloader.MediaPlanProgress) (string, string, error) {
	for _, track := range []*extractor.MediaDownloadTrack{&plan.Main, &plan.Audio} {
		if track.URL == "" {
			continue
		}
		if !IsMediaURL(track.URL) {
			return "", "", extractor.ErrAPIDenied
		}
		if plan.Kind == extractor.DownloadImage || (track.Size > 0 && track.Range) {
			continue
		}
		p, err := b.ext.probe(ctx, b.source, track.URL, 1024)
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
		return "", "", fmt.Errorf("%w：Threads 媒体传输未完成", extractor.ErrNetworkFailed)
	}
	return "", "", err
}

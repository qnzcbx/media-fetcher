package instagram

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

type Extractor struct {
	fetch      func(context.Context, target) ([]byte, error)
	supplement func(context.Context, target) (map[string][]dashTrack, error)
	client     *http.Client
}

func New() *Extractor {
	return &Extractor{fetch: fetchPage, supplement: ytdlpTracks, client: MediaClient(6 * time.Second)}
}
func (*Extractor) SiteID() string        { return SiteID }
func (*Extractor) Match(raw string) bool { _, err := parseURL(raw); return err == nil }

type variant struct {
	stream extractor.VideoStream
	plan   extractor.MediaDownloadPlan
}

type itemResult struct {
	item       extractor.MediaItem
	variants   []variant
	dash       dashInfo
	supplement bool
	err        error
}

func (e *Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if opt.RequireAuth || opt.AccountID != "" {
		return nil, errLogin
	}
	t, err := parseURL(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	if t.short {
		t, err = resolveSharedPost(ctx, &http.Client{Transport: pageTransport, Timeout: 14 * time.Second}, t)
		if err != nil {
			return nil, err
		}
	}
	page, err := e.fetch(ctx, t)
	if err != nil {
		return nil, err
	}
	post, err := publicPost(page, t.code)
	if err != nil {
		return nil, err
	}
	nodes, err := postItems(post)
	if err != nil {
		return nil, err
	}
	title := postTitle(post)
	results := make([]itemResult, len(nodes))
	ids := make(map[string]int)
	for _, n := range nodes {
		ids[n.mediaID()]++
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, n := range nodes {
		id := n.mediaID()
		if id == "" || ids[id] != 1 {
			results[i].err = fmt.Errorf("%w：Instagram 媒体身份缺失或重复", extractor.ErrUnsupportedMedia)
			continue
		}
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				results[i].err = ctx.Err()
				return
			}
			item := extractor.MediaItem{ID: id, PostID: t.code, Index: i + 1, Title: title, SourceURL: t.source}
			if len(nodes) > 1 {
				item.Title = fmt.Sprintf("%s %02d", title, i+1)
			}
			results[i] = e.nativeItem(ctx, t, item, n)
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if slices.ContainsFunc(results, func(r itemResult) bool { return r.supplement }) {
		tracks, supplementErr := e.supplement(ctx, t)
		for i, r := range results {
			if !r.supplement {
				continue
			}
			if supplementErr != nil {
				if r.err == nil && len(r.variants) == 0 {
					results[i].err = supplementErr
				}
				continue
			}
			if formats := tracks[r.item.ID]; len(formats) > 0 {
				results[i].variants = mergeVariants(r.variants, e.fallbackVariants(ctx, t, nodes[i], r.dash, formats))
			}
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	info := &extractor.MediaInfo{SiteID: SiteID, ID: t.code, Title: title, Author: post.User.Username, SourceURL: t.source, IsAnonymous: true}
	var failure error
	for _, r := range results {
		if len(r.variants) == 0 {
			info.UnavailableMedia++
			failure = firstError(failure, r.err)
			continue
		}
		setVariants(&r.item, r.variants)
		info.MediaItems = append(info.MediaItems, r.item)
	}
	if len(info.MediaItems) == 0 {
		if failure != nil {
			return nil, failure
		}
		return nil, fmt.Errorf("%w：Instagram 没有可下载的媒体规格", extractor.ErrUnsupportedMedia)
	}
	info.Type, info.CoverURL = info.MediaItems[0].Type, info.MediaItems[0].CoverURL
	return info, nil
}

func (e *Extractor) nativeItem(ctx context.Context, t target, item extractor.MediaItem, n postNode) itemResult {
	for _, c := range n.Images.Candidates {
		if IsMediaURL(c.URL) {
			item.CoverURL = c.URL
			break
		}
	}
	if item.CoverURL == "" && IsMediaURL(n.DisplayURL) {
		item.CoverURL = n.DisplayURL
	}
	out := itemResult{item: item}
	switch n.MediaType {
	case 1:
		out.item.Type = extractor.MediaTypeImage
		best, err := e.imageVariant(ctx, t, n)
		if err != nil {
			out.err = err
		} else {
			out.variants = []variant{best}
		}
	case 2:
		out.item.Type = extractor.MediaTypeVideo
		out.dash = parseDASH(n.DASH)
		if out.dash.protected {
			out.err = fmt.Errorf("%w：Instagram 视频含 DRM", extractor.ErrUnsupportedMedia)
			break
		}
		out.item.DurationSeconds = n.Duration
		if out.item.DurationSeconds <= 0 {
			out.item.DurationSeconds = out.dash.duration
		}
		out.variants = dashVariants(n, out.dash)
		seen := make(map[string]bool)
		for _, c := range n.Videos {
			if !IsMediaURL(c.URL) || seen[c.URL] {
				continue
			}
			seen[c.URL] = true
			spec, seconds, err := e.direct(ctx, t, n, c.URL)
			if err == nil {
				out.variants = mergeVariants(out.variants, []variant{spec})
				if out.item.DurationSeconds <= 0 {
					out.item.DurationSeconds = seconds
				}
			} else {
				out.err = firstError(out.err, err)
			}
			if len(seen) >= 2 || errors.Is(err, extractor.ErrAPIDenied) {
				break
			}
		}
		out.supplement = shortcode.MatchString(item.ID) && !errors.Is(out.err, extractor.ErrAPIDenied) &&
			(len(out.variants) == 0 || out.dash.unsupported)
	default:
		out.err = extractor.ErrUnsupportedMedia
	}
	return out
}

func (e *Extractor) imageVariant(ctx context.Context, t target, n postNode) (variant, error) {
	candidates := slices.Clone(n.Images.Candidates)
	if n.DisplayURL != "" {
		candidates = append(candidates, candidate{URL: n.DisplayURL})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		area := func(c candidate) int64 {
			if c.Width <= 0 || c.Height <= 0 {
				return int64(n.Width) * int64(n.Height)
			}
			if !fullAspect(c.Width, c.Height, n) {
				return -1
			}
			return int64(c.Width) * int64(c.Height)
		}
		return area(a) > area(b)
	})
	var best variant
	var failure error
	seen := make(map[string]bool)
	for _, c := range candidates {
		if len(seen) == 4 {
			break
		}
		if seen[c.URL] || !IsMediaURL(c.URL) {
			continue
		}
		seen[c.URL] = true
		p, err := probePrefix(ctx, e.client, t.source, c.URL, 64<<10)
		if err != nil {
			failure = firstError(failure, err)
			if errors.Is(err, extractor.ErrAPIDenied) {
				break
			}
			continue
		}
		cfg, format, err := imageFormat(p.data)
		if err != nil || !fullAspect(cfg.Width, cfg.Height, n) {
			continue
		}
		if int64(cfg.Width)*int64(cfg.Height) <= int64(best.stream.Width)*int64(best.stream.Height) {
			continue
		}
		key := fmt.Sprintf("image:%dx%d:%s", cfg.Width, cfg.Height, format)
		best = variant{stream: extractor.VideoStream{StreamKey: key, Container: format, Width: cfg.Width, Height: cfg.Height, Size: p.total, QualityLabel: "完整图片"},
			plan: extractor.MediaDownloadPlan{Kind: extractor.DownloadImage, Main: extractor.MediaDownloadTrack{URL: c.URL, Size: p.total, Range: p.ranged, Width: cfg.Width, Height: cfg.Height}}}
		if n.Width == cfg.Width && n.Height == cfg.Height {
			break
		}
	}
	if best.stream.StreamKey != "" {
		return best, nil
	}
	if failure == nil {
		failure = fmt.Errorf("%w：Instagram 未提供完整构图图片", extractor.ErrUnsupportedMedia)
	}
	return variant{}, failure
}

func fullAspect(w, h int, n postNode) bool {
	if n.Width <= 0 || n.Height <= 0 {
		return true
	}
	delta := int64(w)*int64(n.Height) - int64(h)*int64(n.Width)
	rounding := 2 * int64(max(n.Width, n.Height))
	return delta >= -rounding && delta <= rounding
}

func (e *Extractor) direct(ctx context.Context, t target, n postNode, address string) (variant, float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	p, err := probePrefix(ctx, e.client, t.source, address, 512<<10)
	if err != nil {
		return variant{}, 0, err
	}
	meta, err := videoProbe(ctx, p.data)
	if err != nil {
		return variant{}, 0, extractor.ErrUnsupportedMedia
	}
	var v extractor.VideoStream
	audio := false
	for _, s := range meta.Streams {
		switch s.Type {
		case "video":
			v.Width, v.Height, v.Codec, v.FrameRate = s.Width, s.Height, s.Codec, s.FrameRate
		case "audio":
			audio = true
		}
	}
	if v.Width <= 0 || v.Height <= 0 || downloader.NormalizeVideoCodec(v.Codec) == "" ||
		!audio && (n.HasAudio == nil || *n.HasAudio) || audio && n.HasAudio != nil && !*n.HasAudio {
		return variant{}, 0, extractor.ErrUnsupportedMedia
	}
	kind := extractor.DownloadProgressive
	if !audio {
		kind = extractor.DownloadSilent
	}
	v.StreamKey = fmt.Sprintf("mp4:%x", sha256.Sum256(p.data))
	v.Container, v.HasAudio, v.Size = "mp4", audio, p.total
	plan := extractor.MediaDownloadPlan{Kind: kind, Main: extractor.MediaDownloadTrack{URL: address, Size: p.total, Range: p.ranged, Codec: v.Codec, Width: v.Width, Height: v.Height,
		PrefixBytes: len(p.data), PrefixHash: strings.TrimPrefix(v.StreamKey, "mp4:")}}
	return variant{stream: v, plan: plan}, meta.Seconds(), nil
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
			return nil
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
		s := extractor.VideoStream{StreamKey: key, Container: "mp4", Width: v.track.Width, Height: v.track.Height,
			Codec: v.track.Codec, FrameRate: v.fps, Bandwidth: v.bandwidth, HasAudio: kind == extractor.DownloadMux}
		if v.track.Size > 0 && (silent || audio.track.Size > 0) {
			s.Size = v.track.Size + audio.track.Size
		} else if v.bandwidth > 0 && v.bandwidth <= 1_000_000_000 && d.duration > 0 && (silent || audio.bandwidth > 0 && audio.bandwidth <= 1_000_000_000) {
			s.SizeEstimate = int64(float64(v.bandwidth+audio.bandwidth) * d.duration / 8)
		}
		results = append(results, variant{stream: s, plan: extractor.MediaDownloadPlan{Kind: kind, Main: v.track, Audio: audio.track}})
	}
	return results
}

func mergeVariants(left, right []variant) []variant {
	for _, spec := range right {
		if !slices.ContainsFunc(left, func(other variant) bool {
			return other.stream.StreamKey == spec.stream.StreamKey ||
				sameTrackURLs(other.plan, spec.plan) && sameMediaPlan(other.plan, spec.plan)
		}) {
			left = append(left, spec)
		}
	}
	return left
}

func fpsRate(raw string) float64 {
	a, b, split := strings.Cut(raw, "/")
	n, _ := strconv.ParseFloat(a, 64)
	if !split {
		return n
	}
	d, _ := strconv.ParseFloat(b, 64)
	if d <= 0 {
		return 0
	}
	return n / d
}

func setVariants(item *extractor.MediaItem, specs []variant) {
	sort.SliceStable(specs, func(i, j int) bool {
		a, b := specs[i].stream, specs[j].stream
		for _, pair := range [][2]float64{
			{float64(min(a.Width, a.Height)), float64(min(b.Width, b.Height))},
			{float64(a.Width) * float64(a.Height), float64(b.Width) * float64(b.Height)},
			{fpsRate(a.FrameRate), fpsRate(b.FrameRate)},
		} {
			if pair[0] != pair[1] {
				return pair[0] > pair[1]
			}
		}
		if a.Bandwidth > 0 && b.Bandwidth > 0 && a.Bandwidth != b.Bandwidth {
			return a.Bandwidth > b.Bandwidth
		}
		if aCodec, bCodec := codecPriority(a.Codec), codecPriority(b.Codec); aCodec != bCodec {
			return aCodec > bCodec
		}
		aDirect, bDirect := specs[i].plan.Main.PrefixBytes > 0, specs[j].plan.Main.PrefixBytes > 0
		if aDirect != bDirect {
			return aDirect
		}
		return a.StreamKey < b.StreamKey
	})
	item.DownloadPlans = make(map[string]extractor.MediaDownloadPlan, len(specs))
	labels := make(map[string]int)
	for i := range specs {
		s := &specs[i].stream
		s.ID = i
		if item.Type == extractor.MediaTypeVideo {
			rate := fpsRate(s.FrameRate)
			s.QualityLabel = fmt.Sprintf("%dP", min(s.Width, s.Height))
			if rate > 0 && rate <= 240 {
				s.FrameRate = strconv.FormatFloat(rate, 'f', 0, 64)
			} else {
				s.FrameRate = ""
			}
			if rate >= 50 && rate <= 240 {
				s.QualityLabel += s.FrameRate
			}
			labels[s.QualityLabel]++
		}
	}
	detailCounts := make(map[string]int)
	for i := range specs {
		s := &specs[i].stream
		if labels[s.QualityLabel] > 1 {
			if codec := downloader.NormalizeVideoCodec(s.Codec); codec != "" {
				s.QualityLabel += " · " + strings.ToUpper(codec)
			}
			if s.Bandwidth > 0 {
				s.QualityLabel += fmt.Sprintf(" · %.2f Mbps", float64(s.Bandwidth)/1e6)
			}
		}
		detailCounts[s.QualityLabel]++
	}
	labelCounts := make(map[string]int)
	for _, spec := range specs {
		s := spec.stream
		if item.Type == extractor.MediaTypeVideo && detailCounts[s.QualityLabel] > 1 {
			label := s.QualityLabel
			labelCounts[label]++
			s.QualityLabel = fmt.Sprintf("%s · 版本 %d", label, labelCounts[label])
		}
		item.ProgressiveStreams = append(item.ProgressiveStreams, s)
		item.DownloadPlans[s.StreamKey] = spec.plan
	}
}

func codecPriority(codec string) int {
	switch downloader.NormalizeVideoCodec(codec) {
	case "av1":
		return 3
	case "hevc":
		return 2
	case "avc":
		return 1
	default:
		return 0
	}
}

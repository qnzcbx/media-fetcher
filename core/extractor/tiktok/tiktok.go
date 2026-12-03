package tiktok

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/httpguard"
)

type Extractor struct{}

func New() *Extractor                    { return &Extractor{} }
func (*Extractor) SiteID() string        { return SiteID }
func (*Extractor) Match(raw string) bool { return CleanSource(raw) != "" }

func (*Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	b := NewDownloadBatch(raw)
	defer b.Close()
	return b.Extract(ctx, opt)
}

// DownloadBatch 持有同一帖子的匿名会话。预览快照和实际下载分别持有自己的批次。
type DownloadBatch struct {
	source         string
	lifetime       context.Context
	cancel         context.CancelFunc
	client         *http.Client
	ref            string
	covers         map[string]string
	coverToken     string
	info           *extractor.MediaInfo
	variants       map[string]map[string]variant
	refreshed      bool
	refreshErr     error
	supplemented   bool
	readPage       func(context.Context, target, http.CookieJar) (pageData, target, error)
	readSupplement func(context.Context, target) ([][]string, error)
	mediaClient    func(http.CookieJar) *http.Client
	previewSlots   chan struct{}
}

func NewDownloadBatch(raw string) *DownloadBatch {
	ctx, cancel := context.WithCancel(context.Background())
	return &DownloadBatch{source: CleanSource(raw), lifetime: ctx, cancel: cancel, readPage: extract,
		readSupplement: ytdlpCandidates, mediaClient: newMediaClient, previewSlots: make(chan struct{}, 4)}
}

func (b *DownloadBatch) Close() {
	b.cancel()
	if b.client != nil {
		b.client.CloseIdleConnections()
	}
}

func newMediaClient(jar http.CookieJar) *http.Client {
	return &http.Client{Transport: httpguard.NewTransport(mediaHost), Jar: jar, Timeout: 3 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 || !mediaURL(req.URL.String()) {
				return fmt.Errorf("%w：TikTok 媒体跳转超出 CDN 范围", extractor.ErrAPIDenied)
			}
			if object := imageObjectKey(via[0].URL); object != "" && imageObjectKey(req.URL) != object {
				return fmt.Errorf("%w：TikTok 图片跳转改变了媒体对象", extractor.ErrAPIDenied)
			}
			req.Header.Del("Cookie")
			req.Header.Del("Authorization")
			return nil
		}}
}

func (b *DownloadBatch) Extract(ctx context.Context, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if opt.AccountID != "" || opt.RequireAuth {
		return nil, fmt.Errorf("%w：TikTok 当前仅支持匿名解析", extractor.ErrAPIDenied)
	}
	if b.info != nil {
		return b.info, nil
	}
	return b.load(ctx, "")
}

func (b *DownloadBatch) load(ctx context.Context, expectedPost string) (*extractor.MediaInfo, error) {
	if err := b.lifetime.Err(); err != nil {
		return nil, err
	}
	start, err := parseTarget(b.source)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 85*time.Second)
	defer cancel()
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return nil, err
	}
	page, resolved, err := b.readPage(ctx, start, jar)
	if err != nil {
		return nil, err
	}
	if expectedPost != "" && resolved.id != expectedPost || resolved.kind == "photo" && page.Post.ImagePost == nil {
		return nil, extractor.ErrResourceExpired
	}
	client := b.mediaClient(jar)
	if b.client != nil {
		b.client.CloseIdleConnections()
	}
	b.client, b.ref = client, resolved.address
	b.info = nil
	b.supplemented = false
	b.covers, b.coverToken = make(map[string]string), "tiktok-cover:"+rand.Text()
	b.variants = make(map[string]map[string]variant)
	p := page.Post
	title := strings.Join(strings.Fields(p.Caption), " ")
	if runes := []rune(title); len(runes) > 120 {
		title = string(runes[:120])
	}
	if title == "" {
		title = "TikTok " + resolved.id
	}
	kind := "video"
	if p.ImagePost != nil {
		kind = "photo"
	}
	source := CleanSource("https://www.tiktok.com/@" + p.Author.Handle + "/" + kind + "/" + resolved.id)
	if source == "" {
		source = resolved.address
	}
	info := &extractor.MediaInfo{SiteID: SiteID, ID: resolved.id, Title: title,
		Author: p.Author.Handle, IsAnonymous: true, SourceURL: source}
	if p.ImagePost != nil {
		err = b.addImages(ctx, info, p.ImagePost.Images)
	} else {
		err = b.addVideo(ctx, info, p, resolved)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	info.Type, info.CoverURL = info.MediaItems[0].Type, info.MediaItems[0].CoverURL
	b.info = info
	return info, nil
}

func (b *DownloadBatch) cover(address string, index int) string {
	if !mediaURL(address) {
		return ""
	}
	key := fmt.Sprintf("%s:%d", b.coverToken, index)
	b.covers[key] = address
	return key
}

// Preview 仅接受本批次生成的封面标识，签名地址和会话均留在 Go 内存。
func (b *DownloadBatch) Preview(ctx context.Context, key string) ([]byte, string, error) {
	address, ok := b.covers[key]
	if !ok || b.lifetime.Err() != nil {
		return nil, "", extractor.ErrResourceExpired
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	stop := context.AfterFunc(b.lifetime, cancel)
	defer cancel()
	defer stop()
	select {
	case b.previewSlots <- struct{}{}:
		defer func() { <-b.previewSlots }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", extractor.ErrUnsupportedMedia
	}
	downloader.ApplySafeHeaders(req, nil, "", b.ref)
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, "", networkError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", statusError(resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil {
		return nil, "", networkError(ctx, err)
	}
	if len(data) > 2<<20 {
		return nil, "", fmt.Errorf("%w：TikTok 封面图片过大", extractor.ErrUnsupportedMedia)
	}
	return data, resp.Header.Get("Content-Type"), nil
}

func parallelProbe(ctx context.Context, count int, probe func(int)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i := 0; i < count; i++ {
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
				probe(i)
			case <-ctx.Done():
			}
		})
	}
	wg.Wait()
}

func (b *DownloadBatch) addImages(ctx context.Context, info *extractor.MediaInfo, images []imageEntry) error {
	if len(images) == 0 || len(images) > maxItems {
		return fmt.Errorf("%w：TikTok 图集数量不受支持", extractor.ErrUnsupportedMedia)
	}
	type entry struct {
		id   string
		urls []string
		spec variant
		err  error
	}
	entries := make([]entry, len(images))
	counts := make(map[string]int)
	for i, img := range images {
		urls := mediaLinks(img.Image.URLs, 8)
		id := imageID(urls)
		entries[i] = entry{id: id, urls: urls}
		counts[id]++
	}
	parallelProbe(ctx, len(images), func(i int) {
		e := &entries[i]
		if e.id != "" && counts[e.id] == 1 {
			e.spec, e.err = probeImage(ctx, b.client, b.ref, images[i], e.urls)
		}
	})
	var failure error
	for i, e := range entries {
		if e.spec.stream.StreamKey == "" {
			info.UnavailableMedia++
			failure = preferredError(failure, e.err)
			continue
		}
		item := extractor.MediaItem{ID: e.id, PostID: info.ID, Index: i + 1,
			Type: extractor.MediaTypeImage, Title: fmt.Sprintf("%s %02d", info.Title, i+1),
			SourceURL: info.SourceURL, CoverURL: b.cover(e.spec.plan.Main.URL, i+1)}
		b.addItem(info, item, []variant{e.spec})
	}
	if len(info.MediaItems) == 0 {
		return preferredError(failure, fmt.Errorf("%w：TikTok 图集没有可确认身份和构图的图片", extractor.ErrUnsupportedMedia))
	}
	return nil
}

func (b *DownloadBatch) probeVideos(ctx context.Context, groups [][]string) ([]variant, error) {
	type result struct {
		spec variant
		err  error
	}
	output := make([]result, min(len(groups), maxVideoCandidates))
	parallelProbe(ctx, len(output), func(i int) {
		output[i].spec, output[i].err = probeVideo(ctx, b.client, b.ref, groups[i])
	})
	var specs []variant
	var failure error
	for _, r := range output {
		if r.err != nil {
			failure = preferredError(failure, r.err)
		} else if r.spec.stream.StreamKey != "" {
			specs = append(specs, r.spec)
		}
	}
	return specs, failure
}

func (b *DownloadBatch) addVideo(ctx context.Context, info *extractor.MediaInfo, p *post, resolved target) error {
	groups := make([][]string, 0, maxVideoCandidates)
	for _, row := range p.Video.BitrateInfo[:min(len(p.Video.BitrateInfo), maxVideoCandidates-2)] {
		if row.Format == "" || strings.EqualFold(row.Format, "mp4") {
			if urls := mediaLinks(row.PlayAddr.URLs, maxMirrors); len(urls) > 0 {
				groups = append(groups, urls)
			}
		}
	}
	for _, raw := range []string{p.Video.PlayAddr, p.Video.DownloadAddr} {
		if mediaURL(raw) && !slices.ContainsFunc(groups, func(urls []string) bool { return slices.Contains(urls, raw) }) {
			groups = append(groups, []string{raw})
		}
	}
	specs, err := b.probeVideos(ctx, groups)
	if len(specs) == 0 && ctx.Err() == nil && !errors.Is(err, extractor.ErrAPIDenied) {
		var fallbackErr error
		specs, fallbackErr = b.supplement(ctx, resolved)
		err = preferredError(err, fallbackErr)
	}
	if len(specs) == 0 {
		return preferredError(err, fmt.Errorf("%w：TikTok 没有已验证的完整 MP4 视频", extractor.ErrUnsupportedMedia))
	}
	sort.SliceStable(specs, func(i, j int) bool {
		a, b := specs[i], specs[j]
		if a.stream.HasAudio != b.stream.HasAudio {
			return a.stream.HasAudio
		}
		if pixels, other := a.stream.Width*a.stream.Height, b.stream.Width*b.stream.Height; pixels != other {
			return pixels > other
		}
		if a.rate != b.rate {
			return a.rate > b.rate
		}
		if a.stream.Bandwidth != b.stream.Bandwidth {
			return a.stream.Bandwidth > b.stream.Bandwidth
		}
		return a.stream.StreamKey < b.stream.StreamKey
	})
	seconds := specs[0].seconds
	info.Duration = time.Duration(seconds * float64(time.Second))
	b.addItem(info, extractor.MediaItem{ID: info.ID, PostID: info.ID, Index: 1, Title: info.Title, SourceURL: info.SourceURL,
		Type: extractor.MediaTypeVideo, DurationSeconds: seconds, CoverURL: b.cover(p.Video.Cover, 1)}, specs)
	return nil
}

func (b *DownloadBatch) addItem(info *extractor.MediaInfo, item extractor.MediaItem, specs []variant) {
	item.DownloadPlans = make(map[string]extractor.MediaDownloadPlan, len(specs))
	b.variants[item.ID] = make(map[string]variant, len(specs))
	labels := make(map[string]int)
	for _, spec := range specs {
		s := spec.stream
		if existing, ok := b.variants[item.ID][s.StreamKey]; ok {
			urls := append([]string{existing.plan.Main.URL}, existing.mirrors...)
			urls = append(urls, spec.plan.Main.URL)
			urls = append(urls, spec.mirrors...)
			existing.mirrors = mediaLinks(urls, maxMirrors)[1:]
			b.variants[item.ID][s.StreamKey] = existing
			continue
		}
		s.ID = len(item.ProgressiveStreams)
		if item.Type == extractor.MediaTypeVideo {
			label := fmt.Sprintf("%d×%d · %s", s.Width, s.Height, strings.ToUpper(s.Codec))
			if s.FrameRate != "" {
				label += " · " + s.FrameRate + " fps"
			}
			if s.Bandwidth > 0 {
				label += fmt.Sprintf(" · %.2f Mbps", float64(s.Bandwidth)/1e6)
			}
			if !s.HasAudio {
				label += " · 无声"
			}
			labels[label]++
			s.QualityLabel = label
			if labels[label] > 1 {
				s.QualityLabel += fmt.Sprintf(" · 版本 %d", labels[label])
			}
		}
		item.ProgressiveStreams = append(item.ProgressiveStreams, s)
		item.DownloadPlans[s.StreamKey] = spec.plan
		b.variants[item.ID][s.StreamKey] = spec
	}
	info.MediaItems = append(info.MediaItems, item)
}

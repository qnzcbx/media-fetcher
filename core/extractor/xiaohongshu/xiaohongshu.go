package xiaohongshu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
)

// Extractor 实现纯 Go 匿名小红书原生解析器（基于官方 Mobile H5 SSR）。
// 支持普通图文、多图原图、原画及多画质视频、实况照片双轨与完整正文归档。
type Extractor struct {
	fetch  func(context.Context, target) (pageResponse, error)
	client *http.Client
	probe  func(context.Context, string, int) (prefixProbe, error)
}

func New() *Extractor {
	pageClient := &http.Client{
		Transport: newSafeTransport(isPageHost),
		Timeout:   20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 || !isPageHost(req.URL.Hostname()) {
				return extractor.ErrAPIDenied
			}
			// 重定向时强制升级并清理敏感请求头
			req.Header.Del("Cookie")
			req.Header.Del("Authorization")
			req.Header.Set("User-Agent", mobileUA)
			return nil
		},
	}
	e := &Extractor{
		fetch: func(ctx context.Context, t target) (pageResponse, error) {
			return fetchPage(ctx, pageClient, t)
		},
		client: MediaClient(15 * time.Second),
	}
	e.probe = e.probePrefix
	return e
}

func (*Extractor) SiteID() string        { return SiteID }
func (*Extractor) Match(raw string) bool { _, err := parseURL(raw); return err == nil }

func (e *Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opt.RequireAuth || opt.AccountID != "" {
		return nil, fmt.Errorf("%w：小红书当前仅支持匿名公开分享链接访问", extractor.ErrAPIDenied)
	}
	t, err := parseURL(raw)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()

	page, err := e.fetch(ctx, t)
	if err != nil {
		return nil, err
	}
	note, err := extractNoteFromHTML(page.body, t, page.finalURL)
	if err != nil {
		return nil, err
	}

	canonical := SafeCanonicalURL(note.NoteID)
	// 访问来源优先级：用户输入官方短链时保留短链（不含裸 token 且支持后续重解析）；
	// 输入完整链接时保留仅含 xsec_token/xsec_source 的清洗后链接以支持当前任务下载与刷新。
	runtimeSource := t.sourceURL
	if runtimeSource == "" {
		runtimeSource = canonical
	}

	author := noteAuthorName(note.User)
	baseTitle := strings.TrimSpace(note.Title)
	if baseTitle == "" {
		baseTitle = deriveFallbackTitle(cleanNoteDesc(note.Desc), author, note.NoteID)
	}

	var (
		readyItems        []extractor.MediaItem
		articleImages     []articleImageSpec
		unavailable       int
		unavailableImages int
		firstErr          error
		duration          time.Duration
	)

	if note.Type == "video" && note.Video != nil {
		variants, durSec, vErr := e.buildVideoVariants(ctx, note)
		if vErr != nil {
			firstErr = vErr
			unavailable++
		} else {
			duration = time.Duration(durSec * float64(time.Second))
			cover := ""
			if len(note.ImageList) > 0 {
				cover = pickPreviewCover(note.ImageList[0])
			}
			item := extractor.MediaItem{
				ID:              makeMediaID("vid", 1, note.NoteID),
				PostID:          note.NoteID,
				Index:           1,
				Type:            extractor.MediaTypeVideo,
				Title:           baseTitle,
				CoverURL:        cover,
				DurationSeconds: durSec,
				SourceURL:       canonical,
			}
			attachVariants(&item, variants)
			readyItems = append(readyItems, item)
		}
		// 视频笔记如含封面图，同步提供给文章归档作为静态封面引用
		if len(note.ImageList) > 0 {
			if cov := pickPreviewCover(note.ImageList[0]); cov != "" {
				articleImages = append(articleImages, articleImageSpec{
					photoIndex: 1,
					url:        cov,
					ext:        "jpg",
				})
			}
		}
	} else {
		// 图文及实况笔记：并发探测原图规格，严格保留 imageList 原始顺序，控制总数不超过 maxMediaItems
		type photoProbeResult struct {
			variants      []mediaVariant
			articleImgURL string
			liveVariants  []mediaVariant
			liveDurSec    float64
			err           error
		}
		imgCount := len(note.ImageList)
		results := make([]photoProbeResult, imgCount)
		var wg sync.WaitGroup
		slots := make(chan struct{}, 4)

		for i, img := range note.ImageList {
			wg.Add(1)
			go func(idx int, im xhsImage) {
				defer wg.Done()
				select {
				case slots <- struct{}{}:
					defer func() { <-slots }()
				case <-ctx.Done():
					results[idx].err = ctx.Err()
					return
				}
				liveVars, liveDur := buildLiveVideoVariants(im)
				isLive := len(liveVars) > 0
				vars, artURL, pErr := e.buildImageVariants(ctx, im, isLive)
				results[idx] = photoProbeResult{
					variants:      vars,
					articleImgURL: artURL,
					liveVariants:  liveVars,
					liveDurSec:    liveDur,
					err:           pErr,
				}
			}(i, img)
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		// 按原帖顺序组装 MediaItems；同一实况照片输出相邻的静态图与动态视频（同基础文件名、不同稳定 ID 与顺序 Index）
		multiMedia := imgCount > 1
		if !multiMedia && imgCount == 1 && len(results[0].liveVariants) > 0 {
			multiMedia = true
		}

		seqIndex := 0
		for i, img := range note.ImageList {
			photoNum := i + 1
			res := results[i]
			seed := strings.TrimSpace(img.FileID)
			if seed == "" {
				seed = fmt.Sprintf("%s#%d", note.NoteID, photoNum)
			}
			cover := pickPreviewCover(img)

			if len(res.variants) == 0 {
				unavailable++
				unavailableImages++
				if firstErr == nil {
					firstErr = res.err
				}
			} else {
				if len(readyItems) < maxMediaItems {
					seqIndex++
					title := baseTitle
					if multiMedia {
						title = fmt.Sprintf("%s %02d", baseTitle, photoNum)
					}
					item := extractor.MediaItem{
						ID:        makeMediaID("img", photoNum, seed),
						PostID:    note.NoteID,
						Index:     seqIndex,
						Type:      extractor.MediaTypeImage,
						Title:     title,
						CoverURL:  cover,
						SourceURL: canonical,
					}
					attachVariants(&item, res.variants)
					readyItems = append(readyItems, item)
				} else {
					unavailable++
				}

				if res.articleImgURL != "" {
					ext := res.variants[0].stream.Container
					if ext == "heic" {
						ext = "jpg"
					}
					var backups []string
					if cover != "" && cover != res.articleImgURL {
						backups = []string{cover}
					}
					articleImages = append(articleImages, articleImageSpec{
						photoIndex: photoNum,
						url:        res.articleImgURL,
						backupURLs: backups,
						ext:        ext,
						isLive:     len(res.liveVariants) > 0,
					})
				}
			}

			if len(res.liveVariants) > 0 {
				if len(readyItems) < maxMediaItems {
					seqIndex++
					liveTitle := fmt.Sprintf("%s %02d_live", baseTitle, photoNum)
					item := extractor.MediaItem{
						ID:              makeMediaID("live", photoNum, seed),
						PostID:          note.NoteID,
						Index:           seqIndex,
						Type:            extractor.MediaTypeVideo,
						Title:           liveTitle,
						CoverURL:        cover,
						DurationSeconds: res.liveDurSec,
						SourceURL:       canonical,
					}
					attachVariants(&item, res.liveVariants)
					readyItems = append(readyItems, item)
				} else {
					unavailable++
				}
			}
		}
	}

	article := buildArticleWork(note, canonical, articleImages, unavailableImages)

	if len(readyItems) == 0 && article == nil {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("%w：该小红书笔记没有可下载的媒体或公开正文", extractor.ErrUnsupportedMedia)
	}

	info := &extractor.MediaInfo{
		SiteID:           SiteID,
		ID:               note.NoteID,
		Title:            baseTitle,
		Author:           author,
		Duration:         duration,
		SourceURL:        runtimeSource,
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

func attachVariants(item *extractor.MediaItem, variants []mediaVariant) {
	item.ProgressiveStreams = make([]extractor.VideoStream, 0, len(variants))
	item.DownloadPlans = make(map[string]extractor.MediaDownloadPlan, len(variants))
	for _, v := range variants {
		item.ProgressiveStreams = append(item.ProgressiveStreams, v.stream)
		item.DownloadPlans[v.stream.StreamKey] = v.plan
	}
}

// --- 批次下载与主备 CDN / 过期链接刷新 ---

// DownloadBatch 在单次下载任务中复用小红书受信任 CDN 客户端，并在签名过期时执行单次重新解析刷新。
type DownloadBatch struct {
	ext        *Extractor
	source     string
	client     *http.Client
	mu         sync.Mutex
	refreshed  bool
	latest     *extractor.MediaInfo
	refreshErr error
}

func NewDownloadBatch(ext *Extractor, source string) *DownloadBatch {
	return &DownloadBatch{
		ext:    ext,
		source: source,
		client: MediaClient(5 * time.Minute),
	}
}

func (b *DownloadBatch) Extract(ctx context.Context, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	return b.ext.Extract(ctx, b.source, opt)
}

func (b *DownloadBatch) Download(
	ctx context.Context,
	item extractor.MediaItem,
	stream extractor.VideoStream,
	work string,
	report downloader.MediaPlanProgress,
) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	plan, ok := item.DownloadPlans[stream.StreamKey]
	if !ok {
		return "", "", extractor.ErrResourceExpired
	}

	path, format, err := b.downloadWithBackups(ctx, plan, stream, work, "first", report)
	if err == nil || ctx.Err() != nil {
		return path, format, err
	}
	if !errors.Is(err, extractor.ErrResourceExpired) && !errors.Is(err, extractor.ErrNetworkFailed) {
		return "", "", err
	}

	// CDN 签名过期或节点故障时，单次重新解析并按相同 PostID + MediaID + StreamKey 匹配刷新后的地址。
	b.mu.Lock()
	if !b.refreshed {
		b.refreshed = true
		b.latest, b.refreshErr = b.ext.Extract(ctx, b.source, extractor.ExtractOptions{})
	}
	latest, rErr := b.latest, b.refreshErr
	b.mu.Unlock()

	if rErr != nil {
		return "", "", rErr
	}
	freshPlan, freshStream, exists := matchRefreshedPlan(latest, item, stream.StreamKey)
	if !exists {
		return "", "", extractor.ErrResourceExpired
	}
	return b.downloadWithBackups(ctx, freshPlan, freshStream, work, "retry", report)
}

func matchRefreshedPlan(latest *extractor.MediaInfo, item extractor.MediaItem, key string) (extractor.MediaDownloadPlan, extractor.VideoStream, bool) {
	if latest == nil || latest.ID != item.PostID {
		return extractor.MediaDownloadPlan{}, extractor.VideoStream{}, false
	}
	for _, cand := range latest.MediaItems {
		if cand.ID != item.ID || cand.Type != item.Type {
			continue
		}
		p, ok := cand.DownloadPlans[key]
		if !ok {
			continue
		}
		for _, s := range cand.ProgressiveStreams {
			if s.StreamKey == key {
				return p, s, true
			}
		}
	}
	return extractor.MediaDownloadPlan{}, extractor.VideoStream{}, false
}

func (b *DownloadBatch) downloadWithBackups(
	ctx context.Context,
	plan extractor.MediaDownloadPlan,
	stream extractor.VideoStream,
	work, attempt string,
	report downloader.MediaPlanProgress,
) (string, string, error) {
	urls := make([]string, 0, 1+len(stream.BackupURLs))
	if plan.Main.URL != "" {
		urls = append(urls, plan.Main.URL)
	} else if stream.URL != "" {
		urls = append(urls, stream.URL)
	}
	for _, bu := range stream.BackupURLs {
		if bu != "" && bu != urls[0] {
			urls = append(urls, bu)
		}
	}
	if len(urls) == 0 {
		return "", "", extractor.ErrResourceExpired
	}

	dir, err := downloader.WorkSubdirectory(work, attempt)
	if err != nil {
		return "", "", err
	}

	stage := "video"
	maxBytes := int64(maxVideoBytes)
	filename := "source.mp4"
	if plan.Kind == extractor.DownloadImage {
		stage = "images"
		maxBytes = maxImageBytes
		filename = "source.bin"
	}

	var lastErr error
	for i, rawURL := range urls {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		if !IsMediaURL(rawURL) {
			lastErr = extractor.ErrAPIDenied
			continue
		}
		opts := downloader.DownloadOptions{
			OutputDir:    dir,
			Filename:     fmt.Sprintf("%d_%s", i, filename),
			Headers:      map[string]string{"User-Agent": mobileUA, "Referer": "https://www.xiaohongshu.com/"},
			ExpectedSize: plan.Main.Size,
			MaxBytes:     maxBytes,
			Resume:       downloader.PersistentWorkspace(ctx) && i == 0,
		}
		if report != nil {
			opts.OnProgress = func(n, size int64) { report(stage, n, size, n, size) }
		}
		path, dlErr := downloader.New(b.client).Download(ctx, nil, rawURL, opts)
		if dlErr != nil {
			if ctx.Err() != nil || downloader.IsRateLimited(dlErr) {
				return "", "", dlErr
			}
			lastErr = mapDownloadError(dlErr)
			continue
		}
		realExt, valErr := validateDownloadedFile(ctx, path, plan.Kind, stream.Container)
		if valErr != nil {
			lastErr = valErr
			continue
		}
		return path, realExt, nil
	}
	return "", "", lastErr
}

func mapDownloadError(err error) error {
	var status *downloader.HTTPStatusError
	if errors.As(err, &status) {
		switch status.Code {
		case http.StatusTooManyRequests:
			return errRateLimited
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusGone:
			return extractor.ErrResourceExpired
		case http.StatusNotFound:
			return extractor.ErrResourceExpired
		default:
			return fmt.Errorf("%w：小红书媒体下载异常（HTTP %d）", extractor.ErrNetworkFailed, status.Code)
		}
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%w：小红书媒体连接失败", extractor.ErrNetworkFailed)
	}
	if errors.Is(err, downloader.ErrIncompleteDownload) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w：小红书媒体传输未完成", extractor.ErrNetworkFailed)
	}
	return err
}

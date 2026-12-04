package media

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
)

// 联合集合与作品身份，并限制平台退避后只读当前任务已经完成的章节。
func mergeEPUBChapter(ctx context.Context, merged *lofterDocument, ext extractor.Extractor, collection *extractor.MediaInfo,
	item extractor.LofterCollectionItem, number int, fetch LofterImageDownload, sitePause error) error {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte("lofter\x00"+collection.ID+"\x00"+collection.UsedAccountID+"\x00"+item.ID)))
	var dir string
	var err error
	persistent := downloader.PersistentWorkspace(ctx)
	if persistent {
		dir, _, err = downloader.ResourceWorkspace(ctx, "epub-chapter:"+key)
	} else {
		// CLI 的章节资源保留至封装结束。
		dir, err = downloader.WorkSubdirectory(merged.work, key)
	}
	if err != nil {
		return err
	}
	if chapter, assets, ok := ebook.RestoreChapter(ctx, dir, key); ok {
		merged.epubChapters = append(merged.epubChapters, chapter)
		merged.epubImages = append(merged.epubImages, assets...)
		return nil
	}
	if sitePause != nil {
		return sitePause
	}
	for attempt := 0; ; attempt++ {
		finish, err := beginLofterEPUBRequest(ctx)
		if err != nil {
			return err
		}
		work, err := loadLofterCollectionWork(ctx, ext, item, collection.UsedAccountID)
		chapterDoc := newLofterDocument(dir, "epub", "")
		chapterDoc.referencePrefix = key + "-"
		if err == nil {
			err = chapterDoc.add(ctx, number, work, fetch)
		}
		finish(err)
		if err == nil {
			chapter := chapterDoc.epubChapters[0]
			if persistent {
				if err = ebook.CheckpointChapter(ctx, dir, key, chapter, chapterDoc.epubImages); err != nil {
					return err
				}
			}
			merged.epubChapters = append(merged.epubChapters, chapter)
			merged.epubImages = append(merged.epubImages, chapterDoc.epubImages...)
			return nil
		}
		if attempt > 0 || lofterEPUBBackoff(err) || !errors.Is(err, extractor.ErrNetworkFailed) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func lofterEPUBBackoff(err error) bool {
	return downloader.IsRateLimited(err) || errors.Is(err, lofter.ErrRateLimited)
}

func lofterEPUBTemporary(err error) bool {
	return lofterEPUBBackoff(err) || errors.Is(err, extractor.ErrNetworkFailed)
}

var lofterEPUBRequestGate = make(chan struct{}, 1)

// 由 gate 独占保护；多合集共享章节请求间隔及平台退避。
var lofterEPUBNextRequest, lofterEPUBBlockedUntil time.Time

func beginLofterEPUBRequest(ctx context.Context) (func(error), error) {
	select {
	case lofterEPUBRequestGate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	now := time.Now()
	if now.Before(lofterEPUBBlockedUntil) {
		<-lofterEPUBRequestGate
		return nil, lofter.ErrRateLimited
	}
	if wait := lofterEPUBNextRequest.Sub(now); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			<-lofterEPUBRequestGate
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return func(err error) {
		now := time.Now()
		lofterEPUBNextRequest = now.Add(250 * time.Millisecond)
		if lofterEPUBBackoff(err) {
			lofterEPUBBlockedUntil = now.Add(30 * time.Second)
			var rate *lofter.RateLimitError
			if errors.As(err, &rate) && rate.RetryAt.After(lofterEPUBBlockedUntil) {
				lofterEPUBBlockedUntil = rate.RetryAt
			}
		}
		<-lofterEPUBRequestGate
	}, nil
}

// ResolveLofterArchive 在恢复时同样保护目录请求，并在临时失败时保留已有章节。
func ResolveLofterArchive(ctx context.Context, ext extractor.Extractor, raw string, opt extractor.ExtractOptions, archive LofterArchiveOptions) (*extractor.MediaInfo, error) {
	if !archive.Merge || archive.Format != "epub" {
		return ext.Extract(ctx, raw, opt)
	}
	finish, err := beginLofterEPUBRequest(ctx)
	if err != nil {
		if downloader.PersistentWorkspace(ctx) && lofterEPUBTemporary(err) {
			return nil, errors.Join(ErrLofterArchivePending, err)
		}
		return nil, err
	}
	info, err := ext.Extract(ctx, raw, opt)
	finish(err)
	if ctx.Err() == nil && downloader.PersistentWorkspace(ctx) && lofterEPUBTemporary(err) {
		return nil, errors.Join(ErrLofterArchivePending, err)
	}
	return info, err
}

package media

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
)

func loadLofterCollectionWork(ctx context.Context, ext extractor.Extractor, item extractor.LofterCollectionItem, accountID string) (*extractor.MediaInfo, error) {
	if item.Unavailable || item.SourceURL == "" {
		return nil, fmt.Errorf("%w: 作品不可访问", extractor.ErrAPIDenied)
	}
	work, err := ext.Extract(ctx, item.SourceURL, extractor.ExtractOptions{AccountID: accountID, RequireAuth: accountID != ""})
	if err != nil {
		return nil, err
	}
	if accountID != "" && accountID != work.UsedAccountID {
		return nil, extractor.ErrCredentialExpired
	}
	if work.SiteID != lofter.SiteID || work.ID != item.ID || work.LofterWork == nil {
		return nil, extractor.ErrResourceExpired
	}
	return work, nil
}

func downloadableLofterImages(images []extractor.ImageItem) []extractor.ImageItem {
	return slices.DeleteFunc(slices.Clone(images), func(item extractor.ImageItem) bool { return item.URL == "" })
}

// CheckLofterCollectionImages 只补查状态未知的篇目，保留顺序，单篇失败仍标记为未知。
func CheckLofterCollectionImages(ctx context.Context, ext extractor.Extractor, works []extractor.LofterCollectionItem, accountID string) []extractor.LofterCollectionItem {
	result := slices.Clone(works)
	var pending []int
	for index, item := range result {
		if item.ImageCount == nil && !item.Unavailable {
			pending = append(pending, index)
		}
	}
	workers := min(3, len(pending))
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < len(pending) && ctx.Err() == nil; i += workers {
				index := pending[i]
				itemCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				work, err := loadLofterCollectionWork(itemCtx, ext, result[index], accountID)
				cancel()
				if err == nil {
					count := len(downloadableLofterImages(work.Images))
					result[index].ImageCount = &count
				}
			}
		})
	}
	wg.Wait()
	return result
}

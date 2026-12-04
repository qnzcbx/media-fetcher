package media

import (
	"context"
	"slices"
	"sync"
	"testing"

	"media-fetcher/core/extractor"
)

func TestLofterCollectionChecksOnlyUnknownAndKeepsOrder(t *testing.T) {
	none, two := 0, 2
	works := []extractor.LofterCollectionItem{
		{ID: "known", SourceURL: "known", ImageCount: &two},
		{ID: "picture", SourceURL: "picture"},
		{ID: "text", SourceURL: "text"},
		{ID: "empty", SourceURL: "empty", ImageCount: &none},
		{ID: "changed", SourceURL: "changed"},
		{ID: "private", SourceURL: "private", Unavailable: true},
	}
	withImage := syntheticLofterWork("picture", "图文")
	withImage.UsedAccountID = "account"
	withImage.Images = append(withImage.Images, extractor.ImageItem{Index: 2})
	text := syntheticLofterWork("text", "纯文字")
	text.UsedAccountID = "account"
	text.Images = nil
	f := &countingLofterFixture{lofterArchiveFixture: lofterArchiveFixture{works: map[string]*extractor.MediaInfo{
		"picture": withImage, "text": text, "changed": withImage,
	}}}
	items := CheckLofterCollectionImages(t.Context(), f, works, "account")
	slices.Sort(f.called)
	if !slices.Equal(f.called, []string{"changed", "picture", "text"}) {
		t.Fatalf("核验调用：%v", f.called)
	}
	if len(items) != len(works) || items[1].ImageCount == nil || *items[1].ImageCount != 1 ||
		items[2].ImageCount == nil || *items[2].ImageCount != 0 || items[4].ImageCount != nil || works[1].ImageCount != nil {
		t.Fatalf("核验结果或输入状态有误：%+v", items)
	}
	for i, item := range items {
		if item.ID != works[i].ID {
			t.Fatalf("索引 %d 的作品顺序变化", i)
		}
	}
}

func TestLofterImageArchiveSkipsConfirmedText(t *testing.T) {
	text := syntheticLofterWork("2", "纯文字")
	text.Images = nil
	picture := syntheticLofterWork("1", "一张图")
	info := &extractor.MediaInfo{SiteID: "lofter", Title: "合集", LofterCollection: &extractor.LofterCollection{Works: []extractor.LofterCollectionItem{
		{ID: "2", SourceURL: "text"}, {ID: "1", SourceURL: "picture"},
	}}}
	fixture := lofterArchiveFixture{works: map[string]*extractor.MediaInfo{"text": text, "picture": picture}}
	var skipped []string
	result, err := ArchiveLofter(t.Context(), fixture, info, t.TempDir(), LofterArchiveOptions{Format: "images", WorkIDs: []string{"1", "2"}},
		syntheticLofterImage, func(out LofterArchiveOutput) {
			if out.ItemID != "1" {
				t.Fatalf("发布了纯文字项：%q", out.ItemID)
			}
		}, func(id string, err error) {
			if err != nil {
				t.Fatalf("纯文字被计为失败：%v", err)
			}
			skipped = append(skipped, id)
		}, nil)
	if err != nil || result.Succeeded != 1 || result.Failed != 0 || result.Pending != 0 || !slices.Equal(skipped, []string{"2"}) {
		t.Fatalf("图片任务计数 %+v，跳过 %v，错误 %v", result, skipped, err)
	}
}

type countingLofterFixture struct {
	lofterArchiveFixture
	mu     sync.Mutex
	called []string
}

func (f *countingLofterFixture) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	f.mu.Lock()
	f.called = append(f.called, raw)
	f.mu.Unlock()
	return f.lofterArchiveFixture.Extract(ctx, raw, opt)
}

package main

import (
	"testing"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/media"
)

func TestLofterResumeKeepsOriginalSelection(t *testing.T) {
	ctx := downloader.WithWorkspace(t.Context(), t.TempDir())
	work := &extractor.MediaInfo{ID: "collection", LofterCollection: &extractor.LofterCollection{
		Works: []extractor.LofterCollectionItem{{ID: "one"}, {ID: "two"}, {ID: "three"}},
	}}
	options := media.LofterArchiveOptions{Format: "epub", Merge: true}
	ids, err := lofterArchiveSelection(ctx, work, options, "3,1")
	if err != nil || len(ids) != 2 || ids[0] != "one" || ids[1] != "three" {
		t.Fatalf("首次选章: %v %v", ids, err)
	}
	work.LofterCollection.Works = []extractor.LofterCollectionItem{{ID: "four"}, {ID: "two"}}
	ids, err = lofterArchiveSelection(ctx, work, options, "3,1")
	if err != nil || len(ids) != 2 || ids[0] != "one" || ids[1] != "three" {
		t.Fatalf("恢复后误用新目录: %v %v", ids, err)
	}
	work.ID = "other"
	if _, err = lofterArchiveSelection(ctx, work, options, "3,1"); err == nil {
		t.Fatal("复用了其他作品的选章")
	}
}

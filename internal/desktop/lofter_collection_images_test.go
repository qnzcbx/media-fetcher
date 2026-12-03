package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"media-fetcher/core/extractor"
)

type cancellableLofterImageFixture struct {
	archiveCoverFixture
	started chan struct{}
}

func (f cancellableLofterImageFixture) Extract(ctx context.Context, _ string, _ extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	close(f.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestLofterImageCheckCancelsWithPickerLifecycle(t *testing.T) {
	const url = "https://www.lofter.com/front/blog/collection/share?collectionId=17"
	id := strings.Repeat("a", 32)
	for _, tc := range []struct {
		name   string
		cancel func(*DesktopService)
	}{
		{"取消按钮", func(s *DesktopService) { s.CancelLofterCollectionImages(id) }},
		{"关闭选择弹窗", func(s *DesktopService) { s.ClearExtractSnapshot() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := extractor.NewRegistry()
			started := make(chan struct{})
			registry.Register(cancellableLofterImageFixture{started: started})
			s := &DesktopService{registry: registry}
			defer s.ClearExtractSnapshot()
			gen := s.resetExtractSnapshot()
			s.saveExtractSnapshotForGeneration(gen, url, "", &extractor.MediaInfo{SiteID: "lofter", SourceURL: url,
				LofterCollection: &extractor.LofterCollection{Works: []extractor.LofterCollectionItem{
					{ID: "1", SourceURL: "https://fixture.lofter.com/post/a_1"},
				}},
			})
			if _, err := s.VerifyLofterCollectionImages(url, "unexpected", id); !errors.Is(err, extractor.ErrResourceExpired) {
				t.Fatalf("错误账号仍读到核验快照：%v", err)
			}
			done := make(chan error, 1)
			go func() { _, err := s.VerifyLofterCollectionImages(url, "", id); done <- err }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("没有开始核验")
			}
			s.CancelLofterCollectionImages(strings.Repeat("b", 32))
			select {
			case <-done:
				t.Fatal("旧请求标识取消了当前任务")
			default:
			}
			tc.cancel(s)
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("取消后错误：%v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("取消未传播至当前请求")
			}
		})
	}
}

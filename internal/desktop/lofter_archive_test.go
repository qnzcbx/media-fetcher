package desktop

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"media-fetcher/core/extractor"
	"media-fetcher/core/media"
)

type archiveCoverFixture map[string]*extractor.MediaInfo

func (archiveCoverFixture) SiteID() string    { return "lofter" }
func (archiveCoverFixture) Match(string) bool { return true }
func (f archiveCoverFixture) Extract(_ context.Context, url string, _ extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if info := f[url]; info != nil {
		return info, nil
	}
	return nil, extractor.ErrInvalidURL
}

func TestLofterArchiveHistoryCover(t *testing.T) {
	const coverURL = "https://imglf4.lf127.net/cover.png"
	const failingURL = "https://imglf6.lf127.net/missing.png"
	const firstURL = "https://reader.lofter.com/post/4_1"
	const secondURL = "https://reader.lofter.com/post/4_2"
	const collectionURL = "https://www.lofter.com/front/blog/collection/share?collectionId=17"
	var requests atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")

	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 12, 8))); err != nil {
		t.Fatal(err)
	}
	preview, err := previewDataURL("image/png", pngData.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, url, collectionCover, articleCover string
		merge, wantThumbnail                     bool
		titles                                   []string
		requestCount                             int32
	}{
		{"单篇使用关联封面", firstURL, "", coverURL, false, true, []string{"第一篇"}, 0},
		{"单篇缺少合集封面", firstURL, "", "", false, false, []string{"第一篇"}, 0},
		{"合集子篇使用共用封面", collectionURL, coverURL, failingURL, false, true, []string{"第一篇", "第二篇"}, 0},
		{"合并文档使用合集封面", collectionURL, coverURL, failingURL, true, true, []string{"合集名称"}, 0},
		{"封面失败仍发布每篇文档", collectionURL, failingURL, "", false, false, []string{"第一篇", "第二篇"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests.Store(0)
			s := &DesktopService{historyDir: t.TempDir()}
			s.storePreview(previewKey{"lofter", coverURL}, preview)
			fixture := archiveCoverFixture{
				firstURL: {
					ID: "1", SiteID: "lofter", Title: "第一篇", SourceURL: firstURL, CoverURL: coverURL,
					LofterWork: &extractor.LofterWork{HTML: "<p>第一篇的完整正文</p>", CollectionCoverURL: tc.articleCover},
				},
				secondURL: {
					ID: "2", SiteID: "lofter", Title: "第二篇", SourceURL: secondURL,
					LofterWork: &extractor.LofterWork{HTML: "<p>第二篇的完整正文</p>", CollectionCoverURL: tc.articleCover},
				},
				collectionURL: {
					ID: "17", SiteID: "lofter", Title: "合集名称", SourceURL: collectionURL,
					LofterCollection: &extractor.LofterCollection{CoverURL: tc.collectionCover, Works: []extractor.LofterCollectionItem{
						{ID: "1", Title: "第一篇", SourceURL: firstURL},
						{ID: "2", Title: "第二篇", SourceURL: secondURL},
					}},
				},
			}
			var ids []string
			if tc.url == collectionURL {
				ids = []string{"1", "2"}
			}
			params := DownloadParams{
				URL: tc.url, TaskID: strings.Repeat("a", 32), OutputDir: t.TempDir(), CoverPreview: preview,
				LofterArchive: &media.LofterArchiveOptions{Format: "txt", Merge: tc.merge, WorkIDs: ids},
			}
			if err := s.doLofterArchive(t.Context(), params, fixture); err != nil {
				t.Fatal(err)
			}
			records, err := s.DownloadHistory()
			if err != nil || len(records) != len(tc.titles) {
				t.Fatalf("历史条目数 %d，错误 %v", len(records), err)
			}
			titles := make(map[string]bool)
			for _, record := range records {
				titles[record.Title] = true
				if record.Kind != "document" || (record.Thumbnail != "") != tc.wantThumbnail {
					t.Fatalf("文章历史类型或封面不符：%+v", record)
				}
				if _, err := os.Stat(record.FinalPath); err != nil {
					t.Fatal(err)
				}
				local, err := s.GalleryThumbnail(record.ID)
				if err != nil || strings.HasPrefix(local, "data:image/jpeg;base64,") != tc.wantThumbnail {
					t.Fatalf("本地封面不符，长度 %d，错误 %v", len(local), err)
				}
			}
			for _, title := range tc.titles {
				if !titles[title] {
					t.Fatalf("缺少标题 %q", title)
				}
			}
			if requests.Load() != tc.requestCount {
				t.Fatalf("封面请求次数 %d，期望 %d", requests.Load(), tc.requestCount)
			}
		})
	}
}

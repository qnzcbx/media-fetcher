package lofter

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"media-fetcher/core/extractor"
)

func TestLofterWorkContentAndOrder(t *testing.T) {
	for _, tc := range []struct {
		name       string
		post       postDetails
		kind       extractor.MediaType
		paragraphs int
		images     int
	}{
		{"纯文字无标题", postDetails{Type: 1, Content: "<h2>开头</h2><p>完整正文<br>换行</p><script>秘密</script><nav>导航</nav>"}, extractor.MediaTypeDocument, 2, 0},
		{"短文附独立图片", postDetails{Type: 2, Caption: "<p>图片说明</p>", PhotoLinks: json.RawMessage(`[{"orign":"//imglf5.lf127.net/a.jpg"},{"orign":"http://imglf5.lf127.net/b.png"}]`)}, extractor.MediaTypeImage, 1, 2},
		{"图文穿插", postDetails{Type: 1, Content: `<p>第一段<img data-src="https://public.example/a.jpg" onclick="evil()">第二段</p><p><a href="javascript:evil()">安全文字</a><strong>重点</strong></p><iframe src="https://example.org"></iframe>`}, extractor.MediaTypeDocument, 2, 1},
		{"纯图", postDetails{Type: 2, PhotoLinks: json.RawMessage(`[{"orign":"https://imglf5.lf127.net/a.jpg"}]`)}, extractor.MediaTypeImage, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, err := tc.post.media("123", "https://user.lofter.com/post/4_7b", extractor.ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if work.Type != tc.kind || len(work.Images) != tc.images || len(work.LofterWork.Paragraphs) != tc.paragraphs {
				t.Fatalf("类型或内容计数错误: %+v", work)
			}
			body := work.LofterWork.HTML
			for _, bad := range []string{"<script", "秘密", "导航", "<iframe", "onclick", "javascript:", "https://public.example"} {
				if strings.Contains(body, bad) {
					t.Fatalf("正文包含非正文或活动内容 %q", bad)
				}
			}
			if tc.name == "图文穿插" {
				pre, img, post := strings.Index(body, "第一段"), strings.Index(body, "data-image"), strings.Index(body, "第二段")
				if pre < 0 || img < pre || post < img {
					t.Fatalf("图文排布错误: %s", body)
				}
			}
			if work.Title == "" {
				t.Fatal("无标题作品缺少名称回退")
			}
			for _, img := range work.Images {
				if !strings.HasPrefix(img.URL, "https://") {
					t.Fatalf("图片地址未规范化: %q", img.URL)
				}
			}
		})
	}
}

func TestLofterPreviewIncludesLaterParagraphsAndKeepsFullBody(t *testing.T) {
	const ending = "只有导出应包含的结尾"
	post := postDetails{
		Type:    1,
		Content: strings.Repeat("<p>完整段落</p>", 8) + "<p>" + strings.Repeat("长", 6000) + ending + "</p>",
	}
	media, err := post.media("123", "https://user.lofter.com/post/4_7b", extractor.ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	work := media.LofterWork
	if !work.Truncated || len(work.Paragraphs) != 9 || len([]rune(strings.Join(work.Paragraphs, ""))) != 6000 {
		t.Fatalf("正文预览前缀长度不正确，段数 %d，是否截断 %v", len(work.Paragraphs), work.Truncated)
	}
	if !strings.Contains(work.HTML, ending) || work.WordCount <= 6000 {
		t.Fatal("正文预览影响了全文或字数")
	}
}

func TestLofterArticleCoverRequiresMatchingCollectionAndTrustedCDN(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
		collectionID    int64
	}{
		{"可信合集", "http://imglf6.lf127.net/story.jpg", "https://imglf6.lf127.net/story.jpg", 19},
		{"合集身份不符", "https://imglf6.lf127.net/story.jpg", "", 20},
		{"外部域名", "https://example.org/story.jpg", "", 19},
		{"无封面", "", "", 19},
	} {
		t.Run(tc.name, func(t *testing.T) {
			post := postDetails{Type: 1, Content: "<p>正文</p>", CollectionID: 19,
				Collection: &collectionMeta{ID: tc.collectionID, CoverURL: tc.raw}}
			media, err := post.media("123", "https://reader.lofter.com/post/4_7b", extractor.ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if media.LofterWork.CollectionCoverURL != tc.want || media.CoverURL != "" {
				t.Fatalf("文章封面 %q，资源封面 %q", media.LofterWork.CollectionCoverURL, media.CoverURL)
			}
			if (media.LofterWork.CollectionURL != "") != (tc.collectionID == post.CollectionID) {
				t.Fatalf("所属合集未正确核验：%q", media.LofterWork.CollectionURL)
			}
		})
	}
}

func TestLofterCollectionImageCountUsesContentAndIndependentPhotos(t *testing.T) {
	const cover = `"firstImageUrl":"https://imglf5.lf127.net/generated.jpg"`
	for _, tc := range []struct {
		name, payload string
		want          int
		kind          string
	}{
		{"纯文字附平台预览图", `{"showFullText":true,"post":{"type":1,"content":"<p>纯文字</p>",` + cover + `}}`, 0, "article"},
		{"完整图文", `{"showFullText":true,"post":{"type":1,"content":"<p>正文<img src='https://imglf5.lf127.net/inside.jpg'></p>",` + cover + `}}`, 1, "article"},
		{"仅列表摘要", `{"showFullText":false,"post":{"type":1,"content":"<p>摘要</p>",` + cover + `}}`, -1, "article"},
		{"普通图片帖", `{"post":{"type":2,"photoLinks":[{"orign":"//imglf5.lf127.net/one.jpg"}],` + cover + `}}`, 1, "image"},
		{"无可下载的插图", `{"showFullText":true,"post":{"type":1,"content":"<img src='javascript:bad'>",` + cover + `}}`, 0, "article"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			post := postDetails{ID: 123, BlogID: 4, Permalink: "4_7b", Blog: blogInfo{Name: "reader"}}
			full, err := decodePost(json.RawMessage(tc.payload), &post)
			if err != nil {
				t.Fatal(err)
			}
			item := collectionItem(post, blogInfo{}, 0, full)
			value := -1
			if item.ImageCount != nil {
				value = *item.ImageCount
			}
			if item.Unavailable || item.Kind != tc.kind || value != tc.want {
				t.Fatalf("类型=%q，图片数=%d，可用=%v", item.Kind, value, !item.Unavailable)
			}
		})
	}
}

func TestLofterCollectionPagesPreservePlatformOrder(t *testing.T) {
	offsets := []string{}
	repeat := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("order") != "1" || r.FormValue("method") != "getCollectionDetail" || r.FormValue("collectionid") != "123" {
			w.WriteHeader(400)
			return
		}
		offsets = append(offsets, r.FormValue("offset"))
		first, _ := strconv.Atoi(r.FormValue("offset"))
		size := 15
		if first >= 15 && !repeat {
			first = 14
			size = 5
		}
		if repeat {
			first = 0
		}
		var rows []map[string]any
		for n := first; n < first+size; n++ {
			id := 1000 - n
			item := map[string]any{"id": id, "blogId": 55, "type": 1, "title": fmt.Sprintf("篇 %d", id),
				"permalink": fmt.Sprintf("37_%x", id), "isPublished": true, "needPay": n == 16, "firstImageUrl": "https://imglf5.lf127.net/a.jpg"}
			rows = append(rows, map[string]any{"post": item})
		}
		total := 20
		if repeat {
			total = 42
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]int{"status": 200}, "response": map[string]any{
			"collection": map[string]any{"id": 123, "name": "测试合集", "postCount": total, "coverUrl": "//imglf4.lf127.net/cover.png"},
			"blogInfo":   map[string]any{"blogId": 55, "blogName": "reader", "blogNickName": "作者"}, "items": rows, "offset": -1,
		}})
	}))
	defer server.Close()
	e := New(nil)
	e.collectionAPI = server.URL
	const input = "https://www.lofter.com/front/blog/collection/share?collectionId=123&incantation=fixture"
	info, err := e.Extract(t.Context(), input, extractor.ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	result := info.LofterCollection
	if result.CoverURL != "https://imglf4.lf127.net/cover.png" {
		t.Fatalf("合集封面 %q", result.CoverURL)
	}
	if len(result.Works) != 19 || result.Total != 20 || strings.Join(offsets, ",") != "0,15" || strings.Contains(info.SourceURL, "incantation") {
		t.Fatalf("分页结果：%d/%d，请求偏移：%v", len(result.Works), result.Total, offsets)
	}
	for n, row := range result.Works {
		if row.ID != strconv.Itoa(1000-n) || (row.Unavailable != (n == 16)) {
			t.Fatalf("作品顺序或权限：第 %d 行 %+v", n, row)
		}
	}
	repeat = true
	_, err = e.Extract(t.Context(), input, extractor.ExtractOptions{})
	if !errors.Is(err, extractor.ErrAPIDenied) {
		t.Fatalf("重复分页未停止: %v", err)
	}
}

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
			"collection": map[string]any{"id": 123, "name": "测试合集", "postCount": total},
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

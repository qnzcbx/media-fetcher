package media

import (
	"archive/zip"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
)

func syntheticLofterWork(id, title string) *extractor.MediaInfo {
	return &extractor.MediaInfo{
		ID: id, SiteID: "lofter", Title: title, Author: "中文作者", SourceURL: "https://fixture.lofter.com/post/a_" + id,
		LofterWork: &extractor.LofterWork{HTML: `<p>开头<strong>重点</strong></p><img data-image="1"/><p>结尾 <em>斜体</em><a href="https://example.org/test">链接</a></p>`},
		Images:     []extractor.ImageItem{{Index: 1, Filename: "001.png", URL: "https://imglf5.lf127.net/001.png"}},
	}
}

func syntheticLofterImage(ctx context.Context, id string, item extractor.ImageItem, opts downloader.DownloadOptions) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path := filepath.Join(opts.OutputDir, id+"_"+item.Filename)
	file, err := os.Create(path)
	if err != nil {
		return "", err
	}
	return path, errors.Join(png.Encode(file, image.NewRGBA(image.Rect(0, 0, 120, 60))), file.Close())
}

func TestLofterArchiveFormatsAndLocalAssets(t *testing.T) {
	for _, format := range []string{"txt", "md", "docx", "epub"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			var first, second LofterArchiveOutput
			resolve := func(out LofterArchiveOutput) { first = out }
			opt := LofterArchiveOptions{Format: format}
			work := syntheticLofterWork("1", "测试作品")
			assetCalls := 0
			fetch := func(ctx context.Context, id string, img extractor.ImageItem, opts downloader.DownloadOptions) (string, error) {
				assetCalls++
				return syntheticLofterImage(ctx, id, img, opts)
			}
			result, err := ArchiveLofter(t.Context(), nil, work, dir, opt, fetch, resolve, nil, nil)
			if err != nil || result.Succeeded != 1 {
				t.Fatalf("发布失败：%+v %v", result, err)
			}
			if format == "txt" && assetCalls != 0 {
				t.Fatal("TXT 不应下载图片")
			}
			_, err = ArchiveLofter(t.Context(), nil, work, dir, opt, fetch, func(out LofterArchiveOutput) { second = out }, nil, nil)
			if err != nil || first.Path == second.Path {
				t.Fatalf("同名保护：%q %q %v", first.Path, second.Path, err)
			}
			got, err := os.ReadFile(first.Path)
			if err != nil {
				t.Fatal(err)
			}
			if format == "epub" {
				book, err := ebook.Open(strings.NewReader(string(got)), int64(len(got)))
				if err != nil {
					t.Fatal(err)
				}
				body, err := book.Chapter(0)
				if err != nil || book.Title != "测试作品" || !strings.Contains(body, "images/image-1.png") || len(first.Related) != 0 {
					t.Fatalf("EPUB 输出不完整: %s %v", body, err)
				}
				return
			}
			if format == "docx" {
				checkDOCX(t, first.Path)
				return
			}
			content := string(got)
			if !strings.Contains(content, "开头") || !strings.Contains(content, "结尾") || !strings.Contains(content, "中文作者") {
				t.Fatalf("正文不完整: %s", content)
			}
			switch format {
			case "txt":
				if strings.Contains(content, "<") || !strings.Contains(content, "\n\n") {
					t.Fatalf("TXT 输出不正确：%s", content)
				}
			case "md":
				if len(first.Related) != 1 {
					t.Fatalf("本地资源数量: %v", first.Related)
				}
				link := strings.ReplaceAll(first.Related[0], "\\", "/")
				index := strings.Index(content, link)
				if index < strings.Index(content, "开头") || index > strings.Index(content, "结尾") {
					t.Fatalf("图片位置错误: %s", content)
				}
				if _, err := os.Stat(filepath.Join(filepath.Dir(first.Path), filepath.FromSlash(link))); err != nil {
					t.Fatal(err)
				}
				if format == "md" && !strings.Contains(content, "**重点**") {
					t.Fatalf("Markdown 强调丢失：%s", content)
				}
			}
		})
	}
}

func checkDOCX(t *testing.T, path string) {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	xml := map[string]string{}
	images := 0
	for _, part := range reader.File {
		if strings.HasPrefix(part.Name, "word/media/") {
			images++
		}
		if !strings.HasSuffix(part.Name, ".xml") && !strings.HasSuffix(part.Name, ".rels") {
			continue
		}
		file, err := part.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		xml[part.Name] = string(content)
	}
	document := xml["word/document.xml"]
	relations := xml["word/_rels/document.xml.rels"]
	if images != 1 || !strings.Contains(document, "r:embed=") || !strings.Contains(relations, "media/") ||
		!strings.Contains(document, `cx="1143000"`) || !strings.Contains(document, `cy="571500"`) ||
		!strings.Contains(document, "中文作者") || !strings.Contains(document, "w:b") || !strings.Contains(document, "w:i") {
		t.Fatalf("DOCX 结构或比例错误：%s %s", document, relations)
	}
	if strings.Index(document, "开头") >= strings.Index(document, "r:embed=") || strings.Index(document, "r:embed=") >= strings.Index(document, "结尾") {
		t.Fatal("DOCX 图文位置错误")
	}
}

type lofterArchiveFixture struct {
	works map[string]*extractor.MediaInfo
}

func (lofterArchiveFixture) SiteID() string    { return "lofter" }
func (lofterArchiveFixture) Match(string) bool { return true }
func (f lofterArchiveFixture) Extract(_ context.Context, url string, _ extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if media := f.works[url]; media != nil {
		return media, nil
	}
	return nil, extractor.ErrAPIDenied
}

func TestLofterMergeMarksUnavailableInOrder(t *testing.T) {
	rows := []extractor.LofterCollectionItem{{ID: "3", Title: "第三", SourceURL: "one"}, {ID: "2", Title: "失效篇", Unavailable: true}, {ID: "1", Title: "第一", SourceURL: "three"}}
	collection := &extractor.MediaInfo{ID: "9", Title: "测试合集", SiteID: "lofter", LofterCollection: &extractor.LofterCollection{Total: 3, Works: rows}}
	f := lofterArchiveFixture{works: map[string]*extractor.MediaInfo{"one": syntheticLofterWork("3", "第三"), "three": syntheticLofterWork("1", "第一")}}
	var path string
	result, err := ArchiveLofter(t.Context(), f, collection, t.TempDir(), LofterArchiveOptions{Format: "txt", Merge: true, WorkIDs: []string{"1", "2", "3"}}, nil,
		func(out LofterArchiveOutput) { path = out.Path }, nil, nil)
	if !errors.Is(err, extractor.ErrAPIDenied) || result.Succeeded != 2 || result.Failed != 1 || !strings.Contains(path, "部分") {
		t.Fatalf("未报告部分成功: %+v %v", result, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Index(text, "第三") > strings.Index(text, "失效篇") || strings.Index(text, "失效篇") > strings.Index(text, "第一") || !strings.Contains(text, "此篇未能导出") {
		t.Fatalf("缺失说明或顺序有误：%s", text)
	}
}

func TestLofterImageFailureAndCancellationDoNotPublish(t *testing.T) {
	for _, abort := range []bool{false, true} {
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(t.Context())
		var staged string
		_, err := ArchiveLofter(ctx, nil, syntheticLofterWork("1", "测试"), dir, LofterArchiveOptions{Format: "epub"},
			func(_ context.Context, _ string, _ extractor.ImageItem, opts downloader.DownloadOptions) (string, error) {
				staged = opts.OutputDir
				if abort {
					cancel()
					return "", context.Canceled
				}
				return "", extractor.ErrNetworkFailed
			}, func(LofterArchiveOutput) { t.Fatal("失败后发布了文件") }, nil, nil)
		cancel()
		if err == nil {
			t.Fatal("图片失败未返回错误")
		}
		if _, err := os.Stat(staged); !os.IsNotExist(err) {
			t.Fatalf("临时文件残留: %v", err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("用户目录存在不完整输出：%v %v", entries, err)
		}
	}
}

func TestLofterSeparatePicturesKeepSuccessfulWorkAndExistingDirectory(t *testing.T) {
	rows := []extractor.LofterCollectionItem{
		{ID: "3", Title: "同名", SourceURL: "photo"},
		{ID: "2", Title: "失败项", SourceURL: "missing"},
	}
	collection := &extractor.MediaInfo{ID: "9", Title: "测试合集", SiteID: "lofter", LofterCollection: &extractor.LofterCollection{Total: 2, Works: rows}}
	photo := syntheticLofterWork("3", "同名")
	photo.Images = append(photo.Images, extractor.ImageItem{Index: 2, Filename: "002.png", URL: "https://imglf5.lf127.net/002.png"})
	f := lofterArchiveFixture{works: map[string]*extractor.MediaInfo{"photo": photo}}
	dir := t.TempDir()
	original := filepath.Join(dir, collection.Title)
	if err := os.Mkdir(original, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(original, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("user file"), 0600); err != nil {
		t.Fatal(err)
	}
	var output LofterArchiveOutput
	result, err := ArchiveLofter(t.Context(), f, collection, dir, LofterArchiveOptions{Format: "images", WorkIDs: []string{"3", "2"}}, syntheticLofterImage,
		func(out LofterArchiveOutput) { output = out }, nil, nil)
	if !errors.Is(err, extractor.ErrAPIDenied) || result.Succeeded != 1 || result.Failed != 1 || output.ItemID != "3" || len(output.Related) != 1 {
		t.Fatalf("分别保存结果不正确：%+v %+v %v", result, output, err)
	}
	if filepath.Dir(filepath.Dir(output.Path)) != original+" (1)" || !strings.HasPrefix(filepath.Base(filepath.Dir(output.Path)), "001 ") {
		t.Fatalf("合集目录未顺延或未按原序编号：%s", output.Path)
	}
	got, err := os.ReadFile(sentinel)
	if err != nil || string(got) != "user file" {
		t.Fatalf("已有目录内容有变：%v", err)
	}
}

func TestLofterMergedEPUBSelectionPreservesDescription(t *testing.T) {
	rows := []extractor.LofterCollectionItem{{ID: "1", Title: "第一篇", SourceURL: "one"}, {ID: "2", Title: "第二篇", SourceURL: "two"}}
	c := &extractor.MediaInfo{ID: "collection", Title: "合集", SiteID: "lofter", LofterCollection: &extractor.LofterCollection{Works: rows, Total: 2, Description: "作者的原始简介 & 内容"}}
	f := lofterArchiveFixture{works: map[string]*extractor.MediaInfo{"one": syntheticLofterWork("1", "第一篇")}}
	var output LofterArchiveOutput
	result, err := ArchiveLofter(t.Context(), f, c, t.TempDir(), LofterArchiveOptions{Format: "epub", Merge: true, WorkIDs: []string{"1"}}, syntheticLofterImage, func(out LofterArchiveOutput) { output = out }, nil, nil)
	if err != nil || result.Succeeded != 1 || result.Failed != 0 || !strings.Contains(filepath.Base(output.Path), "（选集）") || strings.Contains(output.Path, "（部分）") {
		t.Fatalf("选集结果错误: %+v %+v %v", result, output, err)
	}
	raw, err := os.ReadFile(output.Path)
	if err != nil {
		t.Fatal(err)
	}
	book, err := ebook.Open(strings.NewReader(string(raw)), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if book.Title != "合集（选集）" || book.Description != c.LofterCollection.Description {
		t.Fatalf("题名或简介错误: %+v", book)
	}
	chapter, err := book.Chapter(0)
	if err != nil || strings.Contains(chapter, "按选择收录") || strings.Contains(chapter, "此篇未能导出") {
		t.Fatalf("首章内容错误: %s %v", chapter, err)
	}
}

func TestLofterMergedEPUBMarksMissingChapterAndCover(t *testing.T) {
	rows := []extractor.LofterCollectionItem{{ID: "1", Title: "第一篇", SourceURL: "one"}, {ID: "3", Title: "第三篇", SourceURL: "three"}}
	c := &extractor.MediaInfo{ID: "collection", Title: "合集", SiteID: "lofter", LofterCollection: &extractor.LofterCollection{
		Works: rows, Total: 3, CoverURL: "https://fixture.example/cover.jpg",
	}}
	f := lofterArchiveFixture{works: map[string]*extractor.MediaInfo{
		"one": syntheticLofterWork("1", "第一篇"), "three": syntheticLofterWork("3", "第三篇"),
	}}
	fetch := func(ctx context.Context, id string, img extractor.ImageItem, opt downloader.DownloadOptions) (string, error) {
		if id == "epub-cover" {
			return "", extractor.ErrNetworkFailed
		}
		return syntheticLofterImage(ctx, id, img, opt)
	}
	var output LofterArchiveOutput
	result, err := ArchiveLofter(t.Context(), f, c, t.TempDir(), LofterArchiveOptions{Format: "epub", Merge: true, WorkIDs: []string{"1", "2", "3"}}, fetch,
		func(out LofterArchiveOutput) { output = out }, nil, nil)
	if !errors.Is(err, extractor.ErrAPIDenied) || result.Succeeded != 2 || result.Failed != 1 || !result.CoverUnavailable ||
		!strings.Contains(output.Path, "部分") {
		t.Fatalf("缺失作品或封面未报告: %+v %+v %v", result, output, err)
	}
	raw, err := os.ReadFile(output.Path)
	if err != nil {
		t.Fatal(err)
	}
	book, err := ebook.Open(strings.NewReader(string(raw)), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if book.Title != "合集（部分）" || book.Cover != "" || book.Outline[0].Title != "第一篇" || book.Outline[2].Title != "第三篇" {
		t.Fatalf("部分输出顺序或封面错误: %+v", book.Outline)
	}
	missing, err := book.Chapter(1)
	if err != nil || !strings.Contains(missing, "此篇未能导出") {
		t.Fatalf("未在缺失的位置标明失败: %s %v", missing, err)
	}
}

type limitLofterFixture struct {
	lofterArchiveFixture
	requests map[string]int
	limited  bool
}

func (f *limitLofterFixture) Extract(ctx context.Context, url string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	f.requests[url]++
	if url == "two" && f.limited {
		return nil, lofter.ErrRateLimited
	}
	return f.lofterArchiveFixture.Extract(ctx, url, opt)
}

func TestLofterMergedEPUBRetainsCacheAfterRateLimit(t *testing.T) {
	resetCooldown := func() {
		lofterEPUBRequestGate <- struct{}{}
		lofterEPUBBlockedUntil = time.Time{}
		<-lofterEPUBRequestGate
	}
	t.Cleanup(resetCooldown)
	rows := []extractor.LofterCollectionItem{
		{ID: "1", Title: "第一篇", SourceURL: "one"},
		{ID: "2", Title: "第二篇", SourceURL: "two"},
		{ID: "3", Title: "第三篇", SourceURL: "three"},
	}
	collection := &extractor.MediaInfo{ID: "c", SiteID: "lofter", Title: "合集", LofterCollection: &extractor.LofterCollection{Works: rows, Total: 3}}
	ext := &limitLofterFixture{limited: true,
		lofterArchiveFixture: lofterArchiveFixture{works: map[string]*extractor.MediaInfo{
			"one": syntheticLofterWork("1", "第一篇"), "two": syntheticLofterWork("2", "第二篇"), "three": syntheticLofterWork("3", "第三篇"),
		}}, requests: make(map[string]int),
	}
	workspace, dir := t.TempDir(), t.TempDir()
	opt := LofterArchiveOptions{Format: "epub", Merge: true, WorkIDs: []string{"1", "2", "3"}}
	var outputs int
	onOutput := func(LofterArchiveOutput) { outputs++ }
	result, err := ArchiveLofter(downloader.WithWorkspace(t.Context(), workspace), ext, collection, dir, opt, syntheticLofterImage, onOutput, nil, nil)
	if !errors.Is(err, ErrLofterArchivePending) || result.Succeeded != 1 || result.Pending != 2 || outputs != 0 || ext.requests["three"] != 0 {
		t.Fatalf("限流后仍获新章或发布半成品: %+v %v %v", result, err, ext.requests)
	}
	if release, err := beginLofterEPUBRequest(t.Context()); !errors.Is(err, lofter.ErrRateLimited) {
		if release != nil {
			release(nil)
		}
		t.Fatalf("并行任务未获得共享退避: %v", err)
	}
	resetCooldown()
	ext.limited = false
	result, err = ArchiveLofter(downloader.WithWorkspace(t.Context(), workspace), ext, collection, dir, opt, syntheticLofterImage, onOutput, nil, nil)
	if err != nil || result.Succeeded != 3 || outputs != 1 || ext.requests["one"] != 1 || ext.requests["two"] != 2 || ext.requests["three"] != 1 {
		t.Fatalf("继续时未复用已完成章节: %+v %v %v", result, err, ext.requests)
	}
}

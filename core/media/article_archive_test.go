package media

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
)

func writeTinyPNG(t *testing.T, dir, name string) string {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{R: 20, G: 120, B: 220, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestArchiveArticleAllFormats(t *testing.T) {
	parsed := &extractor.MediaInfo{
		SiteID:    "twitter",
		ID:        "2012552153479389277",
		Title:     "KiCad V10 Review",
		Author:    "i²cjak",
		SourceURL: "https://x.com/i/web/status/2012552153479389277",
		Type:      extractor.MediaTypeDocument,
		Article: &extractor.ArticleWork{
			ID:           "2012545015642284033",
			Kind:         "article",
			Title:        "KiCad V10 Review",
			Author:       "i²cjak",
			AuthorHandle: "i2cjak",
			SourceURL:    "https://x.com/i/web/status/2012552153479389277",
			CoverURL:     "https://pbs.twimg.com/media/Cover.png?format=png&name=orig",
			PublishedAt:  1768664799000,
			WordCount:    24,
			Paragraphs:   []string{"Overview", "First paragraph with detail."},
			Complete:     true,
			HTML:         `<h2>Overview</h2><p>First paragraph with <strong>bold</strong> and <a href="https://kicad.org">KiCad</a>.</p><figure><img data-image="1" alt="Board"><figcaption>Board view</figcaption></figure><ul><li>Feature A</li><li>Feature B</li></ul>`,
			Images: []extractor.ImageItem{
				{Index: 1, URL: "https://pbs.twimg.com/media/Body1.png?format=png&name=orig", Filename: "article-01.png"},
			},
		},
	}

	fakeFetch := func(_ context.Context, prefix string, img extractor.ImageItem, opts downloader.DownloadOptions) (string, error) {
		name := prefix + ".png"
		if img.Filename != "" && strings.HasSuffix(strings.ToLower(img.Filename), ".png") {
			name = filepath.Base(img.Filename)
		}
		return writeTinyPNG(t, opts.OutputDir, name), nil
	}

	outDir := t.TempDir()
	for _, format := range []string{"txt", "md", "docx", "epub"} {
		t.Run(format, func(t *testing.T) {
			var got ArticleArchiveOutput
			res, err := ArchiveArticle(t.Context(), parsed, outDir, ArticleArchiveOptions{Format: format}, fakeFetch, func(out ArticleArchiveOutput) {
				got = out
			}, nil)
			if err != nil {
				t.Fatalf("ArchiveArticle(%s) 失败: %v", format, err)
			}
			if res.Succeeded != 1 || got.Path == "" {
				t.Fatalf("ArchiveArticle(%s) 结果异常: res=%+v out=%+v", format, res, got)
			}
			st, err := os.Stat(got.Path)
			if err != nil || st.Size() == 0 {
				t.Fatalf("产物不存在或为空: %q err=%v", got.Path, err)
			}
			switch format {
			case "txt":
				b, _ := os.ReadFile(got.Path)
				text := string(b)
				if !strings.Contains(text, "KiCad V10 Review") || !strings.Contains(text, "Feature A") {
					t.Fatalf("TXT 正文缺失: %s", text)
				}
			case "md":
				b, _ := os.ReadFile(got.Path)
				text := string(b)
				if !strings.Contains(text, "assets/") || len(got.Related) < 2 {
					t.Fatalf("Markdown 应携带本地 assets 图床引用: related=%v\n%s", got.Related, text)
				}
			case "docx":
				zr, err := zip.OpenReader(got.Path)
				if err != nil {
					t.Fatalf("DOCX 非法 ZIP: %v", err)
				}
				defer zr.Close()
				hasDoc, hasMedia := false, false
				for _, f := range zr.File {
					if f.Name == "word/document.xml" {
						hasDoc = true
					}
					if strings.HasPrefix(f.Name, "word/media/") {
						hasMedia = true
					}
				}
				if !hasDoc || !hasMedia {
					t.Fatalf("DOCX 缺少正文或内嵌图片: doc=%v media=%v", hasDoc, hasMedia)
				}
			case "epub":
				f, err := os.Open(got.Path)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				book, err := ebook.Open(f, st.Size())
				if err != nil {
					t.Fatalf("EPUB 校验失败: %v", err)
				}
				if book.Title != "KiCad V10 Review" || len(book.Chapters) < 1 || book.Cover == "" {
					t.Fatalf("EPUB 结构异常: title=%q chapters=%d cover=%q", book.Title, len(book.Chapters), book.Cover)
				}
			}
		})
	}

	t.Run("未完整正文拒绝归档", func(t *testing.T) {
		incomplete := *parsed
		artCopy := *parsed.Article
		artCopy.Complete = false
		incomplete.Article = &artCopy
		if _, err := ArchiveArticle(t.Context(), &incomplete, outDir, ArticleArchiveOptions{Format: "md"}, fakeFetch, nil, nil); !errors.Is(err, extractor.ErrUnsupportedMedia) {
			t.Fatalf("截断正文应拒绝导出，实际 %v", err)
		}
	})

	t.Run("Threads 长文附件与非受信任图片域名拦截", func(t *testing.T) {
		threadsDoc := &extractor.MediaInfo{
			SiteID:    "threads",
			ID:        "DOOS4_rjtbR",
			Title:     "Threads Essay",
			Author:    "The Verge",
			SourceURL: "https://www.threads.com/@verge/post/DOOS4_rjtbR",
			Type:      extractor.MediaTypeDocument,
			Article: &extractor.ArticleWork{
				ID:           "DOOS4_rjtbR",
				Kind:         "long_post",
				Title:        "Threads Essay",
				Author:       "The Verge",
				AuthorHandle: "verge",
				SourceURL:    "https://www.threads.com/@verge/post/DOOS4_rjtbR",
				PublishedAt:  1796413820000,
				WordCount:    28,
				Paragraphs:   []string{"Intro note", "Long body text."},
				Complete:     true,
				HTML:         `<p>Intro note</p><hr><h2>Threads Essay</h2><p>Long body <strong>text</strong>.</p>`,
			},
		}
		var out ArticleArchiveOutput
		res, err := ArchiveArticle(t.Context(), threadsDoc, outDir, ArticleArchiveOptions{Format: "epub"}, nil, func(o ArticleArchiveOutput) {
			out = o
		}, nil)
		if err != nil || res.Succeeded != 1 || out.Path == "" {
			t.Fatalf("Threads EPUB 归档失败: res=%+v err=%v", res, err)
		}
		dl := ArticleImageDownloader("threads", nil)
		if _, err := dl(t.Context(), "bad", extractor.ImageItem{URL: "https://evil.example/img.jpg"}, downloader.DownloadOptions{OutputDir: outDir}); !errors.Is(err, extractor.ErrAPIDenied) {
			t.Fatalf("非受信任 CDN 应返回 ErrAPIDenied，实际 %v", err)
		}
	})

	t.Run("Bluesky 图文归档与非受信任图片拦截", func(t *testing.T) {
		bskyDoc := &extractor.MediaInfo{
			SiteID:    "bluesky",
			ID:        "at://did:plc:z72i7hdynmk6r22z27h6tvur/app.bsky.feed.post/3test",
			Title:     "Bluesky 图文测试",
			Author:    "Bluesky",
			SourceURL: "https://bsky.app/profile/did:plc:z72i7hdynmk6r22z27h6tvur/post/3test",
			Type:      extractor.MediaTypeImage,
			Article: &extractor.ArticleWork{
				ID:            "at://did:plc:z72i7hdynmk6r22z27h6tvur/app.bsky.feed.post/3test",
				Kind:          "post",
				Title:         "Bluesky 图文测试",
				Author:        "Bluesky",
				AuthorHandle:  "bsky.app",
				SourceURL:     "https://bsky.app/profile/did:plc:z72i7hdynmk6r22z27h6tvur/post/3test",
				PublishedAt:   1796413820000,
				WordCount:     12,
				Paragraphs:    []string{"你好 Bluesky 👋"},
				Complete:      true,
				DefaultFormat: "md",
				HTML:          `<p>你好 <a href="https://bsky.app">Bluesky</a> 👋</p><figure><img data-image="1" alt="测试图"><figcaption>测试图</figcaption></figure>`,
				Images: []extractor.ImageItem{
					{Index: 1, URL: "https://cdn.bsky.app/img/feed_fullsize/plain/did:plc:z72i7hdynmk6r22z27h6tvur/bafkreiew3laj2to7km3kli6g5dmb7xbqygqa7otzirszqvnousjallw6eq@jpeg", Filename: "bluesky-01.png"},
				},
			},
		}
		for _, format := range []string{"txt", "md", "docx", "epub"} {
			var out ArticleArchiveOutput
			res, err := ArchiveArticle(t.Context(), bskyDoc, outDir, ArticleArchiveOptions{Format: format}, fakeFetch, func(o ArticleArchiveOutput) {
				out = o
			}, nil)
			if err != nil || res.Succeeded != 1 || out.Path == "" {
				t.Fatalf("Bluesky %s 归档失败: res=%+v err=%v", format, res, err)
			}
		}
		dl := ArticleImageDownloader("bluesky", nil)
		if _, err := dl(t.Context(), "bad", extractor.ImageItem{URL: "https://evil.example/img.jpg"}, downloader.DownloadOptions{OutputDir: outDir}); !errors.Is(err, extractor.ErrAPIDenied) {
			t.Fatalf("Bluesky 非受信任图片地址应返回 ErrAPIDenied，实际 %v", err)
		}
	})
}

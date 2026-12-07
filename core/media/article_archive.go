package media

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/threads"
	"media-fetcher/core/extractor/twitter"
	"media-fetcher/core/extractor/xiaohongshu"
	"media-fetcher/pkg/fsutil"
)

// ArticleArchiveOptions 控制通用单篇文章（如 X 帖子、长推文、X Articles）的归档导出选项。
type ArticleArchiveOptions struct {
	Format string `json:"format"` // "txt" | "md" | "docx" | "epub"
}

// ValidateArticleArchive 校验文章归档导出格式。
func ValidateArticleArchive(opt ArticleArchiveOptions) error {
	switch opt.Format {
	case "txt", "md", "docx", "epub":
		return nil
	default:
		return errors.New("无效的文章导出格式")
	}
}

// ArticleArchiveOutput 描述已发布的单篇文章文档产物。
type ArticleArchiveOutput struct {
	Media         *extractor.MediaInfo
	ItemID        string
	Path          string
	Related       []string
	EmbeddedCover string
}

// ArticleArchiveProgress 报告单篇文章归档与图片准备进度。
type ArticleArchiveProgress struct {
	ItemID       string
	Ready, Total int
	Publishing   bool
}

// ArticleImageDownloader 返回面向指定平台的安全文章插图下载器，校验真实图片内容与扩展名。
func ArticleImageDownloader(site string, base *http.Client) LofterImageDownload {
	return func(ctx context.Context, id string, img extractor.ImageItem, opts downloader.DownloadOptions) (string, error) {
		opts.MaxBytes = lofterImageLimit
		var failed error
		for _, raw := range append([]string{img.URL}, img.BackupURLs...) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			var client *http.Client
			switch site {
			case twitter.SiteID:
				if !twitter.IsCoverURL(raw) {
					failed = errors.Join(failed, fmt.Errorf("%w: 文章图片地址超出受信任 CDN 边界", extractor.ErrAPIDenied))
					continue
				}
				client = twitter.ImageClient(base)
			case threads.SiteID:
				if !threads.IsCoverURL(raw) {
					failed = errors.Join(failed, fmt.Errorf("%w: 文章图片地址超出受信任 CDN 边界", extractor.ErrAPIDenied))
					continue
				}
				client = threads.ImageClient(base)
			case bluesky.SiteID:
				var clientErr error
				client, clientErr = bluesky.ArticleImageClient(raw)
				if clientErr != nil {
					failed = errors.Join(failed, clientErr)
					continue
				}
			case xiaohongshu.SiteID:
				if !xiaohongshu.IsCoverURL(raw) {
					failed = errors.Join(failed, fmt.Errorf("%w: 文章图片地址超出受信任 CDN 边界", extractor.ErrAPIDenied))
					continue
				}
				client = xiaohongshu.ImageClient(base)
			default:
				return "", extractor.ErrUnsupportedMedia
			}
			candidate := img
			candidate.URL, candidate.BackupURLs = raw, nil
			opts.Headers = map[string]string{"User-Agent": "Mozilla/5.0"}
			file, err := downloader.New(client).DownloadImage(ctx, id, candidate, opts)
			client.CloseIdleConnections()
			if downloader.IsRateLimited(err) {
				return "", err
			}
			if err == nil && site == bluesky.SiteID {
				if verifyErr := bluesky.VerifyArticleImage(ctx, raw, file); verifyErr != nil {
					_ = os.Remove(file)
					err = verifyErr
				}
			}
			if err == nil {
				_, format, readErr := readLofterImage(file, false)
				if readErr == nil {
					return renameImageFormat(file, format)
				}
				_ = os.Remove(file)
				err = readErr
			}
			var requestErr *url.Error
			if errors.As(err, &requestErr) {
				err = fmt.Errorf("%w: %w", extractor.ErrNetworkFailed, requestErr.Err)
			}
			failed = errors.Join(failed, err)
		}
		return "", failed
	}
}

// ArchiveArticle 复用公共文档渲染与安全发布链路，将 MediaInfo.Article 导出为 TXT/Markdown/DOCX/EPUB。
func ArchiveArticle(
	ctx context.Context,
	parsed *extractor.MediaInfo,
	dir string,
	opt ArticleArchiveOptions,
	fetch LofterImageDownload,
	onOutput func(ArticleArchiveOutput),
	onProgress func(ArticleArchiveProgress),
) (BatchResult, error) {
	if err := ValidateArticleArchive(opt); err != nil {
		return BatchResult{}, err
	}
	if parsed == nil || parsed.Article == nil {
		return BatchResult{}, extractor.ErrUnsupportedMedia
	}
	art := parsed.Article
	if !art.Complete || strings.TrimSpace(art.HTML) == "" {
		return BatchResult{}, fmt.Errorf("%w：当前文章未获取完整正文，暂不支持归档", extractor.ErrUnsupportedMedia)
	}

	temp, err := os.MkdirTemp("", "mfetch-article-*")
	if err != nil {
		return BatchResult{}, err
	}
	defer os.RemoveAll(temp)

	root := makeNode("div", atom.Div, "")
	section := makeNode("article", atom.Article, "")

	title := strings.TrimSpace(art.Title)
	if title == "" {
		title = strings.TrimSpace(parsed.Title)
	}
	if title == "" {
		title = parsed.SiteID + " " + parsed.ID
	}
	section.AppendChild(makeNode("h1", atom.H1, title))

	metaParts := make([]string, 0, 4)
	authorLabel := strings.TrimSpace(art.Author)
	if handle := strings.TrimSpace(art.AuthorHandle); handle != "" {
		if authorLabel != "" && !strings.EqualFold(authorLabel, handle) {
			authorLabel += " (@" + strings.TrimLeft(handle, "@") + ")"
		} else {
			authorLabel = "@" + strings.TrimLeft(handle, "@")
		}
	}
	if authorLabel != "" {
		metaParts = append(metaParts, authorLabel)
	}
	if art.PublishedAt > 0 {
		metaParts = append(metaParts, time.UnixMilli(art.PublishedAt).Format("2006-01-02"))
	}
	if art.UpdatedAt > 0 && art.UpdatedAt != art.PublishedAt {
		pubDate := ""
		if art.PublishedAt > 0 {
			pubDate = time.UnixMilli(art.PublishedAt).Format("2006-01-02")
		}
		updDate := time.UnixMilli(art.UpdatedAt).Format("2006-01-02")
		if updDate != pubDate {
			metaParts = append(metaParts, "更新于 "+updDate)
		}
	}
	if len(metaParts) > 0 {
		section.AppendChild(makeNode("p", atom.P, strings.Join(metaParts, " · ")))
	}
	sourceURL := strings.TrimSpace(art.SourceURL)
	if sourceURL == "" {
		sourceURL = strings.TrimSpace(parsed.SourceURL)
	}
	if sourceURL != "" {
		p := makeNode("p", atom.P, "原文链接：")
		a := makeNode("a", atom.A, sourceURL)
		a.Attr = []html.Attribute{{Key: "href", Val: sourceURL}}
		p.AppendChild(a)
		section.AppendChild(p)
	}

	// 下载正文插图并重写 data-image 引用。
	var (
		assets           []string
		epubImages       []ebook.Image
		coverBookImage   *ebook.Image
		coverFile        string
		coverUnavailable bool
	)
	paths := make(map[int]string)

	totalSteps := 0
	if opt.Format != "txt" {
		totalSteps = len(art.Images)
		if art.CoverURL != "" {
			totalSteps++
		}
	}
	readySteps := 0
	emitStep := func(publishing bool) {
		if onProgress != nil {
			onProgress(ArticleArchiveProgress{ItemID: "document", Ready: readySteps, Total: totalSteps, Publishing: publishing})
		}
	}
	emitStep(false)

	if opt.Format != "txt" && art.CoverURL != "" && fetch != nil {
		if err := ctx.Err(); err != nil {
			return BatchResult{Pending: 1}, err
		}
		assetsDir, err := downloader.WorkSubdirectory(temp, "assets")
		if err != nil {
			return BatchResult{Pending: 1}, err
		}
		local, coverErr := fetch(ctx, "cover", extractor.ImageItem{URL: art.CoverURL, Filename: "cover.jpg"}, downloader.DownloadOptions{OutputDir: assetsDir})
		if ctx.Err() != nil {
			return BatchResult{Pending: 1}, ctx.Err()
		}
		if coverErr == nil {
			readySteps++
			emitStep(false)
			if opt.Format == "epub" {
				if img, err := epubImage(local, ""); err == nil {
					coverBookImage = &img
					coverFile = img.File
				} else {
					coverUnavailable = true
				}
			} else {
				rel := "assets/" + filepath.Base(local)
				assets = append(assets, rel)
				fig := makeNode("figure", atom.Figure, "")
				imgNode := &html.Node{
					Type:     html.ElementNode,
					Data:     "img",
					DataAtom: atom.Img,
					Attr:     []html.Attribute{{Key: "src", Val: rel}, {Key: "alt", Val: title}},
				}
				fig.AppendChild(imgNode)
				section.AppendChild(fig)
			}
		} else {
			coverUnavailable = true
		}
	}

	if opt.Format != "txt" && len(art.Images) > 0 {
		if fetch == nil {
			return BatchResult{Pending: 1}, extractor.ErrUnsupportedMedia
		}
		assetsDir, err := downloader.WorkSubdirectory(temp, "assets")
		if err != nil {
			return BatchResult{Pending: 1}, err
		}
		for _, item := range art.Images {
			if err := ctx.Err(); err != nil {
				return BatchResult{Pending: 1}, err
			}
			part, err := fetch(ctx, fmt.Sprintf("img-%02d", item.Index), item, downloader.DownloadOptions{OutputDir: assetsDir})
			if err != nil {
				return BatchResult{Pending: 1}, fmt.Errorf("图片 %d：%w", item.Index, err)
			}
			rel := "assets/" + filepath.Base(part)
			if opt.Format == "epub" {
				pic, err := epubImage(part, rel)
				if err != nil {
					return BatchResult{Pending: 1}, fmt.Errorf("图片 %d：%w", item.Index, err)
				}
				epubImages = append(epubImages, pic)
			}
			paths[item.Index] = rel
			assets = append(assets, rel)
			readySteps++
			emitStep(false)
		}
	}

	bodyNodes, err := html.ParseFragment(strings.NewReader(art.HTML), root)
	if err != nil {
		return BatchResult{Pending: 1}, err
	}
	var applyImages func(*html.Node)
	applyImages = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "img" {
			index := 0
			var alt string
			for _, a := range n.Attr {
				if a.Key == "data-image" {
					index, _ = strconv.Atoi(a.Val)
				}
				if a.Key == "alt" {
					alt = a.Val
				}
			}
			if path := paths[index]; path != "" {
				n.Attr = []html.Attribute{{Key: "src", Val: path}, {Key: "alt", Val: alt}}
			} else {
				// TXT 导出或图片省略时清空未知 src，不保留失效 data-image。
				n.Attr = nil
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			applyImages(c)
		}
	}
	for _, node := range bodyNodes {
		applyImages(node)
		section.AppendChild(node)
	}
	root.AppendChild(section)

	emitStep(true)

	name := archiveName(title)
	if name == "" {
		name = parsed.SiteID + "-" + parsed.ID
	}
	file := filepath.Join(temp, name+"."+opt.Format)

	if opt.Format == "epub" {
		workID := parsed.ID
		if art.ID != "" {
			workID = art.ID
		}
		book := ebook.Work{
			ID:       "urn:mfetch:" + parsed.SiteID + ":" + workID,
			Title:    title,
			Author:   authorLabel,
			Language: "und",
			Platform: parsed.SiteID,
			Source:   sourceURL,
			Cover:    coverBookImage,
			Chapters: []ebook.Chapter{{ID: workID, Title: title, Body: section}},
			Images:   epubImages,
		}
		if err := ebook.Write(ctx, file, book); err != nil {
			return BatchResult{Pending: 1}, fmt.Errorf("%w: %w", downloader.ErrOutputFailed, err)
		}
		if err := checkExportedEPUB(file); err != nil {
			return BatchResult{Pending: 1}, fmt.Errorf("%w: %w", downloader.ErrOutputFailed, err)
		}
	} else {
		if err := writeTextDocument(ctx, file, opt.Format, temp, root); err != nil {
			return BatchResult{Pending: 1}, fmt.Errorf("%w: %w", downloader.ErrOutputFailed, err)
		}
	}

	out := ArticleArchiveOutput{
		Media:         parsed,
		ItemID:        "document",
		EmbeddedCover: coverFile,
	}
	if len(assets) > 0 && opt.Format == "md" {
		out.Path, out.Related, err = publishBundle(ctx, temp, dir, name, filepath.Base(file), assets)
	} else {
		out.Path, err = fsutil.PublishUnique(ctx, file, filepath.Join(dir, filepath.Base(file)))
	}
	if err != nil {
		return BatchResult{Pending: 1}, fmt.Errorf("%w: %w", downloader.ErrOutputFailed, err)
	}
	if onOutput != nil {
		onOutput(out)
	}
	return BatchResult{Succeeded: 1, CoverUnavailable: coverUnavailable}, nil
}

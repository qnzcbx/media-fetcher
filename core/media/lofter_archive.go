package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/pkg/fsutil"
)

type LofterArchiveOptions struct {
	Format    string
	Merge     bool
	WorkIDs   []string
	Published map[string]bool `json:"-"`
}

func ValidateLofterArchive(opt LofterArchiveOptions) error {
	switch opt.Format {
	case "txt", "md", "html", "docx":
	case "images":
		if opt.Merge {
			return errors.New("图片下载只支持分别保存")
		}
	default:
		return errors.New("无效的作品导出格式")
	}
	if len(opt.WorkIDs) > lofter.CollectionLimit {
		return errors.New("所选作品数量超出限制")
	}
	set := make(map[string]bool)
	for _, id := range opt.WorkIDs {
		if len(id) == 0 || len(id) > 32 || set[id] {
			return errors.New("无效的作品选择")
		}
		set[id] = true
	}
	return nil
}

type LofterArchiveOutput struct {
	Media   *extractor.MediaInfo
	ItemID  string
	Path    string
	Related []string // 同一目录内的相对资源路径。
}

// ArchiveLofter 按平台次序解析所选作品，两个入口仅接收进度和已发布文件。
// onUnpublished 的错误为空时表示该作品已确认无图，无需发布。
func ArchiveLofter(ctx context.Context, ext extractor.Extractor, parsed *extractor.MediaInfo, dir string, opt LofterArchiveOptions,
	fetch LofterImageDownload, onOutput func(LofterArchiveOutput), onUnpublished func(string, error), onProgress func(string)) (BatchResult, error) {
	if err := ValidateLofterArchive(opt); err != nil {
		return BatchResult{}, err
	}
	if parsed.SiteID != lofter.SiteID {
		return BatchResult{}, extractor.ErrUnsupportedMedia
	}
	isCollection := parsed.LofterCollection != nil
	if !isCollection {
		if len(opt.WorkIDs) != 0 || opt.Merge || opt.Format == "images" {
			return BatchResult{}, extractor.ErrUnsupportedMedia
		}
		if opt.Published["document"] {
			return BatchResult{Succeeded: 1}, nil
		}
		if onProgress != nil {
			onProgress("document")
		}
		out, err := archiveWork(ctx, parsed, dir, archiveName(parsed.Title), opt.Format, fetch)
		result := BatchResult{}
		if err != nil {
			result.Pending = 1
			return result, err
		}
		result.Succeeded = 1
		out.ItemID = "document"
		onOutput(out)
		return result, nil
	}

	chosen := make(map[string]bool)
	for _, id := range opt.WorkIDs {
		chosen[id] = true
	}
	type orderedWork struct {
		item     extractor.LofterCollectionItem
		position int
	}
	var selected []orderedWork
	for i, item := range parsed.LofterCollection.Works {
		if opt.Format == "images" && len(chosen) == 0 &&
			(item.Unavailable || item.ImageCount != nil && *item.ImageCount == 0) {
			continue
		}
		if len(chosen) == 0 || chosen[item.ID] {
			selected = append(selected, orderedWork{item, i + 1})
		}
	}
	// 解析期间消失的作品计为失败，不用其他篇目顶替。
	for _, id := range opt.WorkIDs {
		found := false
		for _, row := range selected {
			if row.item.ID == id {
				found = true
				break
			}
		}
		if !found {
			selected = append(selected, orderedWork{extractor.LofterCollectionItem{ID: id, Title: "作品 " + id, Unavailable: true}, 0})
		}
	}
	if len(selected) == 0 {
		if opt.Format == "images" {
			return BatchResult{}, nil
		}
		return BatchResult{}, fmt.Errorf("%w: 合集未返回可选作品", extractor.ErrResourceExpired)
	}

	var merged *lofterDocument
	if opt.Merge {
		if opt.Published["document"] {
			return BatchResult{Succeeded: 1}, nil
		}
		work, err := os.MkdirTemp("", "mfetch-lofter-*")
		if err != nil {
			return BatchResult{}, err
		}
		defer os.RemoveAll(work)
		merged = newLofterDocument(work, opt.Format, parsed.Title)
	}

	collectionDir := ""
	claim := sync.OnceValues(func() (string, error) {
		path, err := claimDirectory(dir, archiveName(parsed.Title))
		collectionDir = path
		return path, err
	})
	var withoutImages atomic.Int32
	workers := 1
	if downloader.PersistentWorkspace(ctx) && !opt.Merge {
		workers = 2
	}
	defer func() {
		if collectionDir != "" {
			_ = os.Remove(collectionDir)
		}
	}()
	result, err := RunItemsParallel(ctx, len(selected), workers, func(i int) error {
		entry := selected[i]
		item := entry.item
		if opt.Published[item.ID] {
			return nil
		}
		eventID := item.ID
		if opt.Merge {
			eventID = "document"
		}
		if onProgress != nil {
			onProgress(eventID)
		}
		archiveErr := func() error {
			work, err := loadLofterCollectionWork(ctx, ext, item, parsed.UsedAccountID)
			if err != nil {
				return err
			}
			if opt.Format == "images" {
				images := downloadableLofterImages(work.Images)
				if len(images) == 0 {
					withoutImages.Add(1)
					if onUnpublished != nil {
						onUnpublished(item.ID, nil)
					}
					return nil
				}
				imageWork := *work
				imageWork.Images = images
				work = &imageWork
			}
			if opt.Merge {
				return merged.add(ctx, entry.position, work, fetch)
			}
			destination, err := claim()
			if err != nil {
				return err
			}
			name := fmt.Sprintf("%03d %s", entry.position, archiveName(work.Title))
			out, err := archiveWork(ctx, work, destination, name, opt.Format, fetch)
			if err != nil {
				return err
			}
			out.ItemID = item.ID
			onOutput(out)
			return nil
		}()
		if archiveErr != nil && ctx.Err() == nil {
			if opt.Merge {
				merged.missing(item.Title, archiveReason(archiveErr))
			} else if onUnpublished != nil {
				onUnpublished(item.ID, archiveErr)
			}
		}
		return archiveErr
	})
	result.Succeeded -= int(withoutImages.Load())
	if !opt.Merge || ctx.Err() != nil || result.Succeeded == 0 {
		return result, err
	}
	name := archiveName(parsed.Title)
	if result.Failed > 0 {
		name += "（部分）"
	}
	out, writeErr := writeArchive(ctx, merged, parsed, dir, name)
	if writeErr != nil {
		if ctx.Err() != nil {
			result.Pending += result.Succeeded
		} else {
			result.Failed += result.Succeeded
		}
		result.Succeeded = 0
		return result, writeErr
	}
	out.ItemID = "document"
	onOutput(out)
	return result, err
}

func archiveReason(err error) string {
	switch {
	case errors.Is(err, extractor.ErrCredentialExpired):
		return "凭证失效"
	case errors.Is(err, extractor.ErrAPIDenied):
		return "接口拒绝访问或图片地址不受支持"
	case errors.Is(err, extractor.ErrResourceExpired):
		return "作品已失效"
	case errors.Is(err, extractor.ErrUnsupportedMedia):
		return "媒体类型或图片内容不受支持"
	case errors.Is(err, extractor.ErrNetworkFailed):
		return "网络请求或站点服务失败"
	default:
		return "读取作品或图片失败"
	}
}

func archiveName(title string) string {
	runes := []rune(title)
	return downloader.SanitizeFilename(string(runes[:min(len(runes), 60)]))
}

func archiveWork(ctx context.Context, work *extractor.MediaInfo, dir, name, format string, fetch LofterImageDownload) (LofterArchiveOutput, error) {
	temp, err := os.MkdirTemp("", "mfetch-lofter-*")
	if err != nil {
		return LofterArchiveOutput{}, err
	}
	defer os.RemoveAll(temp)
	if format == "images" {
		var images []string
		for _, img := range work.Images {
			path, err := fetch(ctx, work.ID, img, downloader.DownloadOptions{OutputDir: temp})
			if err != nil {
				return LofterArchiveOutput{}, err
			}
			images = append(images, filepath.Base(path))
		}
		if len(images) == 0 {
			return LofterArchiveOutput{}, extractor.ErrUnsupportedMedia
		}
		main, related, err := publishBundle(ctx, temp, dir, name, images[0], images[1:])
		return LofterArchiveOutput{Path: main, Related: related, Media: work}, err
	}
	doc := newLofterDocument(temp, format, "")
	if err := doc.add(ctx, 1, work, fetch); err != nil {
		return LofterArchiveOutput{}, err
	}
	return writeArchive(ctx, doc, work, dir, name)
}

func writeArchive(ctx context.Context, d *lofterDocument, work *extractor.MediaInfo, dir, name string) (LofterArchiveOutput, error) {
	file, err := d.write(ctx, name)
	if err != nil {
		return LofterArchiveOutput{}, fmt.Errorf("%w: %w", downloader.ErrOutputFailed, err)
	}
	out := LofterArchiveOutput{Media: work}
	if len(d.images) > 0 && (d.format == "html" || d.format == "md") {
		out.Path, out.Related, err = publishBundle(ctx, d.work, dir, name, filepath.Base(file), d.images)
	} else {
		out.Path, err = fsutil.PublishUnique(ctx, file, filepath.Join(dir, filepath.Base(file)))
	}
	if err != nil {
		return out, fmt.Errorf("%w: %w", downloader.ErrOutputFailed, err)
	}
	return out, nil
}

func claimDirectory(parent, name string) (string, error) {
	for i := 0; i < 10000; i++ {
		path := filepath.Join(parent, name)
		if i > 0 {
			path = fmt.Sprintf("%s (%d)", path, i)
		}
		if err := os.Mkdir(path, 0700); err == nil {
			return path, nil
		} else if !os.IsExist(err) {
			return "", err
		}
	}
	return "", fsutil.ErrFileExists
}

// publishBundle 先独占目录，再用公共发布提交资源及主文件。主文件是完整性标志。
func publishBundle(ctx context.Context, work, dir, name, main string, related []string) (string, []string, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	bundle, err := claimDirectory(dir, name)
	if err != nil {
		return "", nil, err
	}
	var files []string
	ok := false
	assetsCreated := false
	defer func() {
		if !ok {
			for _, path := range files {
				_ = os.Remove(path)
			}
			if assetsCreated {
				_ = os.Remove(filepath.Join(bundle, "assets"))
			}
			_ = os.Remove(bundle)
		}
	}()
	for _, rel := range append(append([]string{}, related...), main) {
		local := filepath.FromSlash(rel)
		if !filepath.IsLocal(local) || strings.Contains(rel, "\\") {
			return "", nil, downloader.ErrOutputFailed
		}
		target := filepath.Join(bundle, local)
		if filepath.Dir(target) != bundle {
			if filepath.Dir(target) != filepath.Join(bundle, "assets") {
				return "", nil, downloader.ErrOutputFailed
			}
			if !assetsCreated {
				if err = os.Mkdir(filepath.Dir(target), 0700); err != nil {
					return "", nil, err
				}
				assetsCreated = true
			}
		}
		file, err := fsutil.PublishUnique(ctx, filepath.Join(work, local), target)
		if err != nil {
			return "", nil, err
		}
		files = append(files, file)
		if file != target {
			return "", nil, fsutil.ErrFileExists
		}
	}
	ok = true
	return filepath.Join(bundle, main), related, nil
}

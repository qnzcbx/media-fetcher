package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	md "github.com/JohannesKaufmann/html-to-markdown/v2"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/booksource"
	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/pkg/fsutil"
)

const (
	maxBookTextBytes          = 128 << 20 // 单册最大纯文本字节数（支持数千章长篇，防极端异常响应 OOM）
	maxChapterRetryAttempts   = 3         // 仅针对可恢复瞬时网络错误：初试 1 次 + 有限重试 2 次
	breakerConsecutiveNetFail = 5         // 连续 5 章网络级失败且无一成功时熔断，避免断网空打上千请求
	breakerConsecutiveRateLim = 3         // 连续 3 次服务端限频失败时熔断，避免加剧限流
)

type BookChapterSource interface {
	Revision() string
	Body(context.Context, booksource.Chapter, map[string]bool) (*html.Node, error)
	Cover(context.Context, string) ([]byte, string, error)
}

type bookConcurrencyHint interface {
	ArchiveConcurrency() int
}

// BookArchiveProgress 准确区分待下载、已成功、失败、跳过与文件生成阶段，不把处理数冒充成功数。
type BookArchiveProgress struct {
	Ready      int
	Total      int
	Failed     int
	Skipped    int
	Publishing bool
}

var ErrBookArchivePending = errors.New("书源暂时不可用，继续时复用已完成章节")

// BookArchiveFailure 保留归档局部失败或网络熔断时的完整统计与根因，不再抹除底层错误。
type BookArchiveFailure struct {
	Ready             int
	Total             int
	Failed            int
	Retryable         bool
	RateLimited       bool
	CircuitBroken     bool
	FirstChapterOrder int
	FirstChapterTitle string
	Cause             error
}

func (e *BookArchiveFailure) Error() string {
	prefix := "部分章节获取失败"
	switch {
	case e.RateLimited:
		prefix = "来源限频，已暂缓等待恢复"
	case e.CircuitBroken:
		prefix = "网络持续异常，已停止剩余请求"
	case e.Retryable:
		prefix = "网络暂时不可用"
	}
	if e.FirstChapterOrder > 0 {
		return fmt.Sprintf("%s（已成功 %d / %d 章，失败 %d 章；第 %d 章《%s》：%v）",
			prefix, e.Ready, e.Total, e.Failed, e.FirstChapterOrder, e.FirstChapterTitle, e.Cause)
	}
	return fmt.Sprintf("%s（已成功 %d / %d 章，失败 %d 章：%v）", prefix, e.Ready, e.Total, e.Failed, e.Cause)
}

func (e *BookArchiveFailure) Unwrap() []error {
	if e.Retryable {
		return []error{ErrBookArchivePending, e.Cause}
	}
	return []error{e.Cause}
}

func isRetryableBookError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) ||
		errors.Is(err, extractor.ErrAPIDenied) ||
		errors.Is(err, extractor.ErrResourceExpired) ||
		errors.Is(err, extractor.ErrInvalidURL) ||
		errors.Is(err, extractor.ErrUnsupportedMedia) {
		return false
	}
	var rl *RateLimitError
	if errors.As(err, &rl) {
		// 服务端明确要求极长冷却（>15s）时不死等，交由熔断暂停。
		return rl.RetryAfter <= builtinMaxWaitDelay
	}
	if errors.Is(err, extractor.ErrNetworkFailed) {
		return true
	}
	// 子请求超时但父上下文未取消时视为瞬时超时。
	return errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}

func retryDelayForError(err error, attempt int) time.Duration {
	var rl *RateLimitError
	if errors.As(err, &rl) && rl.RetryAfter > 0 {
		if rl.RetryAfter > 10*time.Second {
			return 10 * time.Second
		}
		return rl.RetryAfter
	}
	switch attempt {
	case 0:
		return 250 * time.Millisecond
	default:
		return 800 * time.Millisecond
	}
}

func sleepRetryContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func chapterTextBytes(node *html.Node) int {
	if node == nil {
		return 0
	}
	n := 0
	for cur := range node.Descendants() {
		if cur.Type == html.TextNode {
			n += len(cur.Data)
		}
	}
	return n
}

func parseDataURLCover(raw string) ([]byte, string, bool) {
	if !strings.HasPrefix(raw, "data:") {
		return nil, "", false
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return nil, "", false
	}
	meta := raw[len("data:"):comma]
	if !strings.HasSuffix(meta, ";base64") {
		return nil, "", false
	}
	mimeType := strings.TrimSuffix(meta, ";base64")
	switch mimeType {
	case "image/jpeg", "image/png", "image/gif":
	default:
		return nil, "", false
	}
	data, err := base64.StdEncoding.DecodeString(raw[comma+1:])
	if err != nil || len(data) == 0 || len(data) > ebook.MaxImageBytes {
		return nil, "", false
	}
	return data, mimeType, true
}

func validEPUBCoverBytes(data []byte, mimeType string) bool {
	if !ebook.ValidImageBytes(data, mimeType) {
		return false
	}
	// ValidImageBytes 已校验体积与总像素上限，此处进一步确认图片数据未截断损坏。
	_, _, err := image.Decode(bytes.NewReader(data))
	return err == nil
}

// ArchiveBookSource 按冻结的目录身份归档：支持有限瞬时重试、局部失败隔离、断网熔断、
// 有界并发、按原目录保序与低内存流式导出；任一章节缺失绝不发布不完整成品。
func ArchiveBookSource(ctx context.Context, source BookChapterSource, book booksource.Book, ids []string, dir, format string, progress func(BookArchiveProgress)) (string, error) {
	switch format {
	case "txt", "md", "docx", "epub":
	default:
		return "", errors.New("不支持的书源归档格式")
	}
	if len(ids) == 0 {
		return "", errors.New("请选择至少一章")
	}
	byID := make(map[string]booksource.Chapter, len(book.Chapters))
	catalog := make(map[string]bool, len(book.Chapters))
	skippedInBook := 0
	for _, chapter := range book.Chapters {
		if chapter.Locked || (chapter.AccessStatus != "" &&
			chapter.AccessStatus != extractor.ChapterAccessAvailable &&
			chapter.AccessStatus != extractor.ChapterAccessAuthorized) {
			skippedInBook++
		}
		if chapter.ID != "" {
			byID[chapter.ID] = chapter
			if chapter.URL != "" {
				catalog[chapter.URL] = true
			}
		}
	}
	selected := make([]booksource.Chapter, 0, len(ids))
	for _, id := range ids {
		chapter, exists := byID[id]
		if !exists || chapter.Locked || (chapter.AccessStatus != "" &&
			chapter.AccessStatus != extractor.ChapterAccessAvailable &&
			chapter.AccessStatus != extractor.ChapterAccessAuthorized) {
			return "", errors.New("选章已消失、重复或不可访问，请确认目录")
		}
		selected = append(selected, chapter)
		delete(byID, id)
	}

	persistent := downloader.PersistentWorkspace(ctx)
	existingDirs := downloader.ExistingWorkSubdirectories(ctx)
	chapterKeys := make([]string, len(selected))
	chapterDirs := make([]string, len(selected))
	inMemory := make([]ebook.Chapter, len(selected))
	pending := make([]int, 0, len(selected))
	ready := 0
	totalText := 0

	// 阶段一：仅对持久工作区中已存在的章节目录校验检查点，跳过未下载章节的空目录创建与磁盘探测。
	for i, ch := range selected {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		key := source.Revision() + ":" + book.SourceID + ":" + book.ID + ":" + ch.ID
		chapterKeys[i] = key
		if persistent && existingDirs[downloader.ResourceWorkspaceKey("booksource-chapter:"+key)] {
			cdir, _, err := downloader.ResourceWorkspace(ctx, "booksource-chapter:"+key)
			if err != nil {
				return "", err
			}
			chapterDirs[i] = cdir
			if cached, _, ok := ebook.RestoreChapter(ctx, cdir, key); ok {
				totalText += chapterTextBytes(cached.Body)
				if totalText > maxBookTextBytes {
					return "", errors.New("书源归档正文超过单册体积上限（128 MiB），请缩小选章范围")
				}
				ready++
				continue
			}
		}
		pending = append(pending, i)
	}

	var (
		mu                  sync.Mutex
		progressMu          sync.Mutex
		failedCount         int
		lastEmittedReady    = -1
		lastEmittedFailed   = -1
		emittedPublishing   bool
		consecutiveNetFails int
		consecutiveRateLim  int
		circuitBroken       bool
		anyRetryable        bool
		anyRateLimited      bool
		firstFailOrder      int
		firstFailTitle      string
		firstFailErr        error
		fatalErr            error
	)

	// emitProgress 在独立锁下串行发射最新单调状态，不持有业务锁 mu，防止并发 worker 导致进度回退或覆盖发布态。
	emitProgress := func(publishing bool) {
		if progress == nil {
			return
		}
		progressMu.Lock()
		defer progressMu.Unlock()
		if emittedPublishing {
			return
		}
		mu.Lock()
		curReady, curFailed := ready, failedCount
		mu.Unlock()
		if !publishing {
			if curReady < lastEmittedReady || (curReady == lastEmittedReady && curFailed <= lastEmittedFailed) {
				return
			}
		}
		lastEmittedReady = curReady
		lastEmittedFailed = curFailed
		if publishing {
			emittedPublishing = true
		}
		progress(BookArchiveProgress{
			Ready:      curReady,
			Total:      len(selected),
			Failed:     curFailed,
			Skipped:    skippedInBook,
			Publishing: publishing,
		})
	}
	emitProgress(false)

	// 阶段二：有界调度待获取章节（有限瞬时重试 + 局部失败隔离 + 连续网络故障熔断）。
	if len(pending) > 0 {
		workers := 1
		if hint, ok := source.(bookConcurrencyHint); ok {
			if w := hint.ArchiveConcurrency(); w > 1 {
				workers = min(w, downloader.MaxTaskConnections)
			}
		}
		if len(pending) < workers {
			workers = len(pending)
		}

		runCtx, cancelRun := context.WithCancel(ctx)
		defer cancelRun()

		jobs := make(chan int)

		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					if runCtx.Err() != nil {
						return
					}
					ch := selected[idx]
					cdir := chapterDirs[idx]
					entry, savedDir, err := fetchSourceChapterWithRetry(runCtx, source, ch, catalog, persistent, cdir, chapterKeys[idx])
					if err != nil {
						if ctx.Err() != nil {
							return
						}
						if runCtx.Err() != nil {
							// 由熔断或致命错误主动取消引发，不再计为新失败章。
							return
						}
						var rl *RateLimitError
						isRL := errors.As(err, &rl)
						isNet := isRL || errors.Is(err, extractor.ErrNetworkFailed) || errors.Is(err, context.DeadlineExceeded)

						mu.Lock()
						failedCount++
						if firstFailErr == nil {
							firstFailOrder = idx + 1
							firstFailTitle = ch.Title
							firstFailErr = err
						}
						if isNet {
							anyRetryable = true
							consecutiveNetFails++
						} else {
							consecutiveNetFails = 0
						}
						if isRL {
							anyRateLimited = true
							consecutiveRateLim++
						} else {
							consecutiveRateLim = 0
						}
						if consecutiveNetFails >= breakerConsecutiveNetFail || consecutiveRateLim >= breakerConsecutiveRateLim {
							circuitBroken = true
							cancelRun()
						}
						mu.Unlock()

						emitProgress(false)
						continue
					}

					bytesLen := chapterTextBytes(entry.Body)
					mu.Lock()
					totalText += bytesLen
					if totalText > maxBookTextBytes {
						if fatalErr == nil {
							fatalErr = errors.New("书源归档正文超过单册体积上限（128 MiB），请缩小选章范围")
						}
						cancelRun()
						mu.Unlock()
						return
					}
					if persistent {
						chapterDirs[idx] = savedDir
					} else {
						inMemory[idx] = entry
					}
					ready++
					consecutiveNetFails = 0
					consecutiveRateLim = 0
					mu.Unlock()

					emitProgress(false)
				}
			}()
		}

	feedJobs:
		for _, idx := range pending {
			select {
			case <-runCtx.Done():
				break feedJobs
			case jobs <- idx:
			}
		}
		close(jobs)
		wg.Wait()

		if err := ctx.Err(); err != nil {
			return "", err
		}
		if fatalErr != nil {
			return "", fatalErr
		}
		if failedCount > 0 {
			return "", &BookArchiveFailure{
				Ready:             ready,
				Total:             len(selected),
				Failed:            failedCount,
				Retryable:         anyRetryable,
				RateLimited:       anyRateLimited,
				CircuitBroken:     circuitBroken,
				FirstChapterOrder: firstFailOrder,
				FirstChapterTitle: firstFailTitle,
				Cause:             firstFailErr,
			}
		}
	}

	// 阶段三：严格按原始选章顺序流式/按需装配最终成品，再原子发布。
	temp, err := os.MkdirTemp("", "mfetch-booksource-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)

	title := book.Title
	totalInBook := max(book.ChapterCount, len(book.Chapters))
	if len(ids) < totalInBook {
		title += "（选集）"
	}
	emitProgress(true)

	loadChapter := func(index int) (ebook.Chapter, error) {
		if err := ctx.Err(); err != nil {
			return ebook.Chapter{}, err
		}
		if !persistent {
			return inMemory[index], nil
		}
		cached, _, ok := ebook.RestoreChapter(ctx, chapterDirs[index], chapterKeys[index])
		if !ok {
			return ebook.Chapter{}, fmt.Errorf("第 %d 章（%s）检查点校验失败，请重新获取", index+1, selected[index].Title)
		}
		return cached, nil
	}

	path := filepath.Join(temp, archiveName(title)+"."+format)
	switch format {
	case "epub":
		entry := ebook.Work{
			ID: "urn:mfetch:" + book.SourceID + ":" + book.ID, Title: title, Author: book.Author, Description: book.Description,
			Source: book.SourceURL, Platform: book.SourceID, Language: book.Language,
			Chapters:      make([]ebook.Chapter, len(selected)),
			ChapterLoader: loadChapter,
		}
		for i, ch := range selected {
			entry.Chapters[i] = ebook.Chapter{ID: ch.ID, Title: ch.Title, Volume: ch.Volume}
		}
		var (
			data     []byte
			mimeType string
			coverErr error
		)
		if book.Cover != "" {
			data, mimeType, coverErr = source.Cover(ctx, book.Cover)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
		}
		if (coverErr != nil || len(data) == 0 || !validEPUBCoverBytes(data, mimeType)) && book.CoverPreview != "" {
			// 高置信切源锁定原站封面，或备选来源封面下载失败/图片非法时，使用已验证封面，且绝不阻塞正文归档。
			if fallbackData, fallbackMIME, ok := parseDataURLCover(book.CoverPreview); ok {
				data, mimeType, coverErr = fallbackData, fallbackMIME, nil
			}
		}
		if coverErr == nil && len(data) > 0 && validEPUBCoverBytes(data, mimeType) {
			cover := filepath.Join(temp, "cover")
			if err := os.WriteFile(cover, data, 0600); err != nil {
				return "", err
			}
			entry.Cover = &ebook.Image{File: cover, MIME: mimeType}
		}
		err = ebook.Write(ctx, path, entry)
		if err == nil {
			err = checkExportedEPUB(path)
		}
	case "txt":
		err = writeBookStreamTXT(ctx, path, title, book.Author, len(selected), loadChapter)
	case "md":
		err = writeBookStreamMarkdown(ctx, path, title, book.Author, len(selected), loadChapter)
	case "docx":
		err = writeBookDOCX(ctx, path, temp, title, book.Author, len(selected), loadChapter)
	}
	if err != nil {
		return "", err
	}
	return fsutil.PublishUnique(ctx, path, filepath.Join(dir, filepath.Base(path)))
}

func fetchSourceChapterWithRetry(ctx context.Context, source BookChapterSource, chapter booksource.Chapter, catalog map[string]bool, persistent bool, dir, key string) (ebook.Chapter, string, error) {
	var lastErr error
	for attempt := 0; attempt < maxChapterRetryAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return ebook.Chapter{}, "", err
		}
		body, err := source.Body(ctx, chapter, catalog)
		if err == nil {
			section := makeNode("article", atom.Article, "")
			section.AppendChild(makeNode("h2", atom.H2, chapter.Title))
			for n := body.FirstChild; n != nil; n = body.FirstChild {
				body.RemoveChild(n)
				section.AppendChild(n)
			}
			root := &html.Node{Type: html.DocumentNode}
			root.AppendChild(section)
			entry := ebook.Chapter{ID: chapter.ID, Title: chapter.Title, Volume: chapter.Volume, Body: root}
			if persistent {
				if dir == "" {
					cdir, _, derr := downloader.ResourceWorkspace(ctx, "booksource-chapter:"+key)
					if derr != nil {
						return ebook.Chapter{}, "", derr
					}
					dir = cdir
				}
				if cerr := ebook.CheckpointChapter(ctx, dir, key, entry, nil); cerr != nil {
					return ebook.Chapter{}, "", cerr
				}
			}
			return entry, dir, nil
		}
		lastErr = err
		if attempt+1 >= maxChapterRetryAttempts || !isRetryableBookError(ctx, err) {
			break
		}
		if !sleepRetryContext(ctx, retryDelayForError(err, attempt)) {
			return ebook.Chapter{}, "", ctx.Err()
		}
	}
	return ebook.Chapter{}, "", lastErr
}

func writeBookStreamTXT(ctx context.Context, path, title, author string, count int, load func(int) (ebook.Chapter, error)) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 64<<10)
	defer func() { err = errors.Join(err, w.Flush(), f.Close()) }()

	writePara := func(p string, first *bool) error {
		if !*first {
			if _, werr := w.WriteString("\n\n"); werr != nil {
				return werr
			}
		}
		*first = false
		_, werr := w.WriteString(p)
		return werr
	}
	first := true
	if title != "" {
		if err = writePara(title, &first); err != nil {
			return err
		}
	}
	if author != "" {
		if err = writePara(author, &first); err != nil {
			return err
		}
	}
	for i := 0; i < count; i++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		ch, lerr := load(i)
		if lerr != nil {
			return lerr
		}
		for _, p := range lofter.TextParagraphs(ch.Body) {
			if err = writePara(p, &first); err != nil {
				return err
			}
		}
	}
	err = w.WriteByte('\n')
	return err
}

func writeBookStreamMarkdown(ctx context.Context, path, title, author string, count int, load func(int) (ebook.Chapter, error)) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 64<<10)
	defer func() { err = errors.Join(err, w.Flush(), f.Close()) }()

	if title != "" {
		if _, err = fmt.Fprintf(w, "# %s\n\n", title); err != nil {
			return err
		}
	}
	if author != "" {
		if _, err = fmt.Fprintf(w, "%s\n\n", author); err != nil {
			return err
		}
	}
	for i := 0; i < count; i++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		ch, lerr := load(i)
		if lerr != nil {
			return lerr
		}
		chunk, cerr := md.ConvertNode(ch.Body)
		if cerr != nil {
			return cerr
		}
		if _, err = w.Write(chunk); err != nil {
			return err
		}
		if _, err = w.WriteString("\n\n"); err != nil {
			return err
		}
	}
	return nil
}

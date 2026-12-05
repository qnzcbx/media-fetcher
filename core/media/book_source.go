package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"media-fetcher/core/booksource"
	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/fsutil"
)

type BookChapterSource interface {
	Revision() string
	Body(context.Context, booksource.Chapter, map[string]bool) (*html.Node, error)
	Cover(context.Context, string) ([]byte, string, error)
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

// ArchiveBookSource 按冻结的目录身份归档。任一正文失败时保留已校验章节供恢复，不发布不完整成品。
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
	entry := ebook.Work{
		ID: "urn:mfetch:" + book.SourceID + ":" + book.ID, Title: book.Title, Author: book.Author, Description: book.Description,
		Source: book.SourceURL, Platform: book.SourceID, Language: book.Language,
	}
	root := makeNode("div", atom.Div, "")
	root.AppendChild(makeNode("h1", atom.H1, book.Title))
	if book.Author != "" {
		root.AppendChild(makeNode("p", atom.P, book.Author))
	}
	if progress != nil {
		progress(BookArchiveProgress{Ready: 0, Total: len(selected), Skipped: skippedInBook})
	}
	var nodes, textBytes int
	ready := 0
	for i, chapter := range selected {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		key := source.Revision() + ":" + book.SourceID + ":" + book.ID + ":" + chapter.ID
		ch, err := readSourceChapter(ctx, source, chapter, catalog, key)
		if err != nil {
			if progress != nil {
				progress(BookArchiveProgress{Ready: ready, Total: len(selected), Failed: 1, Skipped: skippedInBook})
			}
			return "", fmt.Errorf("第 %d 章（%s）失败，已成功 %d / %d 章：%w", i+1, chapter.Title, ready, len(selected), err)
		}
		for node := range ch.Body.Descendants() {
			nodes++
			if node.Type == html.TextNode {
				textBytes += len(node.Data)
			}
			if nodes > 300000 || textBytes > 48<<20 {
				return "", errors.New("书源归档正文超过单册上限，请缩小选章范围")
			}
		}
		entry.Chapters = append(entry.Chapters, ch)
		if section := ch.Body.FirstChild; section != nil && format != "epub" {
			ch.Body.RemoveChild(section)
			root.AppendChild(section)
		}
		ready++
		if progress != nil {
			progress(BookArchiveProgress{Ready: ready, Total: len(selected), Skipped: skippedInBook})
		}
	}
	temp, err := os.MkdirTemp("", "mfetch-booksource-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	if len(ids) < len(book.Chapters) {
		entry.Title += "（选集）"
	}
	if progress != nil {
		progress(BookArchiveProgress{Ready: ready, Total: len(selected), Skipped: skippedInBook, Publishing: true})
	}
	path := filepath.Join(temp, archiveName(entry.Title)+"."+format)
	if format == "epub" {
		data, mime, coverErr := source.Cover(ctx, book.Cover)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if coverErr == nil && len(data) > 0 {
			cover := filepath.Join(temp, "cover")
			if err := os.WriteFile(cover, data, 0600); err != nil {
				return "", err
			}
			entry.Cover = &ebook.Image{File: cover, MIME: mime}
		}
		err = ebook.Write(ctx, path, entry)
		if err == nil {
			err = checkExportedEPUB(path)
		}
	} else {
		err = writeTextDocument(ctx, path, format, temp, root)
	}
	if err != nil {
		return "", err
	}
	return fsutil.PublishUnique(ctx, path, filepath.Join(dir, filepath.Base(path)))
}

func readSourceChapter(ctx context.Context, source BookChapterSource, chapter booksource.Chapter, catalog map[string]bool, key string) (ebook.Chapter, error) {
	var dir string
	if downloader.PersistentWorkspace(ctx) {
		var err error
		dir, _, err = downloader.ResourceWorkspace(ctx, "booksource-chapter:"+key)
		if err != nil {
			return ebook.Chapter{}, err
		}
		if cached, _, ok := ebook.RestoreChapter(ctx, dir, key); ok {
			return cached, nil
		}
	}
	body, err := source.Body(ctx, chapter, catalog)
	if err != nil {
		return ebook.Chapter{}, err
	}
	section := makeNode("article", atom.Article, "")
	section.AppendChild(makeNode("h2", atom.H2, chapter.Title))
	for n := body.FirstChild; n != nil; n = body.FirstChild {
		body.RemoveChild(n)
		section.AppendChild(n)
	}
	root := &html.Node{Type: html.DocumentNode}
	root.AppendChild(section)
	entry := ebook.Chapter{ID: chapter.ID, Title: chapter.Title, Volume: chapter.Volume, Body: root}
	if dir != "" {
		err = ebook.CheckpointChapter(ctx, dir, key, entry, nil)
	}
	return entry, err
}

package media

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"media-fetcher/core/booksource"
	"media-fetcher/core/extractor"
)

const BookSourceSite = "booksource"

type BookSources struct{ sources map[string]*booksource.Source }

func LoadBookSources(dir string) (*BookSources, error) {
	result := &BookSources{sources: make(map[string]*booksource.Source)}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	var problems error
	duplicates := map[string]bool{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, entry.Name()))
		if err != nil {
			problems = errors.Join(problems, err)
			continue
		}
		src, err := booksource.Load(f)
		f.Close()
		if err != nil {
			problems = errors.Join(problems, err)
			continue
		}
		if result.sources[src.ID()] != nil || duplicates[src.ID()] {
			delete(result.sources, src.ID())
			duplicates[src.ID()] = true
			problems = errors.Join(problems, errors.New("存在重复书源 ID"))
			continue
		}
		result.sources[src.ID()] = src
	}
	return result, problems
}

func (*BookSources) SiteID() string { return BookSourceSite }
func (c *BookSources) Match(raw string) bool {
	for _, src := range c.sources {
		if src.Matches(raw) {
			return true
		}
	}
	return false
}

func (c *BookSources) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if opt.AccountID != "" || opt.RequireAuth {
		return nil, extractor.ErrAPIDenied
	}
	var selected *booksource.Source
	for _, src := range c.sources {
		if !src.Matches(raw) {
			continue
		}
		if selected != nil {
			return nil, errors.New("链接匹配多个本地书源，请保留一个明确规则")
		}
		selected = src
	}
	if selected == nil {
		return nil, extractor.ErrUnsupportedMedia
	}
	book, err := selected.Inspect(ctx, raw)
	if err != nil {
		return nil, err
	}
	if data, mime, err := selected.Cover(ctx, book.Cover); err == nil && len(data) > 0 {
		book.CoverPreview = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	return &extractor.MediaInfo{ID: book.ID, SiteID: BookSourceSite, Title: book.Title, Author: book.Author,
		Type: extractor.MediaTypeDocument, SourceURL: book.SourceURL, IsAnonymous: true, BookSource: &book}, nil
}

func (c *BookSources) ResolveDownload(ctx context.Context, raw string, archive BookArchiveOptions) (*booksource.Source, booksource.Book, error) {
	src := c.sources[archive.SourceID]
	if src == nil || src.Revision() != archive.Revision || !src.Matches(raw) {
		return nil, booksource.Book{}, errors.New("原书源规则已变化，请重新解析并确认")
	}
	book, err := src.Inspect(ctx, raw)
	return src, book, err
}

type BookArchiveOptions struct {
	SourceID, Revision, Format string
	ChapterIDs                 []string
}

func ValidateBookArchive(opt BookArchiveOptions) error {
	if len(opt.SourceID) == 0 || len(opt.SourceID) > 40 || !hexIdentity(opt.Revision) || len(opt.ChapterIDs) == 0 || len(opt.ChapterIDs) > 3000 {
		return errors.New("书源或章节选择无效")
	}
	switch opt.Format {
	case "epub", "txt", "md", "docx":
	default:
		return errors.New("无效的文档格式")
	}
	seen := make(map[string]bool, len(opt.ChapterIDs))
	for _, id := range opt.ChapterIDs {
		if seen[id] || !hexIdentity(id) {
			return errors.New("无效或重复的章节身份")
		}
		seen[id] = true
	}
	return nil
}

func hexIdentity(s string) bool {
	return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == ""
}

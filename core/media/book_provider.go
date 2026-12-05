package media

import (
	"context"

	"golang.org/x/net/html"

	"media-fetcher/core/booksource"
)

// BookProvider 统一抽象自定义 JSON 书源与内置 Go 文学搜索渠道，共用发现、切源、缓存与归档链路。
type BookProvider interface {
	BookChapterSource
	ID() string
	Name() string
	Edition() string
	BaseURL() string
	Builtin() bool
	DirectMatch() bool
	HasSearch() bool
	Matches(raw string) bool
	FindAlternate(originSite, originID, originURL string) (booksource.WorkBinding, bool)
	Search(ctx context.Context, query string) ([]booksource.SearchCandidate, error)
	Inspect(ctx context.Context, raw string) (booksource.Book, error)
}

// jsonBookProvider 将用户导入的 JSON 书源适配到统一的 BookProvider 接口。
type jsonBookProvider struct {
	src *booksource.Source
}

func (p jsonBookProvider) ID() string        { return p.src.ID() }
func (p jsonBookProvider) Name() string      { return p.src.Name() }
func (p jsonBookProvider) Edition() string   { return p.src.Edition() }
func (p jsonBookProvider) BaseURL() string   { return p.src.BaseURL() }
func (p jsonBookProvider) Revision() string  { return p.src.Revision() }
func (p jsonBookProvider) Builtin() bool     { return false }
func (p jsonBookProvider) DirectMatch() bool { return true }
func (p jsonBookProvider) HasSearch() bool   { return p.src.HasSearch() }
func (p jsonBookProvider) Matches(u string) bool {
	return p.src.Matches(u)
}
func (p jsonBookProvider) FindAlternate(site, id, raw string) (booksource.WorkBinding, bool) {
	return p.src.FindAlternate(site, id, raw)
}
func (p jsonBookProvider) Search(ctx context.Context, query string) ([]booksource.SearchCandidate, error) {
	return p.src.Search(ctx, query)
}
func (p jsonBookProvider) Inspect(ctx context.Context, raw string) (booksource.Book, error) {
	return p.src.Inspect(ctx, raw)
}
func (p jsonBookProvider) Cover(ctx context.Context, raw string) ([]byte, string, error) {
	return p.src.Cover(ctx, raw)
}
func (p jsonBookProvider) Body(ctx context.Context, ch booksource.Chapter, catalog map[string]bool) (*html.Node, error) {
	return p.src.Body(ctx, ch, catalog)
}

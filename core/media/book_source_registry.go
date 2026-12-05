package media

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"media-fetcher/core/booksource"
	"media-fetcher/core/extractor"
)

const BookSourceSite = "booksource"
const bookSourceStateFile = ".state.json"

var bookIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// SourceInfo 提供设置页展示的本地书源只读摘要。
type SourceInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Edition    string `json:"edition,omitempty"`
	Base       string `json:"base"`
	Enabled    bool   `json:"enabled"`
	Searchable bool   `json:"searchable"`
	Filename   string `json:"filename"`
	Revision   string `json:"revision"`
}

type bookSourceState struct {
	Disabled []string `json:"disabled,omitempty"`
}

type BookSources struct {
	sources  map[string]*booksource.Source
	files    map[string]string
	disabled map[string]bool
}

func LoadBookSources(dir string) (*BookSources, error) {
	return LoadBookSourcesWithOptions(dir, booksource.Options{})
}

func LoadBookSourcesWithOptions(dir string, opts booksource.Options) (*BookSources, error) {
	result := &BookSources{
		sources:  make(map[string]*booksource.Source),
		files:    make(map[string]string),
		disabled: make(map[string]bool),
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if rawState, serr := os.ReadFile(filepath.Join(dir, bookSourceStateFile)); serr == nil && len(rawState) <= 64<<10 {
		var st bookSourceState
		if json.Unmarshal(rawState, &st) == nil {
			for _, id := range st.Disabled {
				if id != "" {
					result.disabled[id] = true
				}
			}
		}
	}
	var problems error
	duplicates := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || strings.HasPrefix(name, ".") || !strings.EqualFold(filepath.Ext(name), ".json") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			problems = errors.Join(problems, err)
			continue
		}
		src, err := booksource.LoadWithOptions(f, opts)
		f.Close()
		if err != nil {
			problems = errors.Join(problems, err)
			continue
		}
		if result.sources[src.ID()] != nil || duplicates[src.ID()] {
			delete(result.sources, src.ID())
			delete(result.files, src.ID())
			duplicates[src.ID()] = true
			problems = errors.Join(problems, errors.New("存在重复书源 ID"))
			continue
		}
		result.sources[src.ID()] = src
		result.files[src.ID()] = name
	}
	return result, problems
}

func (*BookSources) SiteID() string { return BookSourceSite }

func (c *BookSources) Source(id string) *booksource.Source {
	if c == nil || c.disabled[id] {
		return nil
	}
	return c.sources[id]
}

func (c *BookSources) Filename(id string) string {
	if c == nil {
		return ""
	}
	return c.files[id]
}

func (c *BookSources) ListAll() []SourceInfo {
	if c == nil {
		return nil
	}
	ids := c.sortedIDs()
	out := make([]SourceInfo, 0, len(ids))
	for _, id := range ids {
		src := c.sources[id]
		out = append(out, SourceInfo{
			ID:         src.ID(),
			Name:       src.Name(),
			Edition:    src.Edition(),
			Base:       src.BaseURL(),
			Enabled:    !c.disabled[id],
			Searchable: src.HasSearch(),
			Filename:   c.files[id],
			Revision:   src.Revision(),
		})
	}
	return out
}

func (c *BookSources) HasSearchable(excludeSourceID string) bool {
	if c == nil {
		return false
	}
	for id, src := range c.sources {
		if id != excludeSourceID && !c.disabled[id] && src.HasSearch() {
			return true
		}
	}
	return false
}

func (c *BookSources) sortedIDs() []string {
	if c == nil {
		return nil
	}
	ids := make([]string, 0, len(c.sources))
	for id := range c.sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (c *BookSources) Match(raw string) bool {
	if c == nil {
		return false
	}
	for id, src := range c.sources {
		if !c.disabled[id] && src.Matches(raw) {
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
	for _, id := range c.sortedIDs() {
		if c.disabled[id] {
			continue
		}
		src := c.sources[id]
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
	c.AttachAlternatives(&book)
	return &extractor.MediaInfo{ID: book.ID, SiteID: BookSourceSite, Title: book.Title, Author: book.Author,
		Type: extractor.MediaTypeDocument, SourceURL: book.SourceURL, IsAnonymous: true, BookSource: &book}, nil
}

// AttachAlternatives 查找本地显式绑定的备选书源并标记是否存在可搜索书源。
func (c *BookSources) AttachAlternatives(book *extractor.BookSourceWork) {
	if c == nil || book == nil {
		return
	}
	origin := book.Origin
	if origin == nil {
		origin = &extractor.BookWorkOrigin{
			SiteID: book.SourceID, WorkID: book.ID, Title: book.Title, Author: book.Author,
			SourceURL: book.SourceURL, SourceName: book.SourceName, ChapterCount: len(book.Chapters),
		}
		book.Origin = origin
	}
	book.HasSearchableSources = c.HasSearchable(book.SourceID)
	candidates := []extractor.BookTextSource{{
		Kind:       "original",
		SourceID:   origin.SiteID,
		SourceName: origin.SourceName,
		SourceURL:  origin.SourceURL,
		Edition:    book.Edition,
		Revision:   book.Revision,
		Active:     book.ActiveSourceKind != "alternative",
	}}
	if book.ActiveSourceKind != "alternative" {
		candidates[0].SourceID = book.SourceID
	}
	for _, id := range c.sortedIDs() {
		if c.disabled[id] {
			continue
		}
		src := c.sources[id]
		if src.ID() == candidates[0].SourceID {
			continue
		}
		binding, ok := src.FindAlternate(origin.SiteID, origin.WorkID, origin.SourceURL)
		if !ok {
			continue
		}
		edition := binding.Edition
		if edition == "" {
			edition = src.Edition()
		}
		candidates = append(candidates, extractor.BookTextSource{
			Kind:            "alternative",
			SourceID:        src.ID(),
			SourceName:      src.Name(),
			SourceURL:       binding.BookURL,
			Edition:         edition,
			Revision:        src.Revision(),
			Active:          book.ActiveSourceKind == "alternative" && book.SourceID == src.ID() && book.SourceURL == binding.BookURL,
			MatchConfidence: MatchHigh,
			MatchNote:       "已显式绑定",
		})
	}
	if len(candidates) > 1 {
		book.Sources = candidates
	} else {
		book.Sources = nil
	}
}

// InspectAlternate 切换至显式绑定或按需发现的备选书源，始终重新读取目标来源真实目录，不复用原平台目录。
func (c *BookSources) InspectAlternate(ctx context.Context, origin extractor.BookWorkOrigin, originSourceID, originRevision, targetSourceID, targetURL string) (booksource.Book, error) {
	if c == nil {
		return booksource.Book{}, errors.New("未配置本地备选书源")
	}
	if c.disabled[targetSourceID] {
		return booksource.Book{}, errors.New("指定的备选书源已停用")
	}
	src := c.sources[targetSourceID]
	if src == nil {
		return booksource.Book{}, errors.New("指定的备选书源不存在")
	}
	chosenURL := ""
	editionOverride := ""
	if binding, ok := src.FindAlternate(origin.SiteID, origin.WorkID, origin.SourceURL); ok && (targetURL == "" || binding.BookURL == targetURL) {
		chosenURL = binding.BookURL
		editionOverride = binding.Edition
	} else if targetURL != "" && src.HasSearch() && src.Matches(targetURL) {
		chosenURL = targetURL
	} else {
		return booksource.Book{}, errors.New("备选书源未绑定该作品或链接超出书源规则范围")
	}
	book, err := src.Inspect(ctx, chosenURL)
	if err != nil {
		return booksource.Book{}, err
	}
	if data, mime, cerr := src.Cover(ctx, book.Cover); cerr == nil && len(data) > 0 {
		book.CoverPreview = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	if editionOverride != "" {
		book.Edition = editionOverride
	}
	book.Origin = &origin
	book.ActiveSourceKind = "alternative"
	book.HasSearchableSources = c.HasSearchable(originSourceID)
	book.MatchWarning = BuildSourceMatchWarning(origin, book)

	sources := []extractor.BookTextSource{{
		Kind:       "original",
		SourceID:   originSourceID,
		SourceName: origin.SourceName,
		SourceURL:  origin.SourceURL,
		Revision:   originRevision,
		Active:     false,
	}}
	activeIncluded := false
	for _, id := range c.sortedIDs() {
		if c.disabled[id] || id == originSourceID {
			continue
		}
		cand := c.sources[id]
		b, found := cand.FindAlternate(origin.SiteID, origin.WorkID, origin.SourceURL)
		if !found {
			continue
		}
		ed := b.Edition
		if ed == "" {
			ed = cand.Edition()
		}
		active := cand.ID() == src.ID() && b.BookURL == chosenURL
		if active {
			activeIncluded = true
		}
		note := "已显式绑定"
		if active && origin.ChapterCount > 0 && book.ChapterCount != origin.ChapterCount {
			note = fmt.Sprintf("目录共 %d 章（原始平台 %d 章）", book.ChapterCount, origin.ChapterCount)
		}
		sources = append(sources, extractor.BookTextSource{
			Kind:            "alternative",
			SourceID:        cand.ID(),
			SourceName:      cand.Name(),
			SourceURL:       b.BookURL,
			Edition:         ed,
			Revision:        cand.Revision(),
			Active:          active,
			MatchConfidence: MatchHigh,
			MatchNote:       note,
		})
	}
	if !activeIncluded {
		conf, note := ClassifyWorkMatch(origin, book.Title, book.Author)
		if origin.ChapterCount > 0 && book.ChapterCount != origin.ChapterCount {
			if note != "" {
				note += " · "
			}
			note += fmt.Sprintf("目录共 %d 章（原始平台 %d 章）", book.ChapterCount, origin.ChapterCount)
		}
		sources = append(sources, extractor.BookTextSource{
			Kind:            "alternative",
			SourceID:        src.ID(),
			SourceName:      src.Name(),
			SourceURL:       book.SourceURL,
			Edition:         book.Edition,
			Revision:        src.Revision(),
			Active:          true,
			MatchConfidence: conf,
			MatchNote:       note,
		})
	}
	book.Sources = sources
	return book, nil
}

// BuildSourceMatchWarning 综合核对标题、作者与章节结构差异，无法完全一致时明确提示用户自行确认。
func BuildSourceMatchWarning(origin extractor.BookWorkOrigin, switched booksource.Book) string {
	var notes []string
	if origin.Author != "" && switched.Author != "" && normalizeWorkAuthor(origin.Author) != normalizeWorkAuthor(switched.Author) {
		notes = append(notes, fmt.Sprintf("作者与原始平台不一致（备选：%s，原始：%s）", switched.Author, origin.Author))
	} else if origin.Author != "" && switched.Author == "" {
		notes = append(notes, "备选来源未提供作者信息")
	}
	if origin.Title != "" && switched.Title != "" && normalizeWorkTitle(origin.Title) != normalizeWorkTitle(switched.Title) {
		notes = append(notes, fmt.Sprintf("书名与原始平台存在差异（备选：%s）", switched.Title))
	}
	if len(notes) == 0 {
		return ""
	}
	return strings.Join(notes, "；") + "，请自行核对作品版本后再归档。"
}

func (c *BookSources) ResolveDownload(ctx context.Context, raw string, archive BookArchiveOptions) (*booksource.Source, booksource.Book, error) {
	if c == nil {
		return nil, booksource.Book{}, errors.New("本地书源未加载")
	}
	targetURL := raw
	if archive.ActiveSourceURL != "" {
		targetURL = archive.ActiveSourceURL
	}
	if c.disabled[archive.SourceID] {
		return nil, booksource.Book{}, errors.New("原书源已停用，请重新启用或选择其他来源")
	}
	src := c.sources[archive.SourceID]
	if src == nil || src.Revision() != archive.Revision || !src.Matches(targetURL) {
		return nil, booksource.Book{}, errors.New("原书源规则已变化，请重新解析并确认")
	}
	book, err := src.Inspect(ctx, targetURL)
	return src, book, err
}

type BookArchiveOptions struct {
	SourceID, Revision, Format string
	ChapterIDs                 []string
	ActiveSourceURL            string `json:"ActiveSourceURL,omitempty"`
	ActiveSourceKind           string `json:"ActiveSourceKind,omitempty"`
}

func ValidBookIdentity(id string) bool {
	return bookIDPattern.MatchString(id)
}

func ValidateBookArchive(opt BookArchiveOptions) error {
	if len(opt.SourceID) == 0 || len(opt.SourceID) > 40 || !hexIdentity(opt.Revision) || len(opt.ChapterIDs) == 0 || len(opt.ChapterIDs) > 5000 {
		return errors.New("书源或章节选择无效")
	}
	switch opt.Format {
	case "epub", "txt", "md", "docx":
	default:
		return errors.New("无效的文档格式")
	}
	switch opt.ActiveSourceKind {
	case "", "original", "alternative":
	default:
		return errors.New("无效的正文来源类型")
	}
	if opt.ActiveSourceURL != "" {
		u, err := url.Parse(opt.ActiveSourceURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(opt.ActiveSourceURL) > 2048 {
			return errors.New("无效的正文来源链接")
		}
	}
	seen := make(map[string]bool, len(opt.ChapterIDs))
	for _, id := range opt.ChapterIDs {
		if seen[id] || !ValidBookIdentity(id) {
			return errors.New("无效或重复的章节身份")
		}
		seen[id] = true
	}
	return nil
}

func hexIdentity(s string) bool {
	return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == ""
}

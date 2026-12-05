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

// SourceInfo 提供设置页展示的文学书源只读摘要（区分内置来源与自定义来源）。
type SourceInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Edition     string `json:"edition,omitempty"`
	Base        string `json:"base"`
	Builtin     bool   `json:"builtin"`
	DirectMatch bool   `json:"directMatch"`
	Enabled     bool   `json:"enabled"`
	Searchable  bool   `json:"searchable"`
	Filename    string `json:"filename,omitempty"`
	Revision    string `json:"revision"`
}

type bookSourceState struct {
	Disabled []string `json:"disabled,omitempty"`
}

type BookSources struct {
	sources  map[string]BookProvider
	files    map[string]string
	disabled map[string]bool
}

func LoadBookSources(dir string) (*BookSources, error) {
	return LoadBookSourcesWithOptions(dir, booksource.Options{})
}

func LoadBookSourcesWithOptions(dir string, opts booksource.Options) (*BookSources, error) {
	return LoadBookSourcesWithBuiltins(dir, opts, nil)
}

// LoadDefaultBookSources 加载随程序内置的文学搜索渠道，并合并用户本地书源目录中的自定义 JSON 规则。
func LoadDefaultBookSources(dir string, opts booksource.Options) (*BookSources, error) {
	return LoadBookSourcesWithBuiltins(dir, opts, BuiltinBookProviders(opts))
}

// LoadBookSourcesWithBuiltins 加载指定的内置书源与本地目录自定义 JSON 书源；ID 冲突时不静默覆盖内置来源。
func LoadBookSourcesWithBuiltins(dir string, opts booksource.Options, builtins []BookProvider) (*BookSources, error) {
	result := &BookSources{
		sources:  make(map[string]BookProvider),
		files:    make(map[string]string),
		disabled: make(map[string]bool),
	}
	for _, b := range builtins {
		if b != nil && b.ID() != "" {
			result.sources[b.ID()] = b
		}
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
		if existing := result.sources[src.ID()]; existing != nil {
			if existing.Builtin() {
				// 自定义 JSON 与内置书源 ID 冲突时绝不静默覆盖内置来源。
				problems = errors.Join(problems, fmt.Errorf("自定义书源 %q 与内置书源 ID 冲突，已忽略", src.ID()))
				continue
			}
			delete(result.sources, src.ID())
			delete(result.files, src.ID())
			duplicates[src.ID()] = true
			problems = errors.Join(problems, errors.New("存在重复书源 ID"))
			continue
		}
		if duplicates[src.ID()] {
			problems = errors.Join(problems, errors.New("存在重复书源 ID"))
			continue
		}
		result.sources[src.ID()] = jsonBookProvider{src: src}
		result.files[src.ID()] = name
	}
	return result, problems
}

func (*BookSources) SiteID() string { return BookSourceSite }

func (c *BookSources) Provider(id string) BookProvider {
	if c == nil || c.disabled[id] {
		return nil
	}
	return c.sources[id]
}

func (c *BookSources) HasID(id string) bool {
	if c == nil {
		return false
	}
	_, ok := c.sources[id]
	return ok
}

func (c *BookSources) IsBuiltin(id string) bool {
	if c == nil {
		return false
	}
	src := c.sources[id]
	return src != nil && src.Builtin()
}

// FindByHost 检查是否存在使用相同域名的已注册书源（用于导入自定义规则时避免域名重叠冲突）。
func (c *BookSources) FindByHost(rawBase string) (BookProvider, bool) {
	if c == nil {
		return nil, false
	}
	targetHost := normalizedHost(rawBase)
	if targetHost == "" {
		return nil, false
	}
	for _, id := range c.sortedIDs() {
		src := c.sources[id]
		if normalizedHost(src.BaseURL()) == targetHost {
			return src, true
		}
	}
	return nil, false
}

func normalizedHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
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
			ID:          src.ID(),
			Name:        src.Name(),
			Edition:     src.Edition(),
			Base:        src.BaseURL(),
			Builtin:     src.Builtin(),
			DirectMatch: src.DirectMatch(),
			Enabled:     !c.disabled[id],
			Searchable:  src.HasSearch(),
			Filename:    c.files[id],
			Revision:    src.Revision(),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Builtin != out[j].Builtin {
			return out[i].Builtin
		}
		return out[i].ID < out[j].ID
	})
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
		if !c.disabled[id] && src.DirectMatch() && src.Matches(raw) {
			return true
		}
	}
	return false
}

func (c *BookSources) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if opt.AccountID != "" || opt.RequireAuth {
		return nil, extractor.ErrAPIDenied
	}
	var selected BookProvider
	for _, id := range c.sortedIDs() {
		if c.disabled[id] {
			continue
		}
		src := c.sources[id]
		if !src.DirectMatch() || !src.Matches(raw) {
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
		Kind:         "original",
		SourceID:     originSourceID,
		SourceName:   origin.SourceName,
		SourceURL:    origin.SourceURL,
		Title:        origin.Title,
		Author:       origin.Author,
		ChapterCount: origin.ChapterCount,
		Revision:     originRevision,
		Active:       false,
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
			Title:           book.Title,
			Author:          book.Author,
			ChapterCount:    book.ChapterCount,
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

var ErrBookSourceChanged = errors.New("原书源已停用或规则已变化，请重新解析并确认")

// ResolveProvider 仅校验书源存在、已启用、规则版本一致及链接合法，不发起网络请求，供复用已冻结目录快照前校验。
func (c *BookSources) ResolveProvider(raw string, archive BookArchiveOptions) (BookProvider, string, error) {
	if c == nil {
		return nil, "", fmt.Errorf("%w: 本地书源未加载", ErrBookSourceChanged)
	}
	targetURL := raw
	if archive.ActiveSourceURL != "" {
		targetURL = archive.ActiveSourceURL
	}
	if c.disabled[archive.SourceID] {
		return nil, "", fmt.Errorf("%w: 原书源已停用，请重新启用或选择其他来源", ErrBookSourceChanged)
	}
	src := c.sources[archive.SourceID]
	if src == nil || src.Revision() != archive.Revision || !src.Matches(targetURL) {
		return nil, "", ErrBookSourceChanged
	}
	return src, targetURL, nil
}

func (c *BookSources) ResolveDownload(ctx context.Context, raw string, archive BookArchiveOptions) (BookProvider, booksource.Book, error) {
	src, targetURL, err := c.ResolveProvider(raw, archive)
	if err != nil {
		return nil, booksource.Book{}, err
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

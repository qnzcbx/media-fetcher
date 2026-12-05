package media

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"media-fetcher/core/extractor"
)

const (
	MatchHigh         = "high"
	MatchInsufficient = "insufficient"
	MatchMismatch     = "mismatch"
	MatchUnrelated    = "unrelated"
)

const (
	maxDiscoverySources     = 8
	maxDiscoveryConcurrency = 2
	perSourceSearchTimeout  = 10 * time.Second
)

var nonNovelTitleHints = []string{
	"百度百科", "维基百科", "百科", "作品简介", "剧情简介", "人物志", "人物介绍",
	"角色介绍", "书评", "影评", "剧透", "读后感", "解析", "攻略", "同人", "番外合集", "设定集",
}

func hasNonNovelSuffix(origBase, targetBase string) bool {
	if targetBase == origBase || len(targetBase) <= len(origBase) {
		return false
	}
	extra := strings.ReplaceAll(targetBase, origBase, "")
	for _, hint := range nonNovelTitleHints {
		if strings.Contains(extra, hint) {
			return true
		}
	}
	return false
}

// ClassifyWorkMatch 综合规范化书名（剥离分类前缀与版本后缀）及作者区分匹配级别，不因书名相同就认定为同一作品。
func ClassifyWorkMatch(origin extractor.BookWorkOrigin, candTitle, candAuthor string) (string, string) {
	origTitle := normalizeWorkTitle(origin.Title)
	targetTitle := normalizeWorkTitle(candTitle)
	if origTitle == "" || targetTitle == "" {
		return MatchUnrelated, ""
	}
	origBase := stripEditionSuffix(origTitle)
	targetBase := stripEditionSuffix(targetTitle)

	exactTitle := origTitle == targetTitle
	baseTitle := origBase != "" && origBase == targetBase
	contained := len([]rune(origBase)) >= 2 && (strings.Contains(targetBase, origBase) || strings.Contains(origBase, targetBase))
	if !exactTitle && !baseTitle && !contained {
		return MatchUnrelated, ""
	}
	if !exactTitle && !baseTitle && hasNonNovelSuffix(origBase, targetBase) {
		return MatchUnrelated, ""
	}

	origAuthor := normalizeWorkAuthor(origin.Author)
	targetAuthor := normalizeWorkAuthor(candAuthor)

	if origAuthor != "" && targetAuthor != "" {
		// 高置信匹配要求归一化作者严格一致，不通过宽松子串产生高置信结论。
		authorExact := origAuthor == targetAuthor
		if !authorExact {
			// 纯同名但不同作者明确标为 mismatch 提示用户；仅部分包含且作者不同（如衍生/同人）直接过滤。
			if exactTitle || baseTitle {
				return MatchMismatch, fmt.Sprintf("作者不同（候选：%s）", strings.TrimSpace(candAuthor))
			}
			return MatchUnrelated, ""
		}
		if exactTitle {
			return MatchHigh, "书名与作者一致"
		}
		if baseTitle {
			return MatchHigh, "书名相近且作者一致"
		}
		return MatchInsufficient, "作者一致但标题存在差异（疑似续集或衍生版），请核对"
	}

	if exactTitle || baseTitle {
		return MatchInsufficient, "标题一致，缺少作者信息，请自行核对"
	}
	if strings.HasPrefix(targetBase, origBase) {
		return MatchInsufficient, "标题含原书名且缺少作者（疑似续集或同人），请核对"
	}
	return MatchUnrelated, ""
}

func normalizeWorkTitle(raw string) string {
	s := stripCategoryTag(raw)
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Trim(s, "《》<>「」『』\"'“”‘’")
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) || r == '·' || r == '・' || r == ':' || r == '：' || r == '-' || r == '_' {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func stripEditionSuffix(normTitle string) string {
	for _, open := range []rune{'(', '（', '[', '【'} {
		if idx := strings.IndexRune(normTitle, open); idx > 0 {
			normTitle = normTitle[:idx]
		}
	}
	return normTitle
}

func normalizeWorkAuthor(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, prefix := range []string{"作者：", "作者:", "by ", "著：", "著:"} {
		s = strings.TrimPrefix(s, prefix)
	}
	s = strings.TrimSuffix(s, "著")
	var sb strings.Builder
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// DiscoverAlternatives 按需并发查询已启用且具备搜索能力的书源（内置及自定义），单源失败不影响其他来源。
func (c *BookSources) DiscoverAlternatives(ctx context.Context, origin extractor.BookWorkOrigin, excludeSourceID string) ([]extractor.BookTextSource, int) {
	if c == nil || strings.TrimSpace(origin.Title) == "" {
		return nil, 0
	}
	query := strings.TrimSpace(origin.Title)
	var searchable []BookProvider
	for _, id := range c.sortedIDs() {
		if id == excludeSourceID || c.disabled[id] {
			continue
		}
		src := c.sources[id]
		if src != nil && src.HasSearch() {
			searchable = append(searchable, src)
			if len(searchable) >= maxDiscoverySources {
				break
			}
		}
	}
	if len(searchable) == 0 {
		return nil, 0
	}

	type sourceOutcome struct {
		items []extractor.BookTextSource
		err   error
	}
	outcomes := make([]sourceOutcome, len(searchable))
	sem := make(chan struct{}, maxDiscoveryConcurrency)
	var wg sync.WaitGroup

	for i, src := range searchable {
		wg.Add(1)
		go func(idx int, s BookProvider) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				outcomes[idx].err = ctx.Err()
				return
			}
			defer func() { <-sem }()

			sctx, cancel := context.WithTimeout(ctx, perSourceSearchTimeout)
			defer cancel()
			hits, err := s.Search(sctx, query)
			if err != nil {
				outcomes[idx].err = err
				return
			}
			var found []extractor.BookTextSource
			for _, hit := range hits {
				conf, note := ClassifyWorkMatch(origin, hit.Title, hit.Author)
				if conf == MatchUnrelated {
					continue
				}
				found = append(found, extractor.BookTextSource{
					Kind:            "alternative",
					SourceID:        hit.SourceID,
					SourceName:      hit.SourceName,
					SourceURL:       hit.BookURL,
					Title:           hit.Title,
					Author:          hit.Author,
					Edition:         hit.Edition,
					Revision:        hit.Revision,
					Active:          false,
					MatchConfidence: conf,
					MatchNote:       note,
				})
			}
			outcomes[idx].items = found
		}(i, src)
	}
	wg.Wait()

	seen := map[string]bool{}
	var results []extractor.BookTextSource
	failed := 0
	for _, o := range outcomes {
		if o.err != nil {
			failed++
			continue
		}
		hasHigh := false
		for _, item := range o.items {
			if item.MatchConfidence == MatchHigh {
				hasHigh = true
				break
			}
		}
		extraInsufficient := 0
		for _, item := range o.items {
			if hasHigh && item.MatchConfidence == MatchInsufficient {
				if extraInsufficient >= 1 {
					continue
				}
				extraInsufficient++
			}
			key := item.SourceID + "\x00" + item.SourceURL
			if seen[key] {
				continue
			}
			seen[key] = true
			results = append(results, item)
		}
	}

	rank := func(conf string) int {
		switch conf {
		case MatchHigh:
			return 0
		case MatchInsufficient:
			return 1
		case MatchMismatch:
			return 2
		default:
			return 3
		}
	}
	origNorm := normalizeWorkTitle(origin.Title)
	sort.SliceStable(results, func(i, j int) bool {
		ri, rj := rank(results[i].MatchConfidence), rank(results[j].MatchConfidence)
		if ri != rj {
			return ri < rj
		}
		ei := normalizeWorkTitle(results[i].Title) == origNorm
		ej := normalizeWorkTitle(results[j].Title) == origNorm
		if ei != ej {
			return ei
		}
		if results[i].SourceID != results[j].SourceID {
			return results[i].SourceID < results[j].SourceID
		}
		return results[i].SourceURL < results[j].SourceURL
	})
	return results, failed
}

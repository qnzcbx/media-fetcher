package media

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"media-fetcher/core/booksource"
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

// ClassifyWorkMatch 综合规范化书名与作者区分匹配级别，不因书名相同就认定为同一作品。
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

	origAuthor := normalizeWorkAuthor(origin.Author)
	targetAuthor := normalizeWorkAuthor(candAuthor)

	if origAuthor != "" && targetAuthor != "" {
		authorMatch := origAuthor == targetAuthor ||
			(len([]rune(origAuthor)) >= 2 && (strings.Contains(targetAuthor, origAuthor) || strings.Contains(origAuthor, targetAuthor)))
		if !authorMatch {
			return MatchMismatch, fmt.Sprintf("作者不同（候选：%s）", strings.TrimSpace(candAuthor))
		}
		if exactTitle || baseTitle {
			if exactTitle {
				return MatchHigh, "书名与作者一致"
			}
			return MatchHigh, "书名相近且作者一致"
		}
		return MatchInsufficient, "标题部分匹配，请核对版本"
	}

	if exactTitle || baseTitle {
		return MatchInsufficient, "标题一致，缺少作者信息，请自行核对"
	}
	return MatchInsufficient, "标题相近，缺少作者信息，请自行核对"
}

func normalizeWorkTitle(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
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

// DiscoverAlternatives 按需并发查询已启用且具备搜索规则的本地书源，单源失败不影响其他来源。
func (c *BookSources) DiscoverAlternatives(ctx context.Context, origin extractor.BookWorkOrigin, excludeSourceID string) ([]extractor.BookTextSource, int) {
	if c == nil || strings.TrimSpace(origin.Title) == "" {
		return nil, 0
	}
	query := strings.TrimSpace(origin.Title)
	var searchable []*booksource.Source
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
		go func(idx int, s *booksource.Source) {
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
		for _, item := range o.items {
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
	sort.SliceStable(results, func(i, j int) bool {
		ri, rj := rank(results[i].MatchConfidence), rank(results[j].MatchConfidence)
		if ri != rj {
			return ri < rj
		}
		if results[i].SourceID != results[j].SourceID {
			return results[i].SourceID < results[j].SourceID
		}
		return results[i].SourceURL < results[j].SourceURL
	})
	return results, failed
}

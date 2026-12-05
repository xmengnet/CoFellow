package recall

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"liyp.cc/cofellow/internal/memory/store"
)

// HeuristicSelector 启发式规则与词频相关度打分器 (无网络与纯 Go 本地可用)
type HeuristicSelector struct{}

// NewHeuristicSelector 创建启发式选择器
func NewHeuristicSelector() *HeuristicSelector {
	return &HeuristicSelector{}
}

type scoredItem struct {
	filename string
	score    int
}

// Select 对候选清单计算相关性打分并选取 Top-K 条目
func (h *HeuristicSelector) Select(ctx context.Context, query string, manifest []store.MemoryManifestItem) ([]string, error) {
	if len(manifest) == 0 {
		return nil, nil
	}

	terms := tokenize(query)
	if len(terms) == 0 {
		return nil, nil
	}

	queryLower := strings.ToLower(query)
	var scores []scoredItem

	for _, item := range manifest {
		score := 0
		nameLower := strings.ToLower(item.Name)
		descLower := strings.ToLower(item.Description)

		// 1. 完整短语或 slug 匹配给予最高加权
		if strings.Contains(queryLower, nameLower) || strings.Contains(nameLower, queryLower) {
			score += 15
		}

		// 2. 词元打分
		for _, t := range terms {
			if len(t) < 2 {
				continue
			}
			if strings.Contains(nameLower, t) {
				score += 6
			}
			if strings.Contains(descLower, t) {
				score += 4
			}
		}

		// 3. 用户与反馈类型在一般对话中略微提高优先级
		if item.Type == store.TypeFeedback || item.Type == store.TypeUser {
			score += 1
		}

		if score > 0 {
			scores = append(scores, scoredItem{
				filename: item.Filename,
				score:    score,
			})
		}
	}

	if len(scores) == 0 {
		return nil, nil
	}

	// 按打分降序排列
	sort.Slice(scores, func(i, j int) bool {
		return scores[i].score > scores[j].score
	})

	limit := 5
	if len(scores) < limit {
		limit = len(scores)
	}

	result := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		result = append(result, scores[i].filename)
	}

	return result, nil
}

func tokenize(s string) []string {
	var words []string
	var current strings.Builder

	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			current.WriteRune(unicode.ToLower(r))
		} else {
			if current.Len() > 0 {
				words = append(words, current.String())
				current.Reset()
			}
		}
	}
	if current.Len() > 0 {
		words = append(words, current.String())
	}
	return words
}

package recall

import (
	"context"
	"sort"
	"strings"

	"liyp.cc/cofellow/internal/memory/store"
)

// HeuristicSelector 启发式规则与词频相关度打分器 (无网络与纯 Go 本地可用)
type HeuristicSelector struct{}

// NewHeuristicSelector 创建启发式选择器
func NewHeuristicSelector() *HeuristicSelector {
	return &HeuristicSelector{}
}

// Select 对候选清单计算相关性打分并选取 Top-K 条目
func (h *HeuristicSelector) Select(ctx context.Context, query string, manifest []store.MemoryManifestItem) ([]string, error) {
	scores := h.Rank(query, manifest)
	limit := 5
	if len(scores) < limit {
		limit = len(scores)
	}
	result := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		result = append(result, scores[i].Filename)
	}
	return result, nil
}

// ScoredItem 是本地打分后的候选条目，供预筛（prefilter）与精排共用。
type ScoredItem struct {
	Filename string
	Score    int
}

// Rank 返回按相关度降序排列的候选（不截断）。
//
// 与 Select 的区别：Select 是「最终答案」（至多 5 条），Rank 是「给下一步
// 缩小范围的候选池」。两步式召回靠它把全量 manifest 压到几十条，
// 再交给模型精排 —— 全量喂模型的成本随记忆条数线性增长，无法收敛。
//
// 打分命中不了任何词元时返回空切片，调用方据此决定是否回退到全量候选。
func (h *HeuristicSelector) Rank(query string, manifest []store.MemoryManifestItem) []ScoredItem {
	terms := tokenize(query)
	if len(manifest) == 0 || len(terms) == 0 {
		return nil
	}

	queryLower := strings.ToLower(query)
	scores := make([]ScoredItem, 0, len(manifest))

	for _, item := range manifest {
		score := 0
		nameLower := strings.ToLower(item.Name)
		descLower := strings.ToLower(item.Description)
		titleLower := strings.ToLower(item.Filename)

		// 1. 完整短语或 slug 匹配给予最高加权
		if nameLower != "" && (strings.Contains(queryLower, nameLower) || strings.Contains(nameLower, queryLower)) {
			score += 15
		}

		// 2. 词元打分
		for _, t := range terms {
			if len(t) < 2 {
				continue
			}
			if strings.Contains(nameLower, t) || strings.Contains(titleLower, t) {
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
			scores = append(scores, ScoredItem{Filename: item.Filename, Score: score})
		}
	}

	// 按打分降序排列；同分时按文件名稳定排序，保证同一输入结果一致
	// （会话内召回顺序决定注入顺序，不稳定会让前缀缓存失效）。
	sort.SliceStable(scores, func(i, j int) bool {
		if scores[i].Score != scores[j].Score {
			return scores[i].Score > scores[j].Score
		}
		return scores[i].Filename < scores[j].Filename
	})
	return scores
}

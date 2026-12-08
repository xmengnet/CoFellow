package recall

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
)

// ModelSelector 使用轻量 LLM 结合 HeuristicFallback 评估记忆相关度
type ModelSelector struct {
	model    loop.ModelClient
	fallback *HeuristicSelector
}

// NewModelSelector 创建大模型记忆选择器
func NewModelSelector(model loop.ModelClient) *ModelSelector {
	return &ModelSelector{
		model:    model,
		fallback: NewHeuristicSelector(),
	}
}

// maxPrefilterCandidates 是喂给模型精排的候选上限。
//
// 全量 manifest 喂模型的成本随记忆条数线性增长：本仓库实测 184 条记忆时
// 每次召回要发 ~12.5K tokens，500 条就要 34K，且每轮都发一次。先用本地
// 打分把池子压到这个量级，成本就与记忆总量解耦了。
//
// 取 20 而非更小：本地打分是「词面匹配」，会漏掉同义改写；留足余量让
// 模型在小池子里做语义判断，比把它饿死在 5 条候选上更安全。
const maxPrefilterCandidates = 20

// Select 优先调用模型评估相关度，发生超时或解析异常时无缝回退到本地启发式选择器
func (s *ModelSelector) Select(ctx context.Context, query string, manifest []store.MemoryManifestItem) ([]string, error) {
	if s.model == nil {
		return s.fallback.Select(ctx, query, manifest)
	}

	candidates := s.prefilter(query, manifest)
	if len(candidates) == 0 {
		return nil, nil
	}

	manifestBytes, err := json.Marshal(candidates)
	if err != nil {
		return s.fallback.Select(ctx, query, manifest)
	}

	systemPrompt := `You are a memory retrieval selector. 
Given a user query and a manifest of memories, select at most 5 most relevant memory filenames that would help answer the query.
Return strictly a valid JSON array of strings containing the filenames (e.g. ["a.md", "b.md"]). If none are relevant, return [].`

	userPrompt := fmt.Sprintf("Query: %s\n\nManifest:\n%s", query, string(manifestBytes))

	messages := []types.ModelMessage{
		{
			Role: types.RoleSystem,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   systemPrompt,
			},
		},
		{
			Role: types.RoleUser,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   userPrompt,
			},
		},
	}

	// 剥离父轮 TurnSink，防止记忆选择器的思考流与 JSON 数组泄漏到主对话气泡中。
	resp, err := s.model.Chat(types.WithoutTurnSink(ctx), messages, nil)
	if err != nil || resp == nil || resp.Text == "" {
		return s.fallback.Select(ctx, query, manifest)
	}

	// 提取并解析 JSON 数组
	text := strings.TrimSpace(resp.Text)
	startIdx := strings.Index(text, "[")
	endIdx := strings.LastIndex(text, "]")
	if startIdx >= 0 && endIdx > startIdx {
		jsonSnippet := text[startIdx : endIdx+1]
		var selected []string
		if err := json.Unmarshal([]byte(jsonSnippet), &selected); err == nil && len(selected) > 0 {
			// 过滤校验确在候选池中（模型理论上只会从池里挑，但可能给出池外名字）
			validMap := make(map[string]bool)
			for _, m := range candidates {
				validMap[m.Filename] = true
			}
			var filtered []string
			for _, f := range selected {
				if validMap[f] {
					filtered = append(filtered, f)
				}
			}
			if len(filtered) > 0 {
				return filtered, nil
			}
		}
	}

	// 兜底
	return s.fallback.Select(ctx, query, manifest)
}

// prefilter 用本地打分把候选池压到 maxPrefilterCandidates。
//
// 三种回退策略，保证「预筛永远不会让召回变差」：
//   - 本地打分有命中：取前 N 条；
//   - 本地打分零命中（同义改写、纯语义相关）：保留全部候选交给模型，
//     此时模型是唯一有判断力的环节，不能先把它饿死；
//   - 候选本身不超过 N：原样返回，不再浪费一次排序。
func (s *ModelSelector) prefilter(query string, manifest []store.MemoryManifestItem) []store.MemoryManifestItem {
	if len(manifest) <= maxPrefilterCandidates {
		return manifest
	}

	ranked := s.fallback.Rank(query, manifest)
	if len(ranked) == 0 {
		return manifest
	}
	if len(ranked) > maxPrefilterCandidates {
		ranked = ranked[:maxPrefilterCandidates]
	}

	byFile := make(map[string]store.MemoryManifestItem, len(manifest))
	for _, m := range manifest {
		byFile[m.Filename] = m
	}
	out := make([]store.MemoryManifestItem, 0, len(ranked))
	for _, r := range ranked {
		if m, ok := byFile[r.Filename]; ok {
			out = append(out, m)
		}
	}
	return out
}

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

// Select 优先调用模型评估相关度，发生超时或解析异常时无缝回退到本地启发式选择器
func (s *ModelSelector) Select(ctx context.Context, query string, manifest []store.MemoryManifestItem) ([]string, error) {
	if s.model == nil {
		return s.fallback.Select(ctx, query, manifest)
	}

	manifestBytes, err := json.Marshal(manifest)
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
			// 过滤校验确在 manifest 中
			validMap := make(map[string]bool)
			for _, m := range manifest {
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

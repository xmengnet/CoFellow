package extraction

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
	"zcode-go/internal/memory/store"
)

// ModelExtractor 利用大模型分析多轮对话并提炼结构化记忆实体
type ModelExtractor struct {
	model    loop.ModelClient
	fallback *HeuristicExtractor
}

// NewModelExtractor 创建基于 LLM 的记忆提炼器
func NewModelExtractor(model loop.ModelClient) *ModelExtractor {
	return &ModelExtractor{
		model:    model,
		fallback: NewHeuristicExtractor(),
	}
}

type extractedItemJSON struct {
	Name        string           `json:"name"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Type        store.MemoryType `json:"type"`
	Content     string           `json:"content"`
}

// Extract 调用大模型提炼持久化记忆
func (m *ModelExtractor) Extract(ctx context.Context, transcript string, existingManifest []store.MemoryManifestItem) ([]*store.MemoryEntry, error) {
	if m.model == nil {
		return m.fallback.Extract(ctx, transcript, existingManifest)
	}

	manifestBytes, _ := json.Marshal(existingManifest)

	systemPrompt := `You are an expert memory distiller for an AI coding assistant.
Analyze the recent conversation transcript and extract any NEW durable facts about:
1. User preferences or environment constraints (type: "user" or "feedback")
2. Project architecture decisions or domain rules (type: "project")
3. Important external references or links (type: "reference")

Do NOT extract transient status or trivial chit-chat.
Return strictly a valid JSON array of objects:
[
  {
    "name": "short-kebab-slug",
    "title": "Concise Title",
    "description": "One-line summary",
    "type": "feedback|user|project|reference",
    "content": "Fact description\n\n**Why:** Reason\n**How to apply:** Guidance"
  }
]
If nothing new and durable to extract, return [].`

	userPrompt := fmt.Sprintf("Existing Memories:\n%s\n\nRecent Transcript:\n%s", string(manifestBytes), transcript)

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

	// 剥离父轮 TurnSink，避免后台提炼调用把内部输出推送到用户可见流。
	resp, err := m.model.Chat(types.WithoutTurnSink(ctx), messages, nil)
	if err != nil || resp == nil || resp.Text == "" {
		return m.fallback.Extract(ctx, transcript, existingManifest)
	}

	text := strings.TrimSpace(resp.Text)
	startIdx := strings.Index(text, "[")
	endIdx := strings.LastIndex(text, "]")
	if startIdx >= 0 && endIdx > startIdx {
		jsonSnippet := text[startIdx : endIdx+1]
		var items []extractedItemJSON
		if err := json.Unmarshal([]byte(jsonSnippet), &items); err == nil && len(items) > 0 {
			var entries []*store.MemoryEntry
			for _, item := range items {
				if item.Name == "" || item.Content == "" {
					continue
				}
				typ := item.Type
				if typ == "" {
					typ = store.TypeFeedback
				}
				entries = append(entries, &store.MemoryEntry{
					Name:        item.Name,
					Title:       item.Title,
					Description: item.Description,
					Type:        typ,
					Content:     item.Content,
				})
			}
			if len(entries) > 0 {
				return entries, nil
			}
		}
	}

	return m.fallback.Extract(ctx, transcript, existingManifest)
}

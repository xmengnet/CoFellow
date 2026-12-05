package extraction

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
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
Analyze the recent conversation transcript and extract only durable facts that will still be useful in future conversations.

Types:
- "user": who the user is — role, expertise, preferences.
- "feedback": guidance the user gave about how to work, both corrections and confirmed approaches. Include why.
- "project": ongoing work, goals, or constraints that are NOT derivable from the code or git history. Convert relative dates to absolute dates.
- "reference": pointers to external resources (URLs, dashboards, tickets).

Do NOT save:
- Code structure, architecture, file paths, line numbers, or code snippets — these are derivable by reading the repo and go stale immediately.
- Git history, recent changes, or who-changed-what — git log/blame are authoritative.
- Debugging recipes or fix details that live in the code or commit message.
- Anything already documented in AGENTS.md.
- Ephemeral task status, in-progress work, or facts that only matter in this conversation.

Only reuse an existing memory name when the new fact clearly and fully replaces that memory; otherwise use a new specific slug. Never create a duplicate of an existing description.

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

package dream

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
)

// ModelDreamClient 用大模型执行记忆库的合并与淘汰。
//
// 为什么需要它：dream.MemoryConsolidator 早已实现（含跨进程文件锁），但
// 一直没有 DreamClient 的实现，等于整条整合链路是死的。索引超过注入上限
// 时唯一的收敛手段就是合并条目 —— 注入侧只能压缩描述，压到极限后仍超限
// 就只能丢指针，而丢掉的那部分模型完全看不见。
type ModelDreamClient struct {
	model loop.ModelClient
}

// NewModelDreamClient 创建基于 LLM 的整合器。
//
// 模型降到辅助调用口径（最低思考档 + 输出上限）：整理是后台维护任务，
// 复用主对话的 max 思考档会让每批调用都拖到超时——实测 12-08 那次整理
// 8 批里 7 批失败，正是这个原因。
func NewModelDreamClient(model loop.ModelClient) *ModelDreamClient {
	return &ModelDreamClient{model: loop.AuxiliaryModel(model)}
}

// Consolidate 让模型判断哪些条目可以合并、哪些已经过期。
//
// 契约（与 MemoryConsolidator 的调用约定一致）：
//   - mergedEntries：合并后的新条目，由调用方 SaveMemory 落盘；
//   - toDeleteFilenames：被合并进新条目或已失效的旧条目，由调用方删除；
//   - 两者必须自洽：不要既返回某文件名的删除、又把同一内容原样合并回来。
//
// 模型不可用时返回错误而不是「空结果」：空结果会让 Consolidator 认为
// 「已经整理好了」，掩盖模型故障。
func (c *ModelDreamClient) Consolidate(ctx context.Context, entries []*store.MemoryEntry) ([]*store.MemoryEntry, []string, error) {
	// 单条目没有可合并的对象，先短路：这一步不依赖模型，
	// 也不该因为模型未初始化就报错。
	if len(entries) < 2 {
		return nil, nil, nil
	}
	if c.model == nil {
		return nil, nil, fmt.Errorf("dream: model client is not initialized")
	}

	systemPrompt := `You are a memory curator for an AI coding assistant.
You are given the assistant's memory entries for one project. Your job is to make the memory set smaller and cleaner WITHOUT losing durable facts.

Rules:
- Merge entries that state the same fact, or where one supersedes another. Keep the most specific, most recent version.
- Drop entries that are stale, contradicted, or purely ephemeral task status.
- NEVER drop: user preferences, behavioural corrections (feedback), or active project constraints. If in doubt, keep it.
- Preserve concrete details (paths, versions, dates, names). Do not generalize facts into vague statements.
- Convert relative dates to absolute dates when the original is unambiguous.
- Write in the language of the original entry.

Return strictly a valid JSON object:
{
  "merged": [
    { "name": "kebab-slug", "title": "...", "description": "one-line summary", "type": "user|feedback|project|reference", "content": "markdown body" }
  ],
  "delete": ["filename.md", "..."]
}

Notes:
- "merged" may be empty if nothing needs merging.
- "delete" must list filenames that are fully represented by a merged entry, or are stale.
- An entry that you want to keep unchanged must NOT appear in "delete"; simply omit it from both lists.
- Never invent a new fact that is not present in the input.`

	var sb strings.Builder
	for _, e := range entries {
		// Filename 是删除时唯一的定位依据。从磁盘读出来的条目一定带文件名，
		// 但调用方也可能直接构造（例如测试或未来的来源），此时用 Name 兜底，
		// 否则模型看到的条目没有标识，delete 字段就无从下手。
		filename := e.Filename
		if filename == "" {
			filename = e.Name + ".md"
		}
		sb.WriteString(fmt.Sprintf("### %s\n", filename))
		sb.WriteString(fmt.Sprintf("name: %s\n", e.Name))
		if e.Title != "" {
			sb.WriteString(fmt.Sprintf("title: %s\n", e.Title))
		}
		if e.Description != "" {
			sb.WriteString(fmt.Sprintf("description: %s\n", e.Description))
		}
		sb.WriteString(fmt.Sprintf("type: %s\n", e.Type))
		sb.WriteString(e.Content)
		sb.WriteString("\n\n")
	}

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
				Text:   fmt.Sprintf("Memory entries (%d):\n\n%s", len(entries), sb.String()),
			},
		},
	}

	// 与提炼器/选择器同口径：剥离 TurnSink，避免后台整理的内部输出
	// 泄漏到某个用户可见的轮次气泡里。
	resp, err := c.model.Chat(types.WithoutTurnSink(ctx), messages, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("dream: consolidate call failed: %w", err)
	}
	if resp == nil || strings.TrimSpace(resp.Text) == "" {
		return nil, nil, fmt.Errorf("dream: consolidate returned empty response")
	}

	payload, err := parseDreamResponse(resp.Text)
	if err != nil {
		return nil, nil, err
	}
	return payload.merged, payload.deleted, nil
}

type dreamResponse struct {
	deleted []string
	merged  []*store.MemoryEntry
}

type dreamResponseJSON struct {
	Delete []string `json:"delete"`
	Merged []struct {
		Name        string           `json:"name"`
		Title       string           `json:"title"`
		Description string           `json:"description"`
		Type        store.MemoryType `json:"type"`
		Content     string           `json:"content"`
	} `json:"merged"`
}

// parseDreamResponse 从模型回复里提取 JSON 并做防御性清洗。
//
// 单独拆出来是为了可测：模型会夹带解释文字、给出空 name、或把未改动
// 的文件也列进 delete，这些都不能让它改动用户记忆库。
func parseDreamResponse(text string) (*dreamResponse, error) {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("dream: response contained no JSON object")
	}

	var raw dreamResponseJSON
	if err := json.Unmarshal([]byte(text[start:end+1]), &raw); err != nil {
		return nil, fmt.Errorf("dream: invalid response JSON: %w", err)
	}

	out := &dreamResponse{}

	for _, item := range raw.Merged {
		name := strings.TrimSpace(item.Name)
		content := strings.TrimSpace(item.Content)
		// 没有 name 或正文的条目一律丢弃：写进记忆库只会是空壳，
		// 还会占用索引里宝贵的一行。
		if name == "" || content == "" {
			continue
		}
		typ := item.Type
		if typ == "" {
			typ = store.TypeProject
		}
		out.merged = append(out.merged, &store.MemoryEntry{
			Name:        name,
			Title:       strings.TrimSpace(item.Title),
			Description: strings.TrimSpace(item.Description),
			Type:        typ,
			Content:     content,
		})
	}

	// 只有当确实产出了合并结果时才允许删除：模型可能只返回 delete
	// 而 merged 为空，那等于「只删不合并」，会静默丢数据。
	if len(out.merged) == 0 {
		return out, nil
	}

	mergedNames := make(map[string]bool, len(out.merged))
	for _, m := range out.merged {
		mergedNames[m.Name+".md"] = true
		mergedNames[m.Name] = true
	}

	seen := make(map[string]bool, len(raw.Delete))
	for _, fn := range raw.Delete {
		fn = strings.TrimSpace(fn)
		if fn == "" || seen[fn] {
			continue
		}
		// 不要删掉这一轮自己刚生成的合并结果。
		if mergedNames[fn] || mergedNames[strings.TrimSuffix(fn, ".md")] {
			continue
		}
		seen[fn] = true
		out.deleted = append(out.deleted, fn)
	}
	return out, nil
}

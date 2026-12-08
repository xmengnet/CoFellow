package extraction

import (
	"context"
	"encoding/json"
	"fmt"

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


// Extract 保留旧签名：只返回「新增」条目，供不理解 update 的调用方使用。
//
// 新代码应当走 ExtractActions —— 它带 update/noop，是控制记忆膨胀的关键。
// 保留这个入口是为了不破坏既有测试与降级路径。
func (m *ModelExtractor) Extract(ctx context.Context, transcript string, existingManifest []store.MemoryManifestItem) ([]*store.MemoryEntry, error) {
	res, err := m.ExtractActions(ctx, transcript, existingManifest)
	if err != nil {
		return m.fallback.Extract(ctx, transcript, existingManifest)
	}
	return res.Add, nil
}

// ExtractActions 调用大模型提炼记忆，并返回带动作（add/update/noop）的结果。
func (m *ModelExtractor) ExtractActions(ctx context.Context, transcript string, existingManifest []store.MemoryManifestItem) (*extractionResult, error) {
	if m.model == nil {
		entries, err := m.fallback.Extract(ctx, transcript, existingManifest)
		if err != nil {
			return nil, err
		}
		return &extractionResult{Add: entries}, nil
	}

	manifestBytes, _ := json.Marshal(existingManifest)

	systemPrompt := `You are an expert memory distiller for an AI coding assistant.
Analyze the recent conversation transcript and extract only durable facts that will still be useful in future conversations.

Types:
- "user": who the user is — role, expertise, preferences.
- "feedback": guidance the user gave about how to work, both corrections and confirmed approaches. Include why.
- "project": ongoing work, goals, or constraints that are NOT derivable from the code or git history. Convert relative dates to absolute dates.
- "reference": pointers to external resources (URLs, dashboards, tickets).

## The single most important filter

Ask: "would a new session, six months from now, be WRONG or SLOWER without this?"
If the answer is no, do not save it.

Do NOT save:
- **Progress reports.** "2026-12-01 完成 X", "今天修复了 Y", "本次新增了 Z" — dates and
  done-lists are not knowledge. If the work produced a durable constraint, save the
  CONSTRAINT (what must be true from now on), not the fact that you did it.
- Code structure, architecture, file paths, line numbers, or code snippets — these are derivable by reading the repo and go stale immediately.
- Git history, recent changes, or who-changed-what — git log/blame are authoritative.
- Debugging recipes or fix details that live in the code or commit message.
- Anything already documented in AGENTS.md.
- Ephemeral task status, in-progress work, or facts that only matter in this conversation.
- Anything whose only new value is "we continued working on topic T".

## Prefer durable constraints over events

Good (durable, actionable):
- "索引超限时必须先压缩描述再考虑丢弃指针；丢指针会让模型完全看不见那条记忆。"
- "构建用 go1.27.4-X:nodwarf5；不要写 max32 之类辅助函数。"
- "伙伴记忆按 workspace 哈希分桶，worktree 共用源仓库那一份。"

Bad (event, not knowledge):
- "2026-12-01 完成记忆系统分批改造。"
- "今天和小O讨论了记忆整理，修改了 consolidation 逻辑。"
- "本轮把整理改成分批，测试通过。"

Note how the good ones state a RULE the next session must follow, while the bad ones
report what happened in a past session. When you finish a piece of work, translate it
into the rule it established — or save nothing.

## Decide an ACTION for every candidate

Before writing, compare the candidate against "Existing Memories". Choose exactly one:

- "update" — an existing memory covers the SAME subject. Merge the new detail into it and return the WHOLE rewritten body (old + new), not just the delta. Put the existing entry's name in "target". Keep the same name so the index does not grow.
- "add" — genuinely new subject with no existing counterpart.
- "noop" — already recorded, or not durable enough to be worth a slot.

Rules that matter more than completeness:
- One subject = one memory. Never split a single topic across several entries.
- Do NOT create an entry per session, per date, or per commit. Progress logs ("2026-12-01 完成 X", "本次修复了 Y") are NOT durable facts — fold the resulting *constraint* into the topic memory it belongs to, or skip it.
- If the only new information is "we did more work on topic T", that is "update" on T (or "noop"), never "add".
- Never duplicate an existing description.
- Never merge unrelated subjects just to reduce the count.

Return strictly a valid JSON array. Every object needs "action":
[
  {"action":"add","name":"short-kebab-slug","title":"Concise Title","description":"One-line summary","type":"feedback|user|project|reference","content":"Fact\n\n**Why:** ...\n**How to apply:** ..."},
  {"action":"update","target":"existing-memory-name","title":"Updated Title","description":"Updated one-line summary","type":"project","content":"FULL rewritten body, old facts + new"},
  {"action":"noop"}
]
If nothing new and durable to extract, return [{"action":"noop"}].`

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
		return nil, fmt.Errorf("extraction: model call failed")
	}

	res, parseErr := parseExtractionResult(resp.Text)
	if parseErr != nil {
		return nil, parseErr
	}
	return res, nil
}

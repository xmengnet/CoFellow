package ui

import (
	"strings"
	"time"

	"zcode-go/internal/core/types"
)

// 本文件是「助手消息有序 parts」的唯一真相来源。
//
// 改造前（docs/ui/message-stream-rendering-spec.md §1.2）：一条 assistant 消息只有
// Text / Reasoning / Tools 三个**无序桶**，渲染顺序写死为
// 「推理卡 → 所有工具卡 → 全部正文」。而模型真实输出是
// 思考 → 工具 → 文本 → 工具 → 文本 交错进行的，落进三个桶后先后关系永久丢失，
// 表现为用户截图里那样：一屏工具卡堆在上面，所有文字挤在最后。
//
// 改造后：Parts 按事件到达顺序记录，是顺序的唯一表达；
// Text / Reasoning / Tools 降级为派生缓存，只在 rebuildDerived 里写，
// 这样既有读者（复制按钮、历史回填、快照测试）零改动。

// PartKind 是消息片段的类型。
type PartKind string

const (
	// PartMemoryRecall 是本轮召回的记忆摘要行（仅命中记忆时存在，默认收起）。
	PartMemoryRecall PartKind = "memory_recall"
	// PartReasoning 是一段思考（模型 reasoning_content / thinking）。
	PartReasoning PartKind = "reasoning"
	// PartText 是一段正文（中途旁白或最终答复）。
	PartText PartKind = "text"
	// PartTool 是一次工具调用（含它的执行结果）。
	PartTool PartKind = "tool"
)

// MemoryRecallItem 记录本轮召回的记忆片段及展开态（默认收起）。
type MemoryRecallItem struct {
	Open  bool
	Items []types.RecalledMemoryItem
}

// ReasoningItem 记录一段思考的展示状态与流式生命周期。
// 原版依据：对齐 ToolDisplayItem，将展开状态与流式完成状态下沉到片段自身，
// 避免同轮多段思考共享单条消息的 ReasoningOpen 导致全部联动展开/关闭。
type ReasoningItem struct {
	Open      bool          // 用户是否手动展开本段思考
	Streaming bool          // 本段思考是否仍在流式接收中
	StartedAt time.Time     // 开始时间
	Duration  time.Duration // 耗时（完成时结算）
}

// MessagePart 是助手消息里的一个有序片段。
// Text 只在 reasoning / text 时有意义；Tool 只在 tool 时非 nil；Reasoning 只在 reasoning 时非 nil。
type MessagePart struct {
	Kind         PartKind
	Text         string
	Tool         *ToolDisplayItem
	Reasoning    *ReasoningItem
	MemoryRecall *MemoryRecallItem
}

// rebuildDerived 把 Parts 投影回 Text / Reasoning / Tools。
//
// 这是唯一允许写这三个字段的地方（不变式见 spec §4）：
// 其它任何地方只能改 Parts，再调用本函数。
func rebuildDerived(m *ChatMessageItem) {
	if m == nil {
		return
	}
	var textParts []string
	var reasoning strings.Builder
	tools := make([]*ToolDisplayItem, 0, len(m.Parts))
	for _, p := range m.Parts {
		switch p.Kind {
		case PartReasoning:
			reasoning.WriteString(p.Text)
		case PartText:
			if strings.TrimSpace(p.Text) != "" {
				textParts = append(textParts, p.Text)
			}
		case PartTool:
			if p.Tool != nil {
				tools = append(tools, p.Tool)
			}
		}
	}
	m.Text = strings.Join(textParts, "\n\n")
	m.Reasoning = reasoning.String()
	m.Tools = tools
}

// finishStreamingReasoning 把所有仍标记为 Streaming 的思考片段置为完成，并记录耗时。
// 原因：模型一旦开始吐正文、执行工具或开启新一段思考，前序思考必定已经结束，
// 不能因为整轮交互未结束（m.Done == false）而让前序思考一直显示「正在思考」与扫光动画。
func finishStreamingReasoning(m *ChatMessageItem) {
	if m == nil {
		return
	}
	now := time.Now()
	for i := range m.Parts {
		if m.Parts[i].Kind == PartReasoning && m.Parts[i].Reasoning != nil && m.Parts[i].Reasoning.Streaming {
			m.Parts[i].Reasoning.Streaming = false
			if !m.Parts[i].Reasoning.StartedAt.IsZero() && m.Parts[i].Reasoning.Duration == 0 {
				m.Parts[i].Reasoning.Duration = now.Sub(m.Parts[i].Reasoning.StartedAt)
			}
		}
	}
}

// appendMemoryRecall 记录本轮召回的记忆列表，不写入 Text/Reasoning/Tools。
func appendMemoryRecall(m *ChatMessageItem, items []types.RecalledMemoryItem) {
	if m == nil || len(items) == 0 {
		return
	}
	copied := append([]types.RecalledMemoryItem(nil), items...)
	m.Parts = append(m.Parts, MessagePart{
		Kind: PartMemoryRecall,
		MemoryRecall: &MemoryRecallItem{
			Open:  false,
			Items: copied,
		},
	})
}

// appendReasoning 把增量并进末尾的 reasoning part；末尾不是同类则新建。
// 「末尾同类才追加」正是把 思考→文本→工具 的切换点固化成 part 边界的规则。
func appendReasoning(m *ChatMessageItem, chunk string) {
	if m == nil || chunk == "" {
		return
	}
	if n := len(m.Parts); n > 0 && m.Parts[n-1].Kind == PartReasoning {
		m.Parts[n-1].Text += chunk
		if m.Parts[n-1].Reasoning == nil {
			m.Parts[n-1].Reasoning = &ReasoningItem{Streaming: true, StartedAt: time.Now()}
		} else {
			m.Parts[n-1].Reasoning.Streaming = true
		}
		return
	}
	// 新开一段思考前，先将此前可能存在的思考片段标记为非流式状态。
	finishStreamingReasoning(m)
	r := &ReasoningItem{
		Open:      false,
		Streaming: true,
		StartedAt: time.Now(),
	}
	m.Parts = append(m.Parts, MessagePart{Kind: PartReasoning, Text: chunk, Reasoning: r})
}

// appendText 把增量并进末尾的 text part；末尾不是同类则新建。
// 工具执行之后的旁白因此独立成段，不会再被拼回开头那一段。
func appendText(m *ChatMessageItem, chunk string) {
	if m == nil || chunk == "" {
		return
	}
	// 开始输出正文，前序所有思考片段必定已经结束流式阶段。
	finishStreamingReasoning(m)
	if n := len(m.Parts); n > 0 && m.Parts[n-1].Kind == PartText {
		m.Parts[n-1].Text += chunk
		return
	}
	m.Parts = append(m.Parts, MessagePart{Kind: PartText, Text: chunk})
}

// upsertToolStart 建立或复用一张 Running 态工具卡。
func upsertToolStart(m *ChatMessageItem, callID, name, input string) {
	if m == nil || callID == "" {
		return
	}
	// 开始执行工具，前序所有思考片段必定已经结束流式阶段。
	finishStreamingReasoning(m)
	if part := findToolPart(m, callID); part != nil {
		part.Tool.ToolName = name
		if input != "" {
			part.Tool.Input = input
		}
		part.Tool.State = types.ToolStateRunning
		return
	}
	tool := &ToolDisplayItem{
		ToolCallID: callID,
		ToolName:   name,
		Input:      input,
		State:      types.ToolStateRunning,
	}
	m.Parts = append(m.Parts, MessagePart{Kind: PartTool, Tool: tool})
}

// upsertToolEnd 原地结算工具卡状态与输出；start 没送到时补建一张（中断兜底）。
func upsertToolEnd(m *ChatMessageItem, callID, name, output string, failed bool) {
	if m == nil || callID == "" {
		return
	}
	state := types.ToolStateCompleted
	if failed {
		state = types.ToolStateError
	}
	part := findToolPart(m, callID)
	if part == nil {
		// 极少数情况下 start 事件没送到（例如轮次刚开始就被取消），
		// 这里补建一张卡，保证结果不丢。
		part = &MessagePart{Kind: PartTool, Tool: &ToolDisplayItem{ToolCallID: callID}}
		m.Parts = append(m.Parts, *part)
		// 重新取指针：append 之后切片的元素地址可能已变化。
		part = findToolPart(m, callID)
		if part == nil {
			return
		}
	}
	if name != "" {
		part.Tool.ToolName = name
	}
	part.Tool.Output = output
	part.Tool.State = state
}

// findToolPart 按 ToolCallID 找到 tool part。
func findToolPart(m *ChatMessageItem, callID string) *MessagePart {
	if m == nil {
		return nil
	}
	for i := range m.Parts {
		if m.Parts[i].Kind != PartTool || m.Parts[i].Tool == nil {
			continue
		}
		if m.Parts[i].Tool.ToolCallID == callID {
			return &m.Parts[i]
		}
	}
	return nil
}

// lastTextPartIndex 返回最后一个 text part 的下标；没有时返回 -1。
// 折叠边界由它决定（spec §3.3）：之前进折叠区，它本身常驻，之后跟随。
func lastTextPartIndex(m *ChatMessageItem) int {
	if m == nil {
		return -1
	}
	for i := len(m.Parts) - 1; i >= 0; i-- {
		if m.Parts[i].Kind == PartText {
			return i
		}
	}
	return -1
}

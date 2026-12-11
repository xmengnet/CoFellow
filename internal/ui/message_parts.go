package ui

import (
	"liyp.cc/cofellow/internal/chat/model"
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件是 internal/chat/model 在外壳里的适配层。
//
// 片段本身的类型、推导规则（含「末尾同类才追加」的边界判定）都搬到了
// internal/chat/model——那是原生客户端也要用的部分。这里只剩两件事：
//
//  1. 类型别名，让外壳里 100 个文件继续写 MessagePart / PartText 而不必改；
//  2. ChatMessageItem 对 model.Parts 的实现（片段存在外壳状态上）。
//
// 历史背景见 internal/chat/model 的包注释与
// docs/ui/message-stream-rendering-spec.md §1.2。

// 片段与工具卡的类型别名。原生客户端直接用 chat/model 里的原名；
// 外壳内部保留短名，避免 44k 行的既有代码为了一个包前缀全量重排。
type (
	PartKind         = model.PartKind
	MessagePart      = model.MessagePart
	ReasoningItem    = model.ReasoningItem
	MemoryRecallItem = model.MemoryRecallItem
	ToolDisplayItem  = model.ToolDisplayItem
	SubagentProgress = model.SubagentProgress
	TurnFileChange   = model.TurnFileChange
)

const (
	PartMemoryRecall = model.PartMemoryRecall
	PartReasoning    = model.PartReasoning
	PartText         = model.PartText
	PartTool         = model.PartTool
)

// PartsList 实现 model.Parts。
func (m *ChatMessageItem) PartsList() []MessagePart { return m.Parts }

// SetPartsList 实现 model.Parts。
func (m *ChatMessageItem) SetPartsList(p []MessagePart) { m.Parts = p }

// SetDerived 实现 model.Parts：只写派生缓存，不改片段。
func (m *ChatMessageItem) SetDerived(text, reasoning string, tools []*ToolDisplayItem) {
	m.Text = text
	m.Reasoning = reasoning
	m.Tools = tools
}

// 以下函数保留原签名，内部转调 model：调用点（103 处）一行不改。

// rebuildDerived 把 Parts 投影回 Text / Reasoning / Tools。
func rebuildDerived(m *ChatMessageItem) { model.RebuildDerived(m) }

// finishStreamingReasoning 把所有仍在流式的思考片段置为完成并记录耗时。
func finishStreamingReasoning(m *ChatMessageItem) { model.FinishStreamingReasoning(m) }

// appendMemoryRecall 记录本轮召回的记忆列表。
func appendMemoryRecall(m *ChatMessageItem, items []types.RecalledMemoryItem) {
	model.AppendMemoryRecall(m, items)
}

// appendReasoning 把增量并进末尾的 reasoning part；末尾不是同类则新建。
func appendReasoning(m *ChatMessageItem, chunk string) { model.AppendReasoning(m, chunk) }

// appendReasoningDelta 把思考增量写进 Parts，并以增量方式维护派生 Reasoning。
// 主对话与辅助对话共用，避免两边对「多段思考」的派生口径分叉。
func appendReasoningDelta(m *ChatMessageItem, chunk string) {
	if m == nil || chunk == "" {
		return
	}
	appendReasoning(m, chunk)
	if text, ok := onlyReasoningPartText(m); ok {
		m.Reasoning = text
	} else {
		m.Reasoning += chunk
	}
}

// appendText 把增量并进末尾的 text part；末尾不是同类则新建。
func appendText(m *ChatMessageItem, chunk string) { model.AppendText(m, chunk) }

// appendTextDelta 把正文增量写进 Parts，并以增量方式维护派生 Text。
// 必须看追加**之前**的末尾：appendText 之后末尾永远是 text part。
// 末尾已是正文 → 这次增量接在同一段里，直接拼（避免逐 token 重算整段）；
// 否则是新段落（前面刚跑过工具）→ 走 rebuildDerived，用空行与上一段分开。
func appendTextDelta(m *ChatMessageItem, chunk string) {
	if m == nil || chunk == "" {
		return
	}
	continues := len(m.Parts) > 0 && m.Parts[len(m.Parts)-1].Kind == PartText
	appendText(m, chunk)
	if continues {
		// 只有一段正文时 m.Text 与 part.Text 相等，直接取引用即可；
		// 多段（工具之后）才需要 +=。
		if text, ok := onlyTextPartText(m); ok {
			m.Text = text
		} else {
			m.Text += chunk
		}
	} else {
		rebuildDerived(m)
	}
}

// discardTurnTail 丢弃本步尚未提交的流式尾巴（断流恢复前调用）。
// 语义见 model.DiscardTail：按内核给出的字符数倒着摘。
func discardTurnTail(m *ChatMessageItem, textChars, reasoningChars int) {
	model.DiscardTail(m, textChars, reasoningChars)
}

// onlyTextPartText 返回当且仅当消息只有一段正文时的该段文本。
//
// 流式正文的派生字段 m.Text 与 part.Text 在「只有一段正文」时完全相等，
// 可以直接赋引用而不是 m.Text += chunk 再复制一遍整段。工具调用把正文
// 切成多段后不再成立，调用方回退到 += / rebuildDerived。
func onlyTextPartText(m *ChatMessageItem) (string, bool) {
	if m == nil {
		return "", false
	}
	text, found := "", false
	for i := range m.Parts {
		if m.Parts[i].Kind != PartText {
			continue
		}
		if found {
			return "", false
		}
		text, found = m.Parts[i].Text, true
	}
	return text, found
}

// onlyReasoningPartText 返回当且仅当消息只有一段思考时的该段文本。
func onlyReasoningPartText(m *ChatMessageItem) (string, bool) {
	if m == nil {
		return "", false
	}
	text, found := "", false
	for i := range m.Parts {
		if m.Parts[i].Kind != PartReasoning {
			continue
		}
		if found {
			return "", false
		}
		text, found = m.Parts[i].Text, true
	}
	return text, found
}

// upsertToolStart 建立或复用一张 Running 态工具卡。
func upsertToolStart(m *ChatMessageItem, callID, name, input string) {
	model.UpsertToolStart(m, callID, name, input)
}

// upsertProviderToolPart 合并服务端内置工具（联网搜索/开页/出图）的开始与
// 结算事件：两次事件各带一半字段，必须落在同一张卡上；新建的卡按
// 「服务端调用排在正文之前」插位，与历史重建同源。
func upsertProviderToolPart(m *ChatMessageItem, callID, name, input, output string, done bool) {
	if m == nil || callID == "" {
		return
	}
	state := types.ToolStateRunning
	if done {
		state = types.ToolStateCompleted
	}
	if part := findToolPart(m, callID); part != nil && part.Tool != nil {
		// 第二次事件（call_completed）只补齐字段，不重建卡片：
		// 调用 ID 相同就是同一次调用，重复建卡会让同一轮出现两张。
		if name != "" {
			part.Tool.ToolName = name
		}
		if input != "" {
			part.Tool.Input = input
		}
		if output != "" {
			part.Tool.Output = output
		}
		part.Tool.State = state
	} else {
		providerExecuted := true
		insertToolPartByKind(m, MessagePart{
			Kind: PartTool,
			Tool: &ToolDisplayItem{
				ToolCallID: callID,
				ToolName:   name,
				Input:      input,
				Output:     output,
				State:      state,
			},
		}, types.ModelToolCall{ID: callID, Name: name, ProviderExecuted: &providerExecuted})
	}
	rebuildDerived(m)
}

// upsertToolEnd 原地结算工具卡状态与输出；start 没送到时补建一张。
func upsertToolEnd(m *ChatMessageItem, callID, name, output string, failed bool) {
	model.UpsertToolEnd(m, callID, name, output, failed)
}

// setToolArtifacts 给工具卡补产物元数据（截图/文件）。
func setToolArtifacts(m *ChatMessageItem, callID string, artifacts []types.ToolArtifact) {
	model.SetToolArtifacts(m, callID, artifacts)
}

// findToolPart 按 ToolCallID 找到 tool part。
func findToolPart(m *ChatMessageItem, callID string) *MessagePart {
	if m == nil {
		return nil
	}
	if i := model.FindTool(m.Parts, callID); i >= 0 {
		return &m.Parts[i]
	}
	return nil
}

// lastTextPartIndex 返回最后一个 text part 的下标；没有时返回 -1。
func lastTextPartIndex(m *ChatMessageItem) int {
	if m == nil {
		return -1
	}
	return model.LastTextPartIndex(m.Parts)
}

// attachCitationsToTailText 把引用角标挂到末尾那段正文上。
//
// 只认末尾的正文段：调用时机是「刚把这条 assistant 的正文追加进来」，
// 或者「该步的 citations 事件刚到达」——两种情况下目标都是同一段。
// 末尾不是正文（该步只有工具调用）时直接丢弃：没有正文可标注。
func attachCitationsToTailText(m *ChatMessageItem, citations []types.Citation) {
	if m == nil || len(citations) == 0 || len(m.Parts) == 0 {
		return
	}
	last := &m.Parts[len(m.Parts)-1]
	if last.Kind != PartText {
		return
	}
	// 复制一份：事件里的切片由内核复用，直接挂引用会让 UI 状态随内核变化。
	last.Citations = append([]types.Citation(nil), citations...)
}

// insertToolPartByKind 按片段类别把工具卡插到正确位置，而不是一律追加到末尾。
//
// 位置规则与 hydrateMessages / syncTurnPartsFromHistory 同源：
//   - Provider 端已执行的调用（服务端联网）属于「检索」，排在正文之前；
//   - 客户端工具调用属于「取结果」，排在正文之后。
//
// 为什么必须插位而不是 append：实时事件偶尔会漏收（切会话、重连、子代理），
// 轮末定稿时才发现缺卡。一律追加会让服务端调用落到整段回答之后，而用户
// 切走会话再切回（走历史重建）看到的又是正确顺序——同一个历史出现两种排法。
func insertToolPartByKind(m *ChatMessageItem, part MessagePart, call types.ModelToolCall) {
	if m == nil {
		return
	}
	if !isProviderExecutedCall(call) {
		m.Parts = append(m.Parts, part)
		return
	}
	// 服务端调用：插在第一个正文片段之前；还没有正文时追加到末尾。
	at := len(m.Parts)
	for i := range m.Parts {
		if m.Parts[i].Kind == PartText {
			at = i
			break
		}
	}
	m.Parts = append(m.Parts, MessagePart{})
	copy(m.Parts[at+1:], m.Parts[at:])
	m.Parts[at] = part
}

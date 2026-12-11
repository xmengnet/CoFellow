package ui

import (
	"strings"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件把「子智能体目录」从持久化子会话元数据重建，并把它回填到四张 Agent 工具卡。
//
// 对齐原版 ZCode 的口径（subagent-session-query.ts 的 projectSessionSubagents +
// product-projection 的 findToolRow）：子智能体状态属于**持久事实**，不依赖进程内
// 事件。改造前 CoFellow 的子代理进度只活在内存（ApplySubagentEvent 写入的派生状态），
// 于是：
//   - 切会话再回来，Agent 卡退回「launched in background → Success」，看不出它到底
//     成功还是失败，也没有结果摘要；
//   - 活跃胶囊只统计 running，子代理一结束整枚胶囊消失，用户点不进去看具体。
//
// 现在冷加载时用 Service.ListSubagents（持久化的 running + ended 列表）回填卡片的
// 终态与摘要；胶囊据此保留「本轮刚结束」的子智能体，直到下一次真实发送。

// refreshSubagentDirectoryLocked 重建当前会话的子智能体目录，并把终态/摘要回填到
// 已有的 Agent 工具卡。调用方需持有 app.mu。
//
// 只在切会话、轮次收尾这类边界调用：ListSubagents 是一次子会话元数据查询，不应在
// 渲染每帧里跑。读盘失败时保留旧缓存，避免界面抖动。
func (app *ChatApp) refreshSubagentDirectoryLocked() {
	if app.Service == nil || app.CurrentSession == nil {
		app.subagentDir = nil
		app.subagentDirSess = ""
		return
	}
	sid := app.CurrentSession.ID
	items, err := app.Service.ListSubagents(sid)
	if err != nil {
		return
	}
	app.subagentDir = items
	app.subagentDirSess = sid
	app.applySubagentDirectoryLocked(items)
}

// applySubagentDirectoryLocked 把目录条目的终态/摘要回填到匹配的 Agent 卡。
//
// 匹配键是父工具调用 ID（目录条目的 ParentToolCallID），这与卡片 ToolCallID
// 同源。只补齐身份与终态字段，保留运行期由事件写入的步数/最近工具/活动片段。
// 调用方需持有 app.mu。
func (app *ChatApp) applySubagentDirectoryLocked(items []agentservice.SubagentSummary) {
	if len(items) == 0 {
		return
	}
	byCall := make(map[string]agentservice.SubagentSummary, len(items))
	for _, it := range items {
		if it.ParentToolCallID != "" {
			byCall[it.ParentToolCallID] = it
		}
	}
	if len(byCall) == 0 {
		return
	}
	for _, msg := range app.Messages {
		if msg == nil {
			continue
		}
		for _, item := range msg.Tools {
			if item == nil || !strings.EqualFold(item.ToolName, "Agent") {
				continue
			}
			summary, ok := byCall[item.ToolCallID]
			if !ok {
				continue
			}
			mergeSubagentSummary(item, summary)
		}
	}
}

// mergeSubagentSummary 用一条持久化目录条目补齐/校正卡片进度。
//
// 终态字段（status / summary）以目录为准——目录也叠加了实例表实时态，比可能丢失的
// 事件更可靠；步数/最近工具/活动片段不touch，避免把运行中的实时视图清空。
func mergeSubagentSummary(item *ToolDisplayItem, summary agentservice.SubagentSummary) {
	if item == nil {
		return
	}
	if item.Subagent == nil {
		item.Subagent = &SubagentProgress{}
	}
	p := item.Subagent
	if p.AgentID == "" {
		p.AgentID = summary.AgentID
	}
	if summary.SubagentType != "" {
		p.Type = summary.SubagentType
	}
	if p.Description == "" {
		p.Description = summary.Title
	}
	if summary.Status != "" {
		p.Status = summary.Status
	}
	if summary.Summary != "" && p.Summary == "" {
		p.Summary = subagentSummaryLine(summary.Summary)
	}
}

// subagentCapsuleEndedLocked 返回「本轮已结束、仍应在活跃胶囊里保留」的子智能体卡。
//
// 作用域限定在最近一条真实用户消息之后（当前轮），而不是整份历史：胶囊是紧凑入口，
// 只保留本轮刚落地、用户此刻想看的结果；更早的子代理仍在对话里的 Agent 卡上可点开，
// 不会丢。下一次真实发送后，旧结果自动退出胶囊（原版「保留到下次发送边界」口径）。
//
// 只保留**后台**子代理：它们异步结算、结果依靠完成通知回投，是「胶囊消失就看不到」
// 的主角；前台子代理在父轮内同步返回，结果本来就内联在 Agent 卡上，不需要胶囊再留一份。
//
// 调用方需持有 app.mu。
func (app *ChatApp) subagentCapsuleEndedLocked() []*ToolDisplayItem {
	var out []*ToolDisplayItem
	for i := len(app.Messages) - 1; i >= 0; i-- {
		msg := app.Messages[i]
		if msg == nil {
			continue
		}
		if msg.Role == types.RoleUser {
			break // 走到本轮起点（最近一次真实提问）
		}
		for j := len(msg.Tools) - 1; j >= 0; j-- {
			item := msg.Tools[j]
			if item == nil || item.Subagent == nil {
				continue
			}
			if !isBackgroundSubagentCard(item) {
				continue
			}
			if isTerminalSubagentStatus(item.Subagent.Status) {
				out = append(out, item)
			}
		}
	}
	return out
}

// isBackgroundSubagentCard 报告这张 Agent 卡是否是「后台启动」形态。
//
// 前台子代理的父级工具输出是 `[Subagent hand-back] …` 或 `=== Subagent … Report ===`；
// 后台启动只有一句 `… launched in background` 回执，真正的结果靠完成通知回投。
func isBackgroundSubagentCard(item *ToolDisplayItem) bool {
	return item != nil && strings.Contains(item.Output, "launched in background")
}

// isTerminalSubagentStatus 报告状态是否为「已结束」三态（completed / failed / killed）。
// pending 与 running 都不算，它们仍在途。
func isTerminalSubagentStatus(status string) bool {
	switch subagent.SubagentStatus(status) {
	case subagent.StatusCompleted, subagent.StatusFailed, subagent.StatusKilled:
		return true
	}
	return false
}

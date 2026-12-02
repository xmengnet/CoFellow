package ui

import (
	"fmt"
	"strings"
	"time"

	"zcode-go/internal/core/types"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件承载子智能体的「右侧面板详情」视图（parity spec §10.4）。
//
// 为什么单独开一种 Tab：工具卡的展开体只有 320px 高，长报告要滚来滚去；
// 侧栏能给全高视图，同时保留状态/步数/最近工具这些运行期信息。
// 不复用 Terminal Tab——终端渲染器会按 `$` 前缀与 error 关键字给行文本着色，
// 子代理报告天然含这些词，会被误判成命令输出。

// sidePaneSubagentTabID 是每个实例固定的 Tab ID：同一子代理重复打开只聚焦。
func sidePaneSubagentTabID(agentID string) string {
	return "subagent:" + agentID
}

// loadSubagentChildSession 反查子智能体对应的只读子会话 ID。
//
// 两条来源，顺序不能反：
//  1. 工具卡上已有运行时进度（本次会话派发的）——AgentID 直接可用；
//  2. 历史回填的卡（重新打开旧会话）——从工具输出里的
//     "=== Subagent [agent_xxx] Report ===" 解析，或按父会话 + 工具调用 ID 反查。
//
// 返回空串表示这次执行没有落盘（旧数据或落盘失败），调用方退回摘要视图。
func (app *ChatApp) loadSubagentChildSession(agentID, toolCallID string) string {
	app.mu.Lock()
	svc := app.Service
	parentID := ""
	if app.CurrentSession != nil {
		parentID = app.CurrentSession.ID
	}
	app.mu.Unlock()
	if svc == nil || parentID == "" {
		return ""
	}

	items, err := svc.ListSubagents(parentID)
	if err != nil {
		return ""
	}
	for _, item := range items {
		if agentID != "" && item.AgentID == agentID {
			return item.ChildSessionID
		}
	}
	// AgentID 在历史卡上可能缺失：用工具调用 ID 反查（它由内核在派生时写入）。
	if toolCallID != "" {
		for _, item := range items {
			if item.ParentToolCallID == toolCallID {
				return item.ChildSessionID
			}
		}
	}
	return ""
}

// hydrateSubagentTab 按子会话历史填充 tab 的消息列表。
//
// 与主对话共用 hydrateMessages：同一份 transcript 在侧栏与主会话里必须
// 呈现相同的轮次切分，否则用户会看到「同一个助手回复在两个地方长得不一样」。
func (app *ChatApp) hydrateSubagentTab(data *SubagentTabData, history []types.ModelMessage) {
	if data == nil {
		return
	}
	data.Messages = hydrateMessages(history, hydrateOptions{
		nextMsgID: func() int {
			data.nextMsgID++
			return data.nextMsgID
		},
	})
}

// OpenSubagentTab 打开或聚焦子智能体详情（从工具卡的「展开到右侧面板」进入）。
// 数据来自卡片上已有的进度与报告，不阻塞地读 Runtime 实例表。
func (app *ChatApp) OpenSubagentTab(tool *ToolDisplayItem) {
	if tool == nil {
		return
	}
	agentID := ""
	if tool.Subagent != nil {
		agentID = tool.Subagent.AgentID
	}
	if agentID == "" {
		// 历史回填的卡没有运行时进度：用调用 ID 当标签，避免和别的卡混在一起。
		agentID = tool.ToolCallID
	}

	title := "子代理"
	if tool.Subagent != nil && tool.Subagent.Description != "" {
		title = tool.Subagent.Description
	} else if _, description := parseAgentInput(tool.Input); description != "" {
		title = description
	}

	toolType, _ := parseAgentInput(tool.Input)
	if tool.Subagent != nil && tool.Subagent.Type != "" {
		toolType = tool.Subagent.Type
	}
	prompt := parseJSONField(tool.Input, "prompt")

	status, _ := subagentPresentation(tool, tool.Subagent)
	data := &SubagentTabData{
		AgentID:      agentID,
		SubagentType: toolType,
		Description:  title,
		Status:       status,
		Prompt:       prompt,
		Report:       subagentReport(tool.Output),
	}
	if tool.Subagent != nil {
		data.Steps = tool.Subagent.Step
		if tool.Subagent.RecentTool != "" {
			data.RecentTools = []string{tool.Subagent.RecentTool}
		}
		if len(tool.Subagent.Activity) > 0 {
			data.RecentText = strings.Join(tool.Subagent.Activity, "")
		}
	}

	// 反查只读子会话并按它的历史填充消息：这是「像对话一样看输出」的主体。
	// 查不到（旧数据 / 落盘失败 / 非子会话环境）时保持空，渲染层退回摘要视图。
	if childID := app.loadSubagentChildSession(agentID, tool.ToolCallID); childID != "" {
		data.ChildSessionID = childID
		if history := app.loadSubagentHistory(childID); len(history) > 0 {
			app.hydrateSubagentTab(data, history)
		}
		data.Streaming = status == "Running"
	}

	app.OpenSidePaneTab(&SidePaneTab{
		ID:       sidePaneSubagentTabID(agentID),
		Kind:     SidePaneTabSubagent,
		Title:    title,
		Subtitle: "子智能体",
		Closable: true,
		Data:     data,
	})
}

// loadSubagentHistory 读子会话的完整 transcript（只读）。
//
// 读不到时返回 nil 而不是报错：侧栏会退回摘要视图，用户至少还能看到
// 状态、最近工具与最终报告，不会因为一次读盘失败就永远打不开。
func (app *ChatApp) loadSubagentHistory(childSessionID string) []types.ModelMessage {
	app.mu.Lock()
	store := app.SessionStore
	app.mu.Unlock()
	if store == nil || childSessionID == "" {
		return nil
	}
	sess, err := store.LoadSession(childSessionID)
	if err != nil || sess == nil {
		return nil
	}
	return sess.Messages
}

// renderSubagentView 子智能体详情。
//
// 主路径：把子会话的完整对话按主对话的渲染规则画出来（Markdown 正文、
// 折叠思考、工具卡、用户气泡）——这就是「侧栏看到跟对话一样的输出」。
// 兜底路径：没有子会话（旧数据 / 落盘失败）时退回摘要块，至少能看到
// 任务、最近工具与最终报告。
func (app *ChatApp) renderSubagentView(c *ui.Context, tab *SidePaneTab) {
	tk := theme.TokensOf(c)
	data, _ := tab.Data.(*SubagentTabData)
	if data == nil {
		data = &SubagentTabData{}
	}

	ui.Column(c).Fill().Children(func() {
		app.renderSubagentHeader(c, tk, data)

		if len(data.Messages) > 0 {
			app.renderSubagentConversation(c, tab, data)
			return
		}
		app.renderSubagentFallback(c, tk, data)
	})
}

// renderSubagentHeader 顶部状态条：类型 + 描述 + 步数 + 状态徽标。
func (app *ChatApp) renderSubagentHeader(c *ui.Context, tk *theme.Tokens, data *SubagentTabData) {
	ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(8).
		Padding(12, 16).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
		Children(func() {
			icon := lucide.Bot()
			spinning := false
			if data.Status == "Running" {
				icon = lucide.LoaderCircle()
				spinning = true
			}
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: spinning}).TextColor(tk.TextSecondary)
			if label := subagentTypeLabel(data.SubagentType); label != "" {
				// 与消息流里的子代理卡保持一致用 Gray：类型不是运行状态，
				// 用 Processing 蓝会和 Running 徽标撞语义（同一屏上两种蓝）。
				display.Tag(c, label, display.TagProps{Size: theme.Small, Color: display.TagGray})
			}
			display.Text(c, data.Description, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			ui.Spacer(c)
			if data.Status == "Running" && data.Steps > 0 {
				display.Text(c, fmt.Sprintf("第 %d 步", data.Steps), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			}
			display.Tag(c, data.Status, display.TagProps{
				Size: theme.Small, Color: subagentStatusTagColor(data.Status),
			})
		})
}

// renderSubagentConversation 渲染子会话的完整对话。
//
// 只读：不渲染操作栏（复制/编辑/重试/删除）——子智能体的记录是证据，
// 不是可以再编辑的对话；隐藏它们同时避免了「点了没反应」的困惑。
func (app *ChatApp) renderSubagentConversation(c *ui.Context, tab *SidePaneTab, data *SubagentTabData) {
	layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
		// 宽度取侧栏可用宽度的固定上限：主对话按窗口宽度排，这里按面板宽度排，
		// 否则长行会被压得过窄或溢出（ScrollArea 不裁剪子元素宽度）。
		contentWidth := conversationColumnWidth(c, 0, 0)
		if contentWidth <= 0 || contentWidth > 720 {
			contentWidth = 720
		}
		ui.Column(c).FillWidth().Padding(14, 16).Gap(14).Children(func() {
			if data.ChildSessionID != "" {
				c.Key("subagent-conv:" + tab.ID)
			}
			for i, m := range data.Messages {
				if m == nil {
					continue
				}
				isFirst := i == 0 || data.Messages[i-1].Role != types.RoleAssistant
				isLast := i == len(data.Messages)-1 || data.Messages[i+1].Role != types.RoleAssistant
				app.renderConversationRow(c, m, contentWidth, isFirst, isLast)
			}
			if data.Streaming {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.LoaderCircle(), display.IconProps{Size: 12, Spin: true}).
						TextColor(theme.TokensOf(c).TextSecondary)
					display.Text(c, "子智能体运行中…", display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				})
			}
		})
	}).Fill()
}

// renderSubagentFallback 在没有子会话时展示摘要块。
//
// 保留它而不是「查不到就空白」：旧数据与落盘失败都会走到这里，
// 用户至少要知道这次子智能体做了什么、结论是什么。
func (app *ChatApp) renderSubagentFallback(c *ui.Context, tk *theme.Tokens, data *SubagentTabData) {
	layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
		// 与消息流里的展开体同构：圆角浅底 + 细边框的分组框，
		// 让「同一份内容」在卡片和侧栏里看起来是一套设计。
		ui.Column(c).FillWidth().Radius(10).
			Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).
			Padding(14, 16).Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				if data.AgentID != "" {
					display.Text(c, "实例 ID", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					// 值用主色：ID/任务/报告是面板的主体内容，不该用描述色（浅色主题约 3.4:1）。
					display.Text(c, data.AgentID, display.TextProps{
						FontSize: FontSmall, Code: true,
					})
				}
				if data.Prompt != "" {
					display.Text(c, "任务", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					display.Text(c, truncateInline(data.Prompt, 2000), display.TextProps{
						FontSize: FontSmall,
					})
				}
				if len(data.RecentTools) > 0 && data.RecentTools[0] != "" {
					display.Text(c, fmt.Sprintf("最近工具 · 第 %d 步", data.Steps),
						display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					display.Text(c, data.RecentTools[0], display.TextProps{
						FontSize: FontSmall, Code: true,
					})
				}
				if data.Report != "" {
					display.Text(c, "报告", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					display.Text(c, data.Report, display.TextProps{FontSize: FontBody})
				} else if data.RecentText != "" {
					label := "实时输出"
					if data.Status == "Running" && data.Steps > 0 {
						label = fmt.Sprintf("实时输出 · 第 %d 步", data.Steps)
					}
					display.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					ui.Column(c).FillWidth().Padding(10, 12).Radius(6).
						Background(tk.FillTertiary).Border(1, tk.BorderSecondary).Children(func() {
						display.Text(c, data.RecentText, display.TextProps{
							FontSize: FontSmall,
						})
					})
				}
				if data.Report == "" && data.RecentText == "" && data.Prompt == "" {
					display.Text(c, "暂无内容", display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
				}
			})
		})
	}).Fill().Padding(16, 18)
}

// SubagentTabForSession 返回展示指定子会话的 tab（事件路由用）。
//
// 与辅助对话同一套路由思路：事件按 SessionID 精确定位到 tab，
// 用户切到别的会话时，子智能体的增量仍然写进它自己的那一个。
func (app *ChatApp) SubagentTabForSession(childSessionID string) *SidePaneTab {
	if childSessionID == "" {
		return nil
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	for _, t := range app.SidePaneTabs {
		if t == nil || t.Kind != SidePaneTabSubagent {
			continue
		}
		data, ok := t.Data.(*SubagentTabData)
		if ok && data != nil && data.ChildSessionID == childSessionID {
			return t
		}
	}
	return nil
}

// applySubagentSessionEvent 把子会话事件写进对应的侧栏 tab。
//
// 语义与主对话一致（正文追加、工具卡起止配对、终态收尾），只是没有操作栏：
// 子智能体的记录是只读证据，不提供编辑/重试。
func (app *ChatApp) applySubagentSessionEvent(tab *SidePaneTab, ev types.TurnEvent) {
	app.dispatchUI(func() {
		data, _ := tab.Data.(*SubagentTabData)
		if data == nil {
			return
		}
		switch ev.Kind {
		case types.EventTurnStarted:
			// 新一轮（首次派发或 SendMessage 续跑）：开一条空 assistant 行，
			// 后续增量与工具卡都挂在它上面，收尾时置 Done。
			data.Streaming = true
			data.nextMsgID++
			data.Messages = append(data.Messages, &ChatMessageItem{
				ID:            data.nextMsgID,
				Role:          types.RoleAssistant,
				Done:          false,
				TurnStartedAt: time.Now(),
			})
		case types.EventText:
			var p types.DeltaPayload
			if err := ev.DecodePayload(&p); err == nil && p.Text != "" {
				if active := activeSubagentAssist(data); active != nil {
					appendText(active, strings.TrimSpace(p.Text))
				}
			}
		case types.EventToolStart:
			var p types.ToolStartPayload
			if err := ev.DecodePayload(&p); err == nil {
				if active := activeSubagentAssist(data); active != nil {
					upsertToolStart(active, p.CallID, p.Name, p.Input)
				}
			}
		case types.EventToolEnd:
			var p types.ToolEndPayload
			if err := ev.DecodePayload(&p); err == nil {
				if active := activeSubagentAssist(data); active != nil {
					upsertToolEnd(active, p.CallID, p.Name, p.Output, p.Err != "")
				}
			}
		case types.EventTurnFinished:
			data.Streaming = false
			if active := activeSubagentAssist(data); active != nil {
				active.Done = true
			}
		}
	})
}

// activeSubagentAssist 返回该 tab 最后一条仍在接收增量的 assistant 消息。
func activeSubagentAssist(data *SubagentTabData) *ChatMessageItem {
	if data == nil {
		return nil
	}
	for i := len(data.Messages) - 1; i >= 0; i-- {
		m := data.Messages[i]
		if m == nil {
			continue
		}
		if m.Role != types.RoleAssistant {
			continue
		}
		if !m.Done {
			return m
		}
		return nil
	}
	return nil
}

// subagentStatusTagColor 状态 → 标签色，与工具卡口径一致。
func subagentStatusTagColor(status string) display.TagColor {
	switch status {
	case "Running":
		return display.TagProcessing
	case "Success":
		return display.TagSuccess
	case "Failed":
		return display.TagError
	default:
		return display.TagWarning
	}
}

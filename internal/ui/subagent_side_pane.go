package ui

import (
	"fmt"
	"strings"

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

	app.OpenSidePaneTab(&SidePaneTab{
		ID:       sidePaneSubagentTabID(agentID),
		Kind:     SidePaneTabSubagent,
		Title:    title,
		Subtitle: "子智能体",
		Closable: true,
		Data:     data,
	})
}

// renderSubagentView 子智能体详情：状态条 + 任务 + 活动 + 报告。
func (app *ChatApp) renderSubagentView(c *ui.Context, tab *SidePaneTab) {
	tk := theme.TokensOf(c)
	data, _ := tab.Data.(*SubagentTabData)
	if data == nil {
		data = &SubagentTabData{}
	}

	ui.Column(c).Fill().Children(func() {
		// 头部：类型 + 状态徽标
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
	})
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

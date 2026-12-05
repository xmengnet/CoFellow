package components

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/plan"
)

// PlanCard 计划模式状态与审批卡片组件 (支持折叠与下方列表审批驳回)
func PlanCard(c *ui.Context, planContent string, status string, prompts []plan.AllowedPrompt, onApprove, onReject func(), expanded *bool) {
	tk := theme.TokensOf(c)
	isExp := true
	if expanded != nil {
		isExp = *expanded
	}

	ui.Column(c).FillWidth().Padding(14, 16).Radius(tk.BorderRadius).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Gap(12).Children(func() {
		// 1. 卡片头部
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.ClipboardList(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			display.Text(c, "实施计划", display.TextProps{FontSize: FontBody, Strong: true})

			var badgeVar BadgeVariant
			switch status {
			case "approved":
				badgeVar = BadgeSuccess
			case "rejected":
				badgeVar = BadgeDanger
			case "pending_review":
				badgeVar = BadgeWarning
			default:
				badgeVar = BadgeInfo
			}
			Badge(c, planStatusLabel(status), badgeVar)

			ui.Spacer(c)

			if planContent != "" {
				toggleLabel := "展开"
				if isExp {
					toggleLabel = "收起"
				}
				if action.Button(c, toggleLabel, action.ButtonProps{
					Variant: action.Text, Size: theme.Small,
				}).Clicked() && expanded != nil {
					*expanded = !*expanded
				}
			}
		})

		// 2. 方案正文与申请的操作权限清单
		if isExp && planContent != "" {
			ui.Column(c).FillWidth().Padding(8, 12).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
				Border(1, tk.BorderSecondary).Children(func() {
				// Markdown 渲染方案正文（与右侧面板 renderPlanView 同款），文本默认可选中复制
				markdown.Markdown(c, planContent, markdown.MarkdownProps{Variant: markdown.Chat}).
					TextColor(tk.TextSecondary)
			})
		}

		if isExp && len(prompts) > 0 {
			ui.Column(c).FillWidth().Padding(8, 12).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
				Border(1, tk.BorderSecondary).Gap(4).Children(func() {
				display.Text(c, "方案预计需要执行的操作权限：", display.TextProps{FontSize: FontCaption, Strong: true}).
					TextColor(tk.TextSecondary)
				for _, p := range prompts {
					pRef := p
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						display.Tag(c, pRef.Tool, display.TagProps{Size: theme.Small})
						display.Text(c, pRef.Prompt, display.TextProps{FontSize: FontCaption, Code: true}).
							TextColor(tk.TextSecondary)
					})
				}
			})
		}

		// 3. 待审批时的操作列表（统一呈现在正文下方的列表，选择即应答）
		if status == "pending_review" {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				planOptions := []struct {
					title string
					desc  string
					fn    func()
				}{
					{
						title: "批准方案",
						desc:  "批准当前实施计划并开始编写代码",
						fn:    onApprove,
					},
					{
						title: "驳回",
						desc:  "驳回当前方案，让 Agent 根据上下文重新规划",
						fn:    onReject,
					},
				}

				for idx, opt := range planOptions {
					optRef := opt
					bg := tk.FillSecondary
					borderColor := tk.BorderSecondary
					row := ui.Row(c).FillWidth().Padding(10, 14).Radius(tk.BorderRadiusSM).
						Background(bg).Border(1, borderColor).AlignItems(ui.Center).Gap(12).
						Cursor(ui.CursorPointer)

					if row.Hovered() {
						row.Background(tk.FillTertiary).Border(1, tk.Border)
					}

					row.Children(func() {
						// 序号
						ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Width(20).Children(func() {
							display.Text(c, fmt.Sprintf("%d.", idx+1), display.TextProps{
								FontSize: FontCaption,
							}).TextColor(tk.TextTertiary)
						})

						// 主标题与副标题描述
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							display.Text(c, optRef.title, display.TextProps{
								FontSize: FontSmall,
								Strong:   true,
							}).TextColor(tk.Text)

							if optRef.desc != "" {
								display.Text(c, optRef.desc, display.TextProps{
									FontSize: FontCaption,
								}).TextColor(tk.TextSecondary)
							}
						})
					})

					if row.Clicked() && optRef.fn != nil {
						optRef.fn()
					}
				}
			})
		}
	})
}

// planStatusLabel 计划状态的中文展示名（组件内不展示后端枚举原文）。
func planStatusLabel(status string) string {
	switch status {
	case "in_plan_mode":
		return "制定中"
	case "pending_review":
		return "待审批"
	case "approved":
		return "已批准"
	case "rejected":
		return "已驳回"
	case "none":
		return "未启用"
	}
	return status
}

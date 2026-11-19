package components

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// PlanCard 计划模式状态与审批卡片组件 (支持折叠与审批驳回)
func PlanCard(c *ui.Context, planContent string, status string, onApprove, onReject func(), expanded *bool) {
	tk := theme.TokensOf(c)
	isExp := true
	if expanded != nil {
		isExp = *expanded
	}

	ui.Column(c).Padding(8, 14).Radius(tk.BorderRadius).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Gap(6).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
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

			if status == "pending_review" {
				if action.Button(c, "批准方案", action.ButtonProps{
					Variant: action.Primary, Size: theme.Small,
				}).Clicked() && onApprove != nil {
					onApprove()
				}
				if action.Button(c, "驳回", action.ButtonProps{Size: theme.Small}).Clicked() && onReject != nil {
					onReject()
				}
			}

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

		// 空方案态由调用方决定是否渲染整张卡片（见 ChatApp.renderChatWorkflow）；
		// 组件这里不再补「正在探索代码…」这类占位文案——它不承载任何用户可见事实。

		if isExp && planContent != "" {
			ui.Column(c).Padding(8, 12).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
				Border(1, tk.BorderSecondary).Children(func() {
				display.Text(c, planContent, display.TextProps{FontSize: FontCaption}).
					TextColor(tk.TextSecondary).Selectable()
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

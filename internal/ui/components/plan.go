package components

import (
	"github.com/egoist/mygo/ui"
)

// PlanCard 计划模式状态与审批卡片组件 (支持折叠与审批驳回)
func PlanCard(c *ui.Context, planContent string, status string, onApprove, onReject func(), expanded *bool) {
	isExp := true
	if expanded != nil {
		isExp = *expanded
	}

	ui.Column(c).Padding(8, 14).Radius(8).Background(ColorSurface).Border(1, ColorBorder).Gap(6).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "📋").FontSize(FontSmall)
			ui.Text(c, "实施计划").Bold().FontSize(FontBody).TextColor(ColorText)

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
				if ui.PrimaryButton(c, "批准方案").FontSize(FontCaption).Clicked() && onApprove != nil {
					onApprove()
				}
				if ui.Button(c, "驳回").FontSize(FontCaption).Clicked() && onReject != nil {
					onReject()
				}
			}

			if planContent != "" {
				toggleLabel := "展开"
				if isExp {
					toggleLabel = "收起"
				}
				if ui.Button(c, toggleLabel).FontSize(FontCaption).Clicked() && expanded != nil {
					*expanded = !*expanded
				}
			}
		})

		// 仅处于计划模式、还没有产出方案时，给一句状态说明，避免出现空卡片。
		if planContent == "" && status == "in_plan_mode" {
			ui.Text(c, "正在探索代码并制定方案…").FontSize(FontCaption).TextColor(ColorTextMuted)
		}

		if isExp && planContent != "" {
			ui.Column(c).Padding(8, 12).Radius(6).Background(ui.RGB(15, 18, 24)).Border(1, ColorBorderSubtle).Children(func() {
				ui.Text(c, planContent).FontSize(FontCaption).TextColor(ColorTextMuted).Selectable()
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

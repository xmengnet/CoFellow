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
	"liyp.cc/cofellow/internal/ui/themeutil"
)

const (
	// planCardBodyMinCap / planCardBodyMaxCap 是展开态正文滚动区的高度上下限。
	// 下限保证矮窗口下也能看到三四行正文，上限避免大屏下卡片吞掉整个会话区。
	planCardBodyMinCap float32 = 100
	planCardBodyMaxCap float32 = 420
	// planCardViewportReserve 是正文以外的固定占位的粗略高度：顶栏 + 输入卡 +
	// 卡片头部 + 两条审批选项 + 间距。只用于给正文让步，不需要精确。
	planCardViewportReserve float32 = 430
)

// PlanCard 计划模式状态与审批卡片组件 (支持折叠与下方列表审批驳回)
func PlanCard(c *ui.Context, planContent string, status string, prompts []plan.AllowedPrompt, onApprove, onReject func(), expanded *bool) {
	tk := themeutil.Of(c)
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

		// 2. 方案正文与申请的操作权限清单：共用**唯一**一个限高滚动区。
		//
		// 计划卡挂在输入框正上方的交互坞里，高度不受约束：正文或权限清单任意一项
		// 变长，都会把「批准 / 驳回」和输入卡顶出窗口（旧实现正文完全不限高，
		// 长方案直接把审批项挤出可视区，而滚轮无处可滚——右侧 renderPlanView 走
		// sidePaneBody 的 ScrollArea，所以那边一直正常）。
		// 只做一层滚动：正文与清单各自限高会出现「滚轮落到哪个框」的歧义，
		// 原版 PermissionDialog 也明确要求选项以上是唯一的滚动区。
		if isExp && (planContent != "" || len(prompts) > 0) {
			ui.Scroll(c).Vertical().MaxHeight(planCardBodyMaxHeight(c)).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(12).Children(func() {
					if planContent != "" {
						ui.Column(c).FillWidth().Padding(8, 12).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
							Border(1, tk.BorderSecondary).Children(func() {
							// Markdown 渲染方案正文（与右侧面板 renderPlanView 同款），文本默认可选中复制
							markdown.Markdown(c, planContent, markdown.MarkdownProps{Variant: markdown.Chat}).
								TextColor(tk.TextSecondary)
						})
					}
					if len(prompts) > 0 {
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
				})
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

// planCardBodyMaxHeight 是展开态方案正文滚动区的限高。
//
// 两个约束同时成立：
//   - 观感上限：窗口高度的 35%，并夹在 100~420 之间——计划的阅读习惯是
//     「扫一眼就能读完」，太高会像一整屏文档；
//   - 物理上限：窗口高度减去正文以外的固定占位（顶栏、卡片头部、权限清单、
//     两条审批选项、输入卡），保证「批准 / 驳回」始终在可视区内——
//     旧实现里正文不设限高，长方案直接把审批项挤出窗口。
func planCardBodyMaxHeight(c *ui.Context) float32 {
	_, winH := c.Size()
	byRatio := winH * 0.35
	byRoom := winH - planCardViewportReserve
	h := min(min(byRatio, byRoom), planCardBodyMaxCap)
	return max(h, planCardBodyMinCap)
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

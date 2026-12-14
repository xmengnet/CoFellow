package components

import (
	"strings"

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
	// 卡片头部 + 批准选项 + 反馈输入行 + 底部按钮与间距。只用于给正文让步，
	// 不需要精确；数值比旧版多留一行反馈输入，避免长方案把提交按钮挤出窗口。
	planCardViewportReserve float32 = 500
)

// PlanCardProps 是计划审批卡的渲染参数。
//
// 对齐原版 ElicitationDialog 的 ExitPlanMode 分支：
//   - 只有一个 Approve 选项，自定义输入行就是“修改意见”通道；
//   - 提交时没有反馈 = 批准；有反馈 = 驳回并携带 reason；
//   - “忽略”/Esc = decline，由内核在工具结果闭合后结束本轮。
type PlanCardProps struct {
	PlanContent string
	Status      string
	Prompts     []plan.AllowedPrompt
	// FeedbackDraft 是反馈输入框的稳定绑定指针（mygo TextInput 跨帧写回）。
	FeedbackDraft *string
	Expanded      *bool
	OnApprove     func()
	OnReject      func(reason string)
	OnDecline     func()
}

// PlanCard 计划审批卡片（只在 status == pending_review 时挂到交互坞）。
func PlanCard(c *ui.Context, p PlanCardProps) {
	tk := themeutil.Of(c)
	isExp := true
	if p.Expanded != nil {
		isExp = *p.Expanded
	}

	submit := func() {
		reason := ""
		if p.FeedbackDraft != nil {
			reason = strings.TrimSpace(*p.FeedbackDraft)
		}
		if reason != "" {
			if p.OnReject != nil {
				p.OnReject(reason)
			}
			return
		}
		if p.OnApprove != nil {
			p.OnApprove()
		}
	}

	card := ui.Column(c).FillWidth().Padding(14, 16).Radius(tk.BorderRadius).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Gap(12)
	// 对齐原版卡片级 Esc：焦点在批准项/输入框/按钮任一位置都能忽略审批。
	// 用元素级 Shortcut（仅焦点在卡片内生效），避免抢走设置页/预览弹窗的 Esc。
	if p.OnDecline != nil && card.Shortcut(0, ui.KeyEscape) {
		p.OnDecline()
	}
	card.Children(func() {
		// 1. 卡片头部
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.ClipboardList(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			display.Text(c, "实施计划", display.TextProps{FontSize: FontBody, Strong: true})

			var badgeVar BadgeVariant
			switch p.Status {
			case "approved":
				badgeVar = BadgeSuccess
			case "rejected":
				badgeVar = BadgeDanger
			case "pending_review":
				badgeVar = BadgeWarning
			default:
				badgeVar = BadgeInfo
			}
			Badge(c, planStatusLabel(p.Status), badgeVar)

			ui.Spacer(c)

			if p.PlanContent != "" {
				toggleLabel := "展开"
				if isExp {
					toggleLabel = "收起"
				}
				if action.Button(c, toggleLabel, action.ButtonProps{
					Variant: action.Text, Size: theme.Small,
				}).Clicked() && p.Expanded != nil {
					*p.Expanded = !*p.Expanded
				}
			}
		})

		// 2. 方案正文与申请的操作权限清单：共用**唯一**一个限高滚动区。
		//
		// 计划卡挂在输入框正上方的交互坞里，高度不受约束：正文或权限清单任意一项
		// 变长，都会把批准项、反馈输入和提交按钮顶出窗口（旧实现正文完全不限高，
		// 长方案直接把审批项挤出可视区，而滚轮无处可滚）。
		// 只做一层滚动：正文与清单各自限高会出现「滚轮落到哪个框」的歧义。
		if isExp && (p.PlanContent != "" || len(p.Prompts) > 0) {
			ui.Scroll(c).Vertical().MaxHeight(planCardBodyMaxHeight(c)).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(12).Children(func() {
					if p.PlanContent != "" {
						ui.Column(c).FillWidth().Padding(8, 12).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
							Border(1, tk.BorderSecondary).Children(func() {
							// Markdown 渲染方案正文（与右侧面板 renderPlanView 同款），文本默认可选中复制
							markdown.Markdown(c, p.PlanContent, markdown.MarkdownProps{Variant: markdown.Chat}).
								TextColor(tk.TextSecondary)
						})
					}
					if len(p.Prompts) > 0 {
						ui.Column(c).FillWidth().Padding(8, 12).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
							Border(1, tk.BorderSecondary).Gap(4).Children(func() {
							display.Text(c, "方案预计需要执行的操作权限：", display.TextProps{FontSize: FontCaption, Strong: true}).
								TextColor(tk.TextSecondary)
							for _, prompt := range p.Prompts {
								pRef := prompt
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

		// 3. 待审批操作：批准 + 反馈输入行 + 忽略/提交。
		//
		// 与原版一致，不再单独画“驳回”按钮：输入非空时提交即驳回并携带 reason；
		// 输入为空时提交即批准；“忽略”是独立的 decline（无反馈、本轮停止）。
		if p.Status == "pending_review" {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				OptionRow(c, OptionRowProps{
					Index:       0,
					Title:       "批准方案",
					Description: "批准当前实施计划并开始编写代码",
					OnClick:     p.OnApprove,
				})
				FeedbackRow(c, FeedbackRowProps{
					Number:      2,
					Draft:       p.FeedbackDraft,
					Placeholder: "说明需要调整的地方（Enter 提交，Esc 忽略）",
					OnEnter:     submit,
					OnDismiss:   p.OnDecline,
				})
			})

			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				display.Icon(c, lucide.Info(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextSecondary)
				display.Text(c, "Enter 提交 · Esc 忽略；提交时填写反馈即驳回并说明修改意见", display.TextProps{
					FontSize: FontCaption,
					Type:     display.TextSecondary,
				})
				ui.Spacer(c)
				if action.Button(c, "忽略", action.ButtonProps{Size: theme.Middle}).Clicked() && p.OnDecline != nil {
					p.OnDecline()
				}
				if action.Button(c, "提交", action.ButtonProps{
					Variant: action.Primary, Size: theme.Middle,
				}).Clicked() {
					submit()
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
//     批准项、反馈输入、底部按钮、输入卡），保证操作区始终在可视区内。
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

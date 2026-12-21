package ui

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"

	"liyp.cc/cofellow/locales"
)

// getGreetingByTime 根据当前系统时间返回富有仪式感的时间问候语
func getGreetingByTime(now time.Time) string {
	hour := now.Hour()
	switch {
	case hour >= 5 && hour < 9:
		return locales.EmptyStateMorning()
	case hour >= 9 && hour < 12:
		return locales.EmptyStateForenoon()
	case hour >= 12 && hour < 14:
		return locales.EmptyStateNoon()
	case hour >= 14 && hour < 18:
		return locales.EmptyStateAfternoon()
	case hour >= 18 && hour < 23:
		return locales.EmptyStateEvening()
	default:
		return locales.EmptyStateLateNight()
	}
}

// renderDraftCenter 草稿态居中布局（对齐原版图一）：
// 问候语大标题 → Composer 输入卡（含项目 / Git 分支 context header）。
// 整个块垂直居中；一旦会话有消息，Composer 改由会话态贴底渲染。
//
// 草稿态不再挂快捷建议胶囊：用户反馈那排「架构进展汇报 / 探索代码库 /
// 自动化工作流 / 架构门禁检查」是开发者视角的示例，与真实工作无关，
// 又正好卡在输入卡下方抢注意力（见 docs/ui/ui-shell-spec.md §15）。
func (app *ChatApp) renderDraftCenter(c *ui.Context, contentWidth float32) {
	greeting := getGreetingByTime(time.Now())

	// 草稿态与会话态用同一个宽度。
	//
	// 修复背景（用户 2026-11-19 截图报障「这个样式时的输入框宽度似乎是固定的，
	// 一直不变」）：这里原本写死 `min(contentWidth, 672)`，是照搬原版空态的
	// max-w-2xl。但原版那个 672 是配着「空态输入框比消息列窄」的整页排版用的；
	// Go 版只有一张输入卡居中，宽屏下 672 变成一个永远不变的小方块。
	// 更糟的是发送第一条消息后会突然从 672 跳到满宽，观感上像布局闪了一下。
	// 现在两态同宽，窗口变宽时输入框跟着变宽，也不再有切换跳变。
	cardWidth := contentWidth

	// 外层撑满并垂直居中
	ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).
		Padding(24, 16).Children(func() {
		// 1. 问候语（原版草稿只保留标题，不放品牌行，保持克制）
		//
		// 居中说明：外层列用 AlignItems(Center) 居中固定宽度的 cardWidth 块，
		// 但块内文本默认按列宽拉伸后左对齐——截图里问候语左边缘贴着卡片左缘、
		// 文字块中心偏左约 230px，就是缺了这一层对齐。
		// 这里让文本行本身也在列内居中，并在文本元素上显式 TextAlign(Center)，
		// 保证「超长文案换行后每行仍居中」而不是整块左对齐。
		ui.Column(c).Width(cardWidth).Gap(12).AlignItems(ui.Center).Children(func() {
			display.Text(c, greeting, display.TextProps{
				FontSize: FontHero,
				Strong:   true,
			}).TextAlign(ui.Center)
			display.Text(c, locales.EmptyStateHint(), display.TextProps{
				Type:     display.TextSecondary,
				FontSize: FontBody,
			}).TextAlign(ui.Center)
		})

		ui.Box(c).Height(20)

		// 交互 Dock（草稿态若有方案待审批、权限确认或提问，同样呈现在输入卡上方）。
		// 提问卡自带手输行，出现时不挂 Composer，理由与会话态一致（见 renderChatWorkflow）。
		if dock := app.renderInteractionDock(c, cardWidth); dock == dockQuestion {
			return
		}

		// 2. Composer 输入卡（草稿态，含 context header）
		app.composerCard(c, cardWidth, true)
	})
}

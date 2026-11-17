package ui

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// SuggestedPrompt 推荐提问卡片数据结构
type SuggestedPrompt struct {
	ID          string
	Icon        *ui.SVG
	Title       string
	Description string
	Prompt      string
}

// defaultSuggestedPrompts 默认推荐提示词卡片列表
var defaultSuggestedPrompts = []SuggestedPrompt{
	{
		ID:          "p1",
		Icon:        lucide.Sparkles(),
		Title:       "架构进展汇报",
		Description: "总结当前分支重构进展与各模块状态",
		Prompt:      "请总结当前分支的重构进展与各模块状态",
	},
	{
		ID:          "p2",
		Icon:        lucide.Search(),
		Title:       "探索代码库",
		Description: "检索代码库中的待办任务与架构规范",
		Prompt:      "检索代码库中的待办任务与架构规范",
	},
	{
		ID:          "p3",
		Icon:        lucide.Clock(),
		Title:       "自动化工作流",
		Description: "检查自动化工作流配置与定时任务",
		Prompt:      "检查自动化工作流配置与定时任务检查",
	},
	{
		ID:          "p4",
		Icon:        lucide.Shield(),
		Title:       "架构门禁检查",
		Description: "探索 AST 规则与架构隔离门禁",
		Prompt:      "探索 AST 规则与架构隔离门禁",
	},
}

// getGreetingByTime 根据当前系统时间返回富有仪式感的时间问候语
func getGreetingByTime(now time.Time) string {
	hour := now.Hour()
	switch {
	case hour >= 5 && hour < 9:
		return "清晨好，新的一天开始"
	case hour >= 9 && hour < 12:
		return "上午好，今天有什么工作计划？"
	case hour >= 12 && hour < 14:
		return "中午好，记得劳逸结合"
	case hour >= 14 && hour < 18:
		return "下午好，保持专注与高效"
	case hour >= 18 && hour < 23:
		return "晚上好，今天进展顺利吗？"
	default:
		return "夜深了，注意休息"
	}
}

// renderDraftCenter 草稿态居中布局（对齐原版图一）：
// 问候语大标题 → Composer 输入卡（含项目 / Git 分支 context header）→ 快捷建议胶囊。
// 整个块垂直居中；一旦会话有消息，Composer 改由会话态贴底渲染。
func (app *ChatApp) renderDraftCenter(c *ui.Context, contentWidth float32) {
	greeting := getGreetingByTime(time.Now())
	cardWidth := min(contentWidth, 672)

	// 外层撑满并垂直居中
	ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).
		Padding(24, 16).Children(func() {
		// 1. 问候语（原版草稿只保留标题，不放品牌行，保持克制）
		ui.Column(c).Width(cardWidth).Gap(12).Children(func() {
			display.Text(c, greeting, display.TextProps{
				FontSize: FontHero,
				Strong:   true,
			})
			display.Text(c, "提出任何问题，/ 唤起技能与工作流，@ 添加上下文", display.TextProps{
				Type:     display.TextSecondary,
				FontSize: FontBody,
			})
		})

		ui.Box(c).Height(20)

		// 2. Composer 输入卡（草稿态，含 context header）
		app.composerCard(c, cardWidth, true)

		ui.Box(c).Height(16)

		// 3. 快捷建议胶囊行
		app.renderSuggestionChips(c, cardWidth)
	})
}

// renderSuggestionChips 草稿态底部的快捷建议胶囊（点击填入输入框）。
func (app *ChatApp) renderSuggestionChips(c *ui.Context, width float32) {
	tk := theme.TokensOf(c)

	ui.Row(c).Width(width).Gap(8).Children(func() {
		for _, item := range defaultSuggestedPrompts {
			prompt := item.Prompt
			title := item.Title
			chip := ui.ButtonBase(c).Height(32).Padding(0, 12).Radius(8).
				Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).
				Cursor(ui.CursorPointer).Label(title)
			chip.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, item.Icon, display.IconProps{Size: display.IconSmall})
					display.Text(c, title, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
				})
			})
			if chip.Clicked() {
				app.Input = prompt
				app.StatusMessage = "Selected: " + title
			}
		}
	})
}

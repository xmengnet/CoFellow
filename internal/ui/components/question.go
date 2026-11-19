package components

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/core/plan"
)

// QuestionCard 原生交互式方案澄清问答卡片组件 (支持单选/多选芯片、描述预览与确认提交)。
// 版式与配色全部取自当前主题令牌，与消息区其它卡片同一层级。
func QuestionCard(
	c *ui.Context,
	questions []plan.Question,
	selectedAnswers map[string]string,
	onSelect func(questionText string, label string, multiSelect bool),
	onSubmit func(),
) {
	if len(questions) == 0 {
		return
	}

	tk := theme.TokensOf(c)

	ui.Column(c).Padding(12, 16).Radius(tk.BorderRadius).Background(tk.BgElevated).
		Border(1, tk.Border).Gap(12).Children(func() {
		// 1. 卡片 Header
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.MessageCircleQuestion(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, "确认问题", display.TextProps{FontSize: FontBody, Strong: true})
			Badge(c, "需要你确认", BadgeWarning)

			ui.Spacer(c)

			if action.Button(c, "提交答案", action.ButtonProps{
				Variant: action.Primary, Size: theme.Small,
			}).Clicked() && onSubmit != nil {
				onSubmit()
			}
		})

		// 2. 逐题渲染
		for _, q := range questions {
			qRef := q
			curAnswer := ""
			if selectedAnswers != nil {
				curAnswer = selectedAnswers[qRef.Question]
			}

			ui.Column(c).Padding(10, 12).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
				Border(1, tk.BorderSecondary).Gap(8).Children(func() {
				// 题目标题行
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					if qRef.Header != "" {
						Badge(c, qRef.Header, BadgeInfo)
					}
					display.Text(c, qRef.Question, display.TextProps{FontSize: FontSmall, Strong: true})
				})

				// 选项列表
				ui.Row(c).Gap(8).Wrap().Children(func() {
					for _, opt := range qRef.Options {
						optRef := opt
						isSelected := false
						if qRef.MultiSelect {
							isSelected = strings.Contains(curAnswer, optRef.Label)
						} else {
							isSelected = curAnswer == optRef.Label
						}

						bg := tk.FillSecondary
						borderColor := tk.BorderSecondary
						textColor := tk.Text

						if isSelected {
							bg = tk.PrimaryFillTertiary
							borderColor = tk.PrimaryBorder
							textColor = tk.Text
						}

						chip := ui.Column(c).Padding(6, 12).Radius(tk.BorderRadiusSM).
							Background(bg).Border(1, borderColor).Gap(2)
						chip.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
								if isSelected {
									display.Icon(c, lucide.Check(), display.IconProps{Size: 12}).
										TextColor(tk.Primary)
								}
								display.Text(c, optRef.Label, display.TextProps{FontSize: FontCaption, Strong: true}).
									TextColor(textColor)
							})

							if optRef.Description != "" {
								display.Text(c, optRef.Description, display.TextProps{FontSize: FontCaption}).
									TextColor(tk.TextTertiary)
							}
						})

						if chip.Clicked() && onSelect != nil {
							onSelect(qRef.Question, optRef.Label, qRef.MultiSelect)
						}
					}
				})
			})
		}
	})
}

package components

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/core/plan"
)

// QuestionCard 原生交互式方案澄清问答卡片组件 (支持单选/多选芯片、描述预览与确认提交)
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

	ui.Column(c).Padding(12, 16).Radius(8).Background(ColorSurface).Border(1, ColorPrimary).Gap(12).Children(func() {
		// 1. 卡片 Header
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "❓").FontSize(FontBody)
			ui.Text(c, "Clarification Questions").Bold().FontSize(FontBody).TextColor(ColorText)
			Badge(c, "Action Required", BadgeWarning)

			ui.Spacer(c)

			if ui.PrimaryButton(c, "Submit Answers").FontSize(FontCaption).Clicked() && onSubmit != nil {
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

			ui.Column(c).Padding(10, 12).Radius(6).Background(ui.RGB(18, 22, 28)).Border(1, ColorBorderSubtle).Gap(8).Children(func() {
				// 题目标题行
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					if qRef.Header != "" {
						Badge(c, qRef.Header, BadgeInfo)
					}
					ui.Text(c, qRef.Question).Bold().FontSize(FontSmall).TextColor(ColorText)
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

						bg := ui.RGB(26, 31, 40)
						borderColor := ColorBorderSubtle
						textColor := ColorTextMuted

						if isSelected {
							bg = ui.RGBA(59, 130, 246, 0.25)
							borderColor = ColorPrimary
							textColor = ColorText
						}

						chip := ui.Column(c).Padding(6, 12).Radius(6).Background(bg).Border(1, borderColor).Gap(2)
						chip.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
								if isSelected {
									ui.Text(c, "✓").Bold().FontSize(FontCaption).TextColor(ColorPrimary)
								}
								ui.Text(c, optRef.Label).Bold().FontSize(FontCaption).TextColor(textColor)
							})

							if optRef.Description != "" {
								ui.Text(c, optRef.Description).FontSize(FontCaption).TextColor(ColorTextDim)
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

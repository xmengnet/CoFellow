package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/core/plan"
)

// QuestionCard 原生交互式方案澄清问答卡片组件 (支持单选/多选垂直列表、描述预览、序号与确认提交)。
// 版式对齐原版 ElicitationDialog 列表模式，采用纵向全宽卡片、清晰序号指示与优雅高亮选中态。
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

	ui.Column(c).FillWidth().Padding(14, 16).Radius(tk.BorderRadius).Background(tk.BgElevated).
		Border(1, tk.Border).Gap(14).Children(func() {
		// 1. 卡片 Header
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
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

			ui.Column(c).FillWidth().Padding(12, 14).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
				Border(1, tk.BorderSecondary).Gap(10).Children(func() {
				// 题目标题行
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					if qRef.Header != "" {
						Badge(c, qRef.Header, BadgeInfo)
					}
					display.Text(c, qRef.Question, display.TextProps{FontSize: FontSmall, Strong: true})
				})

				// 选项垂直列表（原版 List 模式：纵向全宽排列，序号/勾选、主标题+说明描述）
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for idx, opt := range qRef.Options {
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
							textColor = tk.Primary
						}

						row := ui.Row(c).FillWidth().Padding(10, 14).Radius(tk.BorderRadiusSM).
							Background(bg).Border(1, borderColor).AlignItems(ui.Center).Gap(12).
							Cursor(ui.CursorPointer)

						if row.Hovered() && !isSelected {
							row.Background(tk.FillTertiary).Border(1, tk.Border)
						}
						row.Children(func() {
							// 左侧序号或多选方框
							ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Width(22).Children(func() {
								if isSelected {
									display.Icon(c, lucide.Check(), display.IconProps{Size: 14}).
										TextColor(tk.Primary)
								} else if qRef.MultiSelect {
									ui.Column(c).Width(14).Height(14).Radius(3).Border(1, tk.BorderSecondary)
								} else {
									display.Text(c, fmt.Sprintf("%d.", idx+1), display.TextProps{
										FontSize: FontCaption,
									}).TextColor(tk.TextTertiary)
								}
							})

							// 主标题与副标题描述
							ui.Column(c).FillWidth().Gap(3).Children(func() {
								display.Text(c, optRef.Label, display.TextProps{
									FontSize: FontSmall,
									Strong:   true,
								}).TextColor(textColor)

								if optRef.Description != "" {
									display.Text(c, optRef.Description, display.TextProps{
										FontSize: FontCaption,
									}).TextColor(tk.TextSecondary)
								}
							})
						})

						if row.Clicked() && onSelect != nil {
							onSelect(qRef.Question, optRef.Label, qRef.MultiSelect)
						}
					}
				})
			})
		}
	})
}

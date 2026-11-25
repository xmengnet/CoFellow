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

// QuestionCard 原生交互式方案澄清问答卡片组件。
// 同一批问题逐题展示：卡片只渲染当前题，用户通过「上一题 / 下一题」推进，
// 最后一题才出现「提交答案」。版式对齐原版 ElicitationDialog 的单题分页模式，
// 避免多题同时铺开把底部输入区挤出可视范围。
func QuestionCard(
	c *ui.Context,
	questions []plan.Question,
	index int,
	selectedAnswers map[string]string,
	onSelect func(questionText string, label string, multiSelect bool),
	onIndexChange func(index int),
	onSubmit func(),
) {
	if len(questions) == 0 {
		return
	}
	if index < 0 {
		index = 0
	}
	if index >= len(questions) {
		index = len(questions) - 1
	}

	tk := theme.TokensOf(c)
	q := questions[index]

	ui.Column(c).FillWidth().Padding(14, 16).Radius(tk.BorderRadius).Background(tk.BgElevated).
		Border(1, tk.Border).Gap(14).Children(func() {
		// 1. 卡片 Header
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.MessageCircleQuestion(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, "确认问题", display.TextProps{FontSize: FontBody, Strong: true})
			Badge(c, "需要你确认", BadgeWarning)
			if len(questions) > 1 {
				display.Tag(c, fmt.Sprintf("第 %d / %d 题", index+1, len(questions)), display.TagProps{
					Size: theme.Small,
				})
			}
		})

		// 2. 当前题（不把剩余问题同时铺开）
		curAnswer := ""
		if selectedAnswers != nil {
			curAnswer = selectedAnswers[q.Question]
		}

		ui.Column(c).FillWidth().Padding(12, 14).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
			Border(1, tk.BorderSecondary).Gap(10).Children(func() {
			// 题目标题行
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				if q.Header != "" {
					Badge(c, q.Header, BadgeInfo)
				}
				display.Text(c, q.Question, display.TextProps{FontSize: FontSmall, Strong: true})
			})

			// 选项垂直列表（原版 List 模式：纵向全宽排列，序号/勾选、主标题+说明描述）
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for optIdx, opt := range q.Options {
					optRef := opt
					isSelected := false
					if q.MultiSelect {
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
							} else if q.MultiSelect {
								ui.Column(c).Width(14).Height(14).Radius(3).Border(1, tk.BorderSecondary)
							} else {
								display.Text(c, fmt.Sprintf("%d.", optIdx+1), display.TextProps{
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
						onSelect(q.Question, optRef.Label, q.MultiSelect)
					}
				}
			})
		})

		// 3. 分页操作：最后一题才允许提交，避免用户在未看到后续问题时提前结束整批问答。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			if index > 0 {
				if action.Button(c, "上一题", action.ButtonProps{
					Size: theme.Small,
				}).Clicked() && onIndexChange != nil {
					onIndexChange(index - 1)
				}
			}
			ui.Spacer(c)
			if index < len(questions)-1 {
				if action.Button(c, "下一题", action.ButtonProps{
					Variant: action.Primary, Size: theme.Small,
				}).Clicked() && onIndexChange != nil {
					onIndexChange(index + 1)
				}
			} else if action.Button(c, "提交答案", action.ButtonProps{
				Variant: action.Primary, Size: theme.Small,
			}).Clicked() && onSubmit != nil {
				onSubmit()
			}
		})
	})
}

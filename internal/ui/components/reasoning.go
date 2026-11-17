package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// ReasoningCard 原生深度思考与推理过程折叠卡片组件 (DeepSeek R1 / Claude Extended Thinking 风格)
func ReasoningCard(c *ui.Context, reasoningText string, isStreaming bool, open *bool) {
	if strings.TrimSpace(reasoningText) == "" {
		return
	}

	isOpen := false
	if open != nil {
		isOpen = *open
	}

	ui.Column(c).Radius(8).Background(ui.RGB(18, 22, 29)).Border(1, ColorBorderSubtle).Children(func() {
		// 1. 卡片 Header
		ui.Row(c).Padding(8, 12).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "🧠").FontSize(FontSmall)

			title := "Thought Process"
			badgeText := fmt.Sprintf("%d words", len(strings.Fields(reasoningText)))
			badgeVar := BadgeNeutral

			if isStreaming {
				title = "Thinking..."
				badgeText = "Streaming"
				badgeVar = BadgeWarning
			}

			ui.Text(c, title).Bold().FontSize(FontSmall).TextColor(ColorText)
			Badge(c, badgeText, badgeVar)

			ui.Spacer(c)

			toggleLabel := "Expand Thought"
			if isOpen {
				toggleLabel = "Collapse Thought"
			}
			if ui.Button(c, toggleLabel).FontSize(FontCaption).Clicked() && open != nil {
				*open = !*open
			}
		})

		// 2. 展开的思考与推理细节
		if isOpen {
			ui.Column(c).Padding(0, 10, 10, 10).Children(func() {
				ui.Column(c).Padding(8, 12).Radius(6).Background(ui.RGB(12, 15, 20)).Border(1, ColorBorderSubtle).Children(func() {
					ui.Text(c, reasoningText).FontSize(FontCaption).TextColor(ui.RGB(185, 195, 210)).Selectable()
				})
			})
		}
	})
}

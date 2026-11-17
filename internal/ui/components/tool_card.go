package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/core/types"
)

// ToolCard 现代工具调用执行卡片组件
func ToolCard(c *ui.Context, toolName string, state types.ToolState, output string, expanded *bool) {
	isExp := false
	if expanded != nil {
		isExp = *expanded
	}

	ui.Column(c).Radius(8).Border(1, ColorBorder).Background(ColorSurface).Children(func() {
		// 1. 卡片 Header
		ui.Row(c).Padding(8, 12).AlignItems(ui.Center).Gap(8).Children(func() {
			icon := "⚙"
			badgeText := "Running"
			badgeVariant := BadgeWarning

			switch state {
			case types.ToolStateCompleted:
				icon = "✓"
				badgeText = "Success"
				badgeVariant = BadgeSuccess
			case types.ToolStateError:
				icon = "✗"
				badgeText = "Error"
				badgeVariant = BadgeDanger
			}

			ui.Text(c, icon).Bold().FontSize(FontSmall).TextColor(ColorText)
			ui.Text(c, fmt.Sprintf("Tool: %s", toolName)).Bold().FontSize(FontSmall).TextColor(ColorText)

			Badge(c, badgeText, badgeVariant)

			ui.Spacer(c)

			toggleLabel := "Expand"
			if isExp {
				toggleLabel = "Collapse"
			}
			if ui.Button(c, toggleLabel).FontSize(FontCaption).Clicked() && expanded != nil {
				*expanded = !*expanded
			}
		})

		// 2. 展开的执行结果
		if isExp && output != "" {
			ui.Column(c).Padding(0, 10, 10, 10).Children(func() {
				hasDiff := strings.Contains(output, "@@") || strings.Contains(output, "--- ")
				if hasDiff || toolName == "diff" || toolName == "edit" {
					DiffView(c, output)
				} else {
					ui.Column(c).Padding(6, 10).Radius(6).Background(ui.RGB(10, 13, 18)).Border(1, ColorBorderSubtle).Children(func() {
						ui.Text(c, output).FontSize(FontCaption).TextColor(ColorTextMuted).Selectable()
					})
				}
			})
		}
	})
}

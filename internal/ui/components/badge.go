package components

import "github.com/egoist/mygo/ui"

// BadgeVariant 徽章变体
type BadgeVariant int

const (
	BadgeSuccess BadgeVariant = iota
	BadgeWarning
	BadgeDanger
	BadgeInfo
	BadgeMuted
	BadgeNeutral = BadgeMuted
	BadgePrimary
)

// Badge 状态指示徽章组件
func Badge(c *ui.Context, text string, variant BadgeVariant) {
	var bg ui.Color
	var fg ui.Color

	switch variant {
	case BadgeSuccess:
		bg = ui.RGBA(34, 197, 94, 0.15)
		fg = ColorSuccess
	case BadgeWarning:
		bg = ui.RGBA(234, 179, 8, 0.15)
		fg = ColorWarning
	case BadgeDanger:
		bg = ui.RGBA(239, 68, 68, 0.15)
		fg = ColorDanger
	case BadgeInfo:
		bg = ui.RGBA(14, 165, 233, 0.15)
		fg = ColorInfo
	case BadgePrimary:
		bg = ui.RGBA(59, 130, 246, 0.15)
		fg = ColorPrimary
	default:
		bg = ui.RGBA(139, 148, 158, 0.15)
		fg = ColorTextMuted
	}

	ui.Row(c).Padding(2, 8).Radius(10).Background(bg).AlignItems(ui.Center).Children(func() {
		ui.Text(c, text).FontSize(FontCaption).Bold().TextColor(fg)
	})
}

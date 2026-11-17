package components

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// 现代深色模式设计令牌 (Design Tokens)
var (
	ColorPrimary      = ui.RGB(59, 130, 246)
	ColorPrimaryHover = ui.RGB(37, 99, 235)
	ColorSuccess      = ui.RGB(34, 197, 94)
	ColorWarning      = ui.RGB(234, 179, 8)
	ColorDanger       = ui.RGB(239, 68, 68)
	ColorInfo         = ui.RGB(14, 165, 233)

	ColorBackground   = ui.RGB(13, 17, 23)
	ColorSidebar      = ui.RGB(22, 27, 34)
	ColorSurface      = ui.RGB(33, 38, 45)
	ColorBorder       = ui.RGB(48, 54, 61)
	ColorBorderSubtle = ui.RGB(36, 41, 47)

	ColorText      = ui.RGB(240, 246, 252)
	ColorTextMuted = ui.RGB(139, 148, 158)
	ColorTextDim   = ui.RGB(110, 118, 129)

	DiffAddBg    = ui.RGBA(46, 160, 67, 0.18)
	DiffAddText  = ui.RGB(63, 185, 80)
	DiffDelBg    = ui.RGBA(248, 81, 73, 0.18)
	DiffDelText  = ui.RGB(248, 81, 73)
	DiffHunkText = ui.RGB(88, 166, 255)
)

// MarkdownDarkTheme 返回契合深色工作台的高对比度优雅 Markdown 渲染主题
func MarkdownDarkTheme() *markdown.Theme {
	return &markdown.Theme{
		FontSize: FontBody,
		Text:     ColorText,
		Muted:    ColorTextMuted,
		Link:     ColorPrimary,
		Strong:   ColorText,
		Code:     ColorText,
		Headings: [6]markdown.HeadingStyle{
			{Size: 1.4, Weight: 700, Color: ColorText, Top: 1.0, Bottom: 0.4},
			{Size: 1.25, Weight: 650, Color: ColorText, Top: 0.9, Bottom: 0.3},
			{Size: 1.15, Weight: 600, Color: ColorText, Top: 0.8, Bottom: 0.3},
			{Size: 1.0, Weight: 600, Color: ColorText, Top: 0.7, Bottom: 0.2},
			{Size: 0.95, Weight: 600, Color: ColorText, Top: 0.7, Bottom: 0.2},
			{Size: 0.9, Weight: 600, Color: ColorTextMuted, Top: 0.7, Bottom: 0.2},
		},
	}
}

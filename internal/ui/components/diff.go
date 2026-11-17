package components

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// DiffView 原生差异对比审查自绘组件
func DiffView(c *ui.Context, diffText string) {
	lines := strings.Split(diffText, "\n")

	// AlignSelf(Stretch)：Column 默认按内容收缩，不撑开会让 diff 块比外框窄一截。
	ui.Column(c).AlignSelf(ui.Stretch).Radius(6).Background(ui.RGB(10, 13, 18)).Border(1, ColorBorder).Children(func() {
		for _, line := range lines {
			lineText := line
			isAdd := strings.HasPrefix(lineText, "+") && !strings.HasPrefix(lineText, "+++")
			isDel := strings.HasPrefix(lineText, "-") && !strings.HasPrefix(lineText, "---")
			isHunk := strings.HasPrefix(lineText, "@@")

			bg := ui.RGBA(0, 0, 0, 0)
			fg := ColorTextMuted
			if isAdd {
				bg = DiffAddBg
				fg = DiffAddText
			} else if isDel {
				bg = DiffDelBg
				fg = DiffDelText
			} else if isHunk {
				fg = DiffHunkText
			}

			ui.Row(c).FillWidth().Padding(2, 10).Background(bg).Children(func() {
				ui.Text(c, lineText).FontSize(FontCaption).TextColor(fg).Selectable()
			})
		}
	})
}

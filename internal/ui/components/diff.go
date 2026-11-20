package components

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// DiffView 原生差异对比审查自绘组件。
//
// 底色与增删配色全部取自当前主题的令牌（Success/Error 系列），不再写死
// GitHub 深色的 RGB 常量：浅色主题下也能正常阅读，深色下保持原有层次。
// 使用 Code: true 强制等宽字体，保证代码字符对齐。
func DiffView(c *ui.Context, diffText string) {
	tk := theme.TokensOf(c)
	lines := strings.Split(diffText, "\n")

	// AlignSelf(Stretch)：Column 默认按内容收缩，不撑开会让 diff 块比外框窄一截。
	ui.Column(c).AlignSelf(ui.Stretch).Radius(tk.BorderRadiusSM).
		Background(tk.FillTertiary).Border(1, tk.BorderSecondary).Children(func() {
		for _, line := range lines {
			lineText := line
			isAdd := strings.HasPrefix(lineText, "+") && !strings.HasPrefix(lineText, "+++")
			isDel := strings.HasPrefix(lineText, "-") && !strings.HasPrefix(lineText, "---")
			isHunk := strings.HasPrefix(lineText, "@@")

			bg := ui.Transparent
			fg := tk.TextSecondary
			if isAdd {
				bg = tk.SuccessFillTertiary
				fg = tk.SuccessText
			} else if isDel {
				bg = tk.ErrorFillTertiary
				fg = tk.ErrorText
			} else if isHunk {
				fg = tk.InfoText
			}

			ui.Row(c).FillWidth().Padding(2, 10).Background(bg).Children(func() {
				display.Text(c, lineText, display.TextProps{
					FontSize: FontCaption,
					Code:     true,
				}).TextColor(fg).Selectable()
			})
		}
	})
}

package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// appModal 统一的自绘弹窗外壳：
// 面板本身只画一层背景 + 一层描边 + 柔和阴影，弹窗内容直接挂在面板里。
// 不要再用 ui.Modal 的默认面板、也不要在内容外层再包一层带 Background/Border 的 Column——
// 那样会和面板自己的底色/描边叠成「两层边框」（设置页此前也是这个原因）。
func appModal(c *ui.Context, open *bool, width float32, build func()) {
	tk := theme.TokensOf(c)

	ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.6))

		panel.Width(width).Padding(20).Radius(12).AlignItems(ui.Stretch).
			Background(tk.BgElevated).Border(1, tk.Border).Gap(16)
		// 手动给两层投影：不用 tk.Elevate（它会额外画一圈 1px ring，与 Border 叠成两层）。
		panel.Shadow(0, 24, 64, 0, ui.RGBA(0, 0, 0, 0.45)).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.3))

		panel.Children(build)
	})
}

package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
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

// appConfirmProps 描述一个统一确认框。业务状态仍归调用方所有，这里只负责
// 与模型编辑弹窗一致的外壳、间距、危险色和按钮视觉。
type appConfirmProps struct {
	Title        string
	Description  string
	Items        []string
	ConfirmLabel string
	Danger       bool
	OnConfirm    func()
}

// appConfirm 用 appModal 渲染二次确认框。
// 不要再直接拼 ui.DialogBase：项目、归档、MCP、钩子的确认框必须共用同一层
// 遮罩、圆角、阴影和按钮样式，否则设置页会出现多套肉眼可见的弹窗皮肤。
func appConfirm(c *ui.Context, open *bool, width float32, p appConfirmProps) {
	if !*open {
		return
	}
	tk := theme.TokensOf(c)

	appModal(c, open, width, func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			display.Text(c, p.Title, display.TextProps{FontSize: FontTitle, Strong: true})
			if p.Description != "" {
				display.Text(c, p.Description, display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			}

			if len(p.Items) > 0 {
				shown := p.Items
				if len(shown) > 6 {
					shown = shown[:6]
				}
				ui.Column(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadius).Gap(2).
					Background(tk.FillTertiary).Children(func() {
					for _, item := range shown {
						display.Text(c, item, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
					}
					if len(p.Items) > len(shown) {
						display.Text(c, fmt.Sprintf("等 %d 个", len(p.Items)), display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
					}
				})
			}

			ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
				if action.Button(c, "取消", action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					*open = false
				}
				confirmLabel := p.ConfirmLabel
				if confirmLabel == "" {
					confirmLabel = "确认"
				}
				confirm := action.Button(c, confirmLabel, action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				})
				if p.Danger {
					confirm.Background(tk.ErrorFill).Border(1, tk.ErrorBorder).TextColor(tk.ErrorText)
				}
				if confirm.Clicked() {
					if p.OnConfirm != nil {
						p.OnConfirm()
					}
					*open = false
				}
			})
		})
	})
}

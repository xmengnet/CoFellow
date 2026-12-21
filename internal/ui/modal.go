package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// appModalMaxHeightPercent 弹窗面板最多占窗口高度的百分比。
// 留出上下边距，让 90% 仍像浮层而不是贴满全屏。
const appModalMaxHeightPercent = 90

// appModal 统一的自绘弹窗外壳：
// 面板本身只画一层背景 + 一层描边 + 柔和阴影，弹窗内容挂在面板里的纵滚动区中。
// 不要再用 ui.Modal 的默认面板、也不要在内容外层再包一层带 Background/Border 的 Column——
// 那样会和面板自己的底色/描边叠成「两层边框」（设置页此前也是这个原因）。
//
// 高度上限 90%（2026-12-05）：旧实现面板高度完全由内容决定，窗口一矮
// （模型编辑、MCP 编辑、技能详情这类长表单）底部按钮就被裁到窗口外，
// 既点不到也滚不到。现在面板有上限，内容区可纵向滚动。
func appModal(c *ui.Context, open *bool, width float32, build func()) {
	tk := themeutil.Of(c)

	ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.6))

		panel.Width(width).MaxHeightPercent(appModalMaxHeightPercent).
			Padding(20).Radius(12).AlignItems(ui.Stretch).
			Background(tk.BgElevated).Border(1, tk.Border)
		// 手动给两层投影：不用 tk.Elevate（它会额外画一圈 1px ring，与 Border 叠成两层）。
		panel.Shadow(0, 24, 64, 0, ui.RGBA(0, 0, 0, 0.45)).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.3))

		// 原有 Gap(16) 是面板对直接子元素的间距，现在子元素只剩这一个滚动区，
		// 间距下沉到内层 Column，弹窗视觉与之前一致。
		// Grow(1) 是让滚动区能被压缩的关键：Flex 列里普通子项的最小主轴尺寸
		// 是它的内容高度，内容一超长就会溢出面板而不是被压到可用高度。
		// grow>0 的项最小尺寸按 0 算，才会真正收缩并向内层提供可滚动区域。
		panel.Children(func() {
			layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
				ui.Column(c).FillWidth().AlignItems(ui.Stretch).Gap(16).Children(build)
			}).Grow(1)
		})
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
	tk := themeutil.Of(c)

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
						display.Text(c, locales.ModalMoreItems(len(p.Items)), display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
					}
				})
			}

			ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
				if action.Button(c, locales.CommonCancel(), action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					*open = false
				}
				confirmLabel := p.ConfirmLabel
				if confirmLabel == "" {
					confirmLabel = locales.CommonConfirm()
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

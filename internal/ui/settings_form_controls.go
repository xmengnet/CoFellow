package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// settingsFieldLabel 分区内的小标题（12px 次要色粗体），用于给一组字段命名。
func settingsFieldLabel(c *ui.Context, title, hint string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		display.Text(c, title, display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
		})
		ui.Spacer(c)
		if hint != "" {
			display.Text(c, hint, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		}
	})
}

// settingsFormField 字段：标题在上，控件整行填满在下（不再用 label 左 / 控件右）。
func settingsFormField(c *ui.Context, label, hint string, control func()) {
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, label, display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
			})
			ui.Spacer(c)
			if hint != "" {
				display.Text(c, hint, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				})
			}
		})
		control()
	})
}

// settingsToggle 开关控件：直接复用 Lobe 的 choice.Switch。
//
// 保留「回调式」调用契约（onClick 由调用方决定写哪份状态），视觉与交互交给库：
// Switch 自己处理悬停、按下与滑块位移过渡。
func settingsToggle(c *ui.Context, tk *theme.Tokens, on bool, label string, onClick func()) {
	// Switch 绑定指针并原地取反，所以先记下原值，Changed 后按「取反」语义回调。
	value := on
	sw := choice.Switch(c, &value, choice.SwitchProps{Size: theme.Middle}).
		Label(label)
	if sw.Changed() {
		onClick()
	}
}

// settingsCheckbox 勾选项：复用 Lobe 的 choice.Checkbox（含勾选图形与过渡）。
func (app *ChatApp) settingsCheckbox(c *ui.Context, label string, value *bool) {
	choice.Checkbox(c, value, label, choice.CheckboxProps{})
}

// settingsDivider 分区内分割线。
// 颜色统一用 FillSecondary 而不是 BorderSecondary：深色主题下 1px 的
// BorderSecondary 与底色几乎同色，分隔线等于没画。
func settingsDivider(c *ui.Context, tk *theme.Tokens) {
	ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)
}

package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件统一「消息内 / 列表内的图标按钮」的视觉与无障碍约定。
//
// 为什么不用 Lobe 的 action.ActionIcon / ActionIconGroup：
// 它们的 Title 同时充当无障碍名与 tooltip，而本项目的测试契约要求
// Label 保持英文（Copy response / Edit user message / Branch to new chat，
// 见 message_actions_test.go、conversation_enhancements_test.go），
// tooltip 却是中文。两者必须是两个独立字符串，所以保留 ButtonBase +
// overlay.Tooltip 的结构，只把「外观」收敛到这里一处。
//
// 视觉规则（对齐 Lobe ActionIcon 的 Borderless 语义，也是 docs/ui-reference
// 01-app-shell.md 里「图标按钮默认无底色」的约定）：
//   - 静止：无背景，图标 TextTertiary；
//   - 悬停：FillSecondary 底，图标提到 TextSecondary；
//   - 按下：Fill 底，图标提到 Text；
//   - 危险态：静止 Error 半透明，悬停/按下用 ErrorFill 系；
//   - 激活态（Active）：弱填充 + 提到 TextSecondary，用于「已复制」这类短暂状态。
//
// 旧实现是每个调用点各自写死 Size/Radius/Background(tk.FillQuaternary)，
// 同一排消息操作按钮在不同地方有三种底色与两种圆角。

// iconButtonSize 是这条规则下允许的三种尺寸。
type iconButtonSize int

const (
	iconBtnSmall  iconButtonSize = iota // 20×20，消息操作行
	iconBtnMiddle                       // 24×24，工具卡行内动作
	iconBtnLarge                        // 28×28，工具条主按钮
)

type iconButtonMetrics struct {
	box, radius, glyph float32
}

func iconButtonGeometry(s iconButtonSize) iconButtonMetrics {
	switch s {
	case iconBtnSmall:
		return iconButtonMetrics{20, 4, 13}
	case iconBtnLarge:
		return iconButtonMetrics{28, 6, 14}
	}
	return iconButtonMetrics{24, 4, 14}
}

// iconButtonProps 描述一个列表内图标按钮。
type iconButtonProps struct {
	// Label 是 accessibility name（英文，供无头测试定位）。必填。
	Label string
	// Tip 是悬停提示（中文）。为空则不挂 tooltip。
	Tip string
	// Size 决定盒子、圆角与图标字号。
	Size iconButtonSize
	// Danger 用错误色表达破坏性操作。
	Danger bool
	// Active 用于「当前已激活」的开关型按钮（例如已复制）。
	Active bool
	// Toggle 表示这是一个顶栏开关按钮：激活时用 FillSecondary 底 + 常亮图标，
	// 让「面板已打开」在满屏图标里一眼可辨（普通操作按钮用 Active 的弱填充即可）。
	Toggle bool
}

// iconButtonLook 只负责盒子、圆角、无障碍名、悬停底色与 tooltip，
// 不挂图标。需要读动画状态再决定图标的调用方用它（见 iconButton 的注释）。
func iconButtonLook(c *ui.Context, p iconButtonProps) (ui.Element, ui.Color) {
	tk := theme.TokensOf(c)
	m := iconButtonGeometry(p.Size)

	btn := ui.ButtonBase(c).Size(m.box, m.box).Radius(m.radius).
		AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label(p.Label)

	fg := tk.TextTertiary
	if p.Toggle {
		// 顶栏开关：图标始终清晰，激活靠底色区分（与 shell_view 原实现一致）。
		fg = tk.Text
		switch {
		case p.Active:
			btn.Background(tk.FillSecondary)
		case btn.Pressed():
			btn.Background(tk.Fill)
		case btn.Hovered():
			btn.Background(tk.FillTertiary)
		}
		if p.Tip != "" {
			overlay.Tooltip(c, btn, p.Tip, overlay.TooltipProps{Placement: overlay.Bottom})
		}
		return btn, fg
	}

	switch {
	case p.Danger && btn.Pressed():
		btn.Background(tk.ErrorFill)
		fg = tk.ErrorActive
	case p.Danger && btn.Hovered():
		btn.Background(tk.ErrorFillSecondary)
		fg = tk.Error
	case p.Danger:
		fg = tk.Error.Alpha(0.66)
	case btn.Pressed():
		btn.Background(tk.Fill)
		fg = tk.Text
	case btn.Hovered():
		btn.Background(tk.FillSecondary)
		fg = tk.TextSecondary
	case p.Active:
		// 激活态用弱填充而不是高对比底色：消息操作行的「已复制」只需暗示。
		btn.Background(tk.FillTertiary)
		fg = tk.TextSecondary
	}

	if p.Tip != "" {
		overlay.Tooltip(c, btn, p.Tip, overlay.TooltipProps{Placement: overlay.Top})
	}
	return btn, fg
}

// iconButton 按统一规则渲染一个图标按钮，返回元素供调用方判断 Clicked()。
func iconButton(c *ui.Context, icon *ui.SVG, p iconButtonProps) ui.Element {
	btn, fg := iconButtonLook(c, p)
	btn.Children(func() {
		display.Icon(c, icon, display.IconProps{Size: display.IconInherit}).
			FontSize(iconButtonGeometry(p.Size).glyph).TextColor(fg)
	})
	return btn
}

// iconButtonWithIcon 给已经应用过外观、并读过了动画状态的按钮补图标。
// 用于「点击后短暂换成勾选」这类需要先建元素、再读 AnimateTo 的场景：
//
//	btn, fg := iconButtonLook(c, props)
//	copied := btn.AnimateTo("copied", 0, anim) > 0
//	... 按 copied 决定 icon ...
//	iconButtonWithIcon(c, btn, icon, p.Size, fg)
func iconButtonWithIcon(c *ui.Context, btn ui.Element, icon *ui.SVG, size iconButtonSize, fg ui.Color) {
	btn.Children(func() {
		display.Icon(c, icon, display.IconProps{Size: display.IconInherit}).
			FontSize(iconButtonGeometry(size).glyph).TextColor(fg)
	})
}

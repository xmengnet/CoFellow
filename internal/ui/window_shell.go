package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// windowShellRadius 是无边框窗口的普通态圆角。
// 10px 比原始 Linux 外壳的 16px 更克制，同时保留桌面窗口的圆角观感；
// 最大化与全屏时由窗口管理器占满屏幕，不再保留圆角。
const windowShellRadius float32 = 10

// windowShellRadius 返回当前帧的窗口外壳圆角。
// 最大化/全屏快照由宿主监听原生窗口事件写入，UI 不在每帧猜测窗口状态。
func (app *ChatApp) windowShellRadius() float32 {
	if app.WindowMaximized || app.WindowFullScreen {
		return 0
	}
	return windowShellRadius
}

// windowShellOutline 返回窗口外沿颜色。
// 普通 Border token 在深色窗口上几乎与底色重合；与正文色轻微混合后，
// 两种主题下都能看出窗口边界，又不会像纯高亮描边那样抢内容焦点。
func windowShellOutline(tk *theme.Tokens) ui.Color {
	return tk.Border.Mix(tk.Text, 0.14)
}

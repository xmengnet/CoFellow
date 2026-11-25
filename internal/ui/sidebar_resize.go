package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 侧栏拖拽调宽（P0-2），规格见 docs/ui/ui-shell-spec.md §9 与
// docs/ui-reference/01-app-shell.md §6.1–6.3：
//   - 命中区 4px 全高（原版 w-1），指示线 2px 圆角（w-0.5），默认不显色，
//     hover / 聚焦 / 拖动时显色，上下端点内缩 12px；
//   - 宽度约束 min=264、max=容器 50%（再按 SidebarMaxWidth 收敛）；
//   - ←/→ 步进 16px，Home 回 264，End 到上限；
//   - 双击复位 264 是原版没有的行为（同文档 §6.2），这里作为桌面端增强。
const (
	sidebarResizeHitWidth  float32 = 4
	sidebarResizeLineWidth float32 = 2
	sidebarResizeLineInset float32 = 12
	sidebarResizeKeyStep   float32 = 16
)

// sidebarWidthLimits 返回当前窗口宽度下侧栏允许的 [min, max]。
// 原版 clampWorkspaceSidebarWidth：min=264、max=容器 50%；窗口极宽时按
// SidebarMaxWidth 收敛，避免侧栏吞掉会话列（见 shell.go 常量注释）。
func sidebarWidthLimits(windowWidth float32) (lo, hi float32) {
	lo = SidebarDefaultWidth
	hi = min(SidebarMaxWidth, windowWidth*0.5)
	if hi < lo {
		hi = lo
	}
	return lo, hi
}

// clampSidebarWidth 把宽度夹到当前窗口允许的区间。
func clampSidebarWidth(width, windowWidth float32) float32 {
	lo, hi := sidebarWidthLimits(windowWidth)
	return min(max(width, lo), hi)
}

// sidebarWidth 渲染用宽度：收起为 0；窗口变窄时按上限收敛，但不改写用户偏好值，
// 这样窗口重新变宽后侧栏能回到用户拖出的宽度。
func (app *ChatApp) sidebarWidth(c *ui.Context) float32 {
	if !app.SidebarOpen || app.SidebarWidth <= 0 {
		return 0
	}
	w, _ := c.Size()
	return clampSidebarWidth(app.SidebarWidth, w)
}

// setSidebarWidth 是 SidebarWidth 的唯一写入口，负责夹取与拖拽瞬时量清理。
func (app *ChatApp) setSidebarWidth(width, windowWidth float32) {
	app.SidebarWidth = clampSidebarWidth(width, windowWidth)
}

// dragSidebar 处理一帧拖拽位移。指针拖过上下限后，多走的那段距离记在
// sidebarOvershoot 里；回拖时先抵消它把手才动，避免边界处抖动。
// 与 mygo ui.Split 的 splitOvershoot 处理一致（ui/split.go:217-260）。
func (app *ChatApp) dragSidebar(dx, windowWidth float32) {
	if dx == 0 {
		return
	}
	lo, hi := sidebarWidthLimits(windowWidth)
	base := min(max(app.SidebarWidth, lo), hi)
	want := base + dx + app.sidebarOvershoot
	got := min(max(want, lo), hi)
	app.sidebarOvershoot = want - got
	app.SidebarWidth = got
}

// nudgeSidebar 是键盘步进：不受越界记账影响，直接按当前渲染宽度移动。
func (app *ChatApp) nudgeSidebar(step, windowWidth float32) {
	if app.SidebarWidth <= 0 {
		return
	}
	app.sidebarOvershoot = 0
	app.setSidebarWidth(app.SidebarWidth+step, windowWidth)
}

// sidebarResizeHandle 渲染侧栏右缘的拖拽把手。
// 用 Absolute 覆盖在侧栏最后 4px 上而不是另起一列：这样会话列起点仍严格等于
// 侧栏宽度，顶栏品牌区、消息列宽度换算和终端列数都不需要额外扣减。
func (app *ChatApp) sidebarResizeHandle(c *ui.Context) {
	tk := theme.TokensOf(c)
	winW, _ := c.Size()

	handle := ui.Box(c).Absolute().Right(0).Top(0).Bottom(0).Width(sidebarResizeHitWidth).
		Cursor(ui.CursorResizeEW).Focusable().Role(ui.RoleSplitter).Label("Resize sidebar")

	if dx, _, held := handle.Dragged(); held {
		app.sidebarDragging = true
		app.dragSidebar(dx, winW)
	} else if app.sidebarDragging {
		app.sidebarDragging, app.sidebarOvershoot = false, 0
	}

	// 双击复位到默认 264（原版无此行为，见 docs/ui-reference/01-app-shell.md §6.2）。
	if handle.DoubleClicked() {
		app.sidebarOvershoot = 0
		app.setSidebarWidth(SidebarDefaultWidth, winW)
	}

	// 键盘调节：指针拖动之外的无障碍入口，步进与原版一致（§6.3）。
	if handle.Shortcut(0, ui.KeyLeft) {
		app.nudgeSidebar(-sidebarResizeKeyStep, winW)
	}
	if handle.Shortcut(0, ui.KeyRight) {
		app.nudgeSidebar(sidebarResizeKeyStep, winW)
	}
	if handle.Shortcut(0, ui.KeyHome) {
		app.nudgeSidebar(SidebarDefaultWidth-app.SidebarWidth, winW)
	}
	if handle.Shortcut(0, ui.KeyEnd) {
		_, hi := sidebarWidthLimits(winW)
		app.nudgeSidebar(hi-app.SidebarWidth, winW)
	}

	// 指示线只在 hover / 聚焦 / 拖动时出现，避免常驻一条分割线。
	active := app.sidebarDragging || handle.Hovered() || handle.FocusVisible()
	handle.Draw(func(p *ui.Painter, r ui.Rect) {
		if !active {
			return
		}
		h := r.H - sidebarResizeLineInset*2
		if h <= 0 {
			return
		}
		line := ui.Rect{
			X: r.X + (r.W-sidebarResizeLineWidth)/2,
			Y: r.Y + sidebarResizeLineInset,
			W: sidebarResizeLineWidth,
			H: h,
		}
		p.Fill(line, tk.Blue, sidebarResizeLineWidth/2)
	})
}

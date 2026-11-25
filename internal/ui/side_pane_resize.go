package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 右侧面板拖拽调宽，规格见 docs/ui/ui-shell-spec.md §15 与
// docs/ui-reference/05-side-pane.md §1.2（原版 minSize 240px、maxSize 100%）。
//
// 与左侧栏（sidebar_resize.go）保持同一套交互契约，差别只有把手方位：
//   - 命中区 4px 全高贴在面板**左缘**（左侧栏是右缘），指示线 2px 圆角、
//     上下端点内缩 12px，默认不显色，hover / 聚焦 / 拖动时显色；
//   - 宽度约束 min=240、max=窗口宽 − 左侧栏 − 会话列最小 360px；
//   - ←/→ 步进 16px（左键变宽、右键变窄，方向跟随把手），Home 回 420，End 到上限；
//   - 双击复位 420；越界距离记在 sidePaneOvershoot，回拖时先抵消再移动。
const (
	sidePaneResizeHitWidth  float32 = 4
	sidePaneResizeLineWidth float32 = 2
	sidePaneResizeLineInset float32 = 12
	sidePaneResizeKeyStep   float32 = 16
)

// sidePaneWidthLimits 返回当前窗口宽度下右侧面板允许的 [min, max]。
// 上限必须给会话列留出 ConversationMinWidth，否则拖到满宽会把消息列压没；
// 窗口本身很窄时按下限收敛，宁可挤会话列也不让面板小于 240。
func sidePaneWidthLimits(windowWidth, sidebarWidth float32) (lo, hi float32) {
	lo = SidePaneMinWidth
	hi = windowWidth - sidebarWidth - ConversationMinWidth
	if hi < lo {
		hi = lo
	}
	return lo, hi
}

// clampSidePaneWidth 把宽度夹到当前窗口允许的区间。
func clampSidePaneWidth(width, windowWidth, sidebarWidth float32) float32 {
	lo, hi := sidePaneWidthLimits(windowWidth, sidebarWidth)
	return min(max(width, lo), hi)
}

// sidePaneWidth 渲染用宽度：收起为 0；窗口变窄时按上限收敛渲染宽度，
// 但不改写用户偏好值（preferred SidePaneWidth 保留，窗口变宽后回到原值）。
func (app *ChatApp) sidePaneWidth(c *ui.Context) float32 {
	if !app.SidePaneOpen || app.SidePaneWidth <= 0 {
		return 0
	}
	w, _ := c.Size()
	return clampSidePaneWidth(app.SidePaneWidth, w, app.sidebarWidth(c))
}

// setSidePaneWidth 是 SidePaneWidth 的唯一写入口（拖拽暂存量除外），
// 负责夹取与拖拽瞬时量清理。
func (app *ChatApp) setSidePaneWidth(width, windowWidth, sidebarWidth float32) {
	app.SidePaneWidth = clampSidePaneWidth(width, windowWidth, sidebarWidth)
}

// dragSidePane 处理一帧拖拽位移。把手在面板左缘，所以指针向左（dx<0）面板变宽、
// 向右变窄。指针拖过宽度上下限后，多走的那段距离记在 sidePaneOvershoot 里；
// 回拖时先抵消它把手才动，避免边界处抖动（与 sidebarOvershoot 同一套处理）。
func (app *ChatApp) dragSidePane(dx, windowWidth, sidebarWidth float32) {
	if dx == 0 {
		return
	}
	lo, hi := sidePaneWidthLimits(windowWidth, sidebarWidth)
	base := min(max(app.SidePaneWidth, lo), hi)
	want := base - dx + app.sidePaneOvershoot
	got := min(max(want, lo), hi)
	app.sidePaneOvershoot = want - got
	app.SidePaneWidth = got
}

// nudgeSidePane 是键盘步进：不受越界记账影响，直接按当前偏好宽度移动。
func (app *ChatApp) nudgeSidePane(step, windowWidth, sidebarWidth float32) {
	if app.SidePaneWidth <= 0 {
		return
	}
	app.sidePaneOvershoot = 0
	app.setSidePaneWidth(app.SidePaneWidth+step, windowWidth, sidebarWidth)
}

// sidePaneResizeHandle 渲染面板左缘的 4px 拖拽把手。
// 与左侧栏同一做法：Absolute 覆盖在面板左缘上而不是另起一列，这样
// 会话列右边界仍严格等于「面板起点」，消息列与终端列数换算不需要额外扣减。
func (app *ChatApp) sidePaneResizeHandle(c *ui.Context) {
	tk := theme.TokensOf(c)
	winW, _ := c.Size()
	sidebarW := app.sidebarWidth(c)

	handle := ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).Width(sidePaneResizeHitWidth).
		Cursor(ui.CursorResizeEW).Focusable().Role(ui.RoleSplitter).Label("Resize side pane")

	if dx, _, held := handle.Dragged(); held {
		app.sidePaneDragging = true
		app.dragSidePane(dx, winW, sidebarW)
	} else if app.sidePaneDragging {
		app.sidePaneDragging, app.sidePaneOvershoot = false, 0
	}

	if handle.DoubleClicked() {
		app.sidePaneOvershoot = 0
		app.setSidePaneWidth(SidePaneDefaultWidth, winW, sidebarW)
	}

	// 键盘调节：← 变宽、→ 变窄（方向与面板在窗口右侧的位置一致）。
	if handle.Shortcut(0, ui.KeyLeft) {
		app.nudgeSidePane(sidePaneResizeKeyStep, winW, sidebarW)
	}
	if handle.Shortcut(0, ui.KeyRight) {
		app.nudgeSidePane(-sidePaneResizeKeyStep, winW, sidebarW)
	}
	if handle.Shortcut(0, ui.KeyHome) {
		app.nudgeSidePane(SidePaneDefaultWidth-app.SidePaneWidth, winW, sidebarW)
	}
	if handle.Shortcut(0, ui.KeyEnd) {
		_, hi := sidePaneWidthLimits(winW, sidebarW)
		app.nudgeSidePane(hi-app.SidePaneWidth, winW, sidebarW)
	}

	// 指示线只在 hover / 聚焦 / 拖动时出现，位置对齐左缘。
	active := app.sidePaneDragging || handle.Hovered() || handle.FocusVisible()
	handle.Draw(func(p *ui.Painter, r ui.Rect) {
		if !active {
			return
		}
		h := r.H - sidePaneResizeLineInset*2
		if h <= 0 {
			return
		}
		line := ui.Rect{
			X: r.X + (r.W-sidePaneResizeLineWidth)/2,
			Y: r.Y + sidePaneResizeLineInset,
			W: sidePaneResizeLineWidth,
			H: h,
		}
		p.Fill(line, tk.Blue, sidePaneResizeLineWidth/2)
	})
}

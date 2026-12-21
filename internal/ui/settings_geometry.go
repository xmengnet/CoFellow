package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// 设置弹窗几何（规格见 docs/config/settings-spec.md §10）。
//
// 旧实现用「窗口 92% × 88%，夹在 720…1180 / 820」：
//   - 1920×1200 上只占中间 920×720，四周大片空背景；
//   - 900×620 上 92% 已小于 min 720，被 min 顶到贴边，反而成了「固定大小」。
//
// 现在按窗口真实尺寸推导，再把结果夹进「不超过窗口、四周留 32px 背景」的区间，
// 并允许用户拖右缘/下缘调整。
const (
	settingsPanelWindowRatio float32 = 0.9 // 面板占窗口的比例
	settingsPanelWindowInset float32 = 32  // 面板四周至少留给背景的距离

	settingsPanelMinWidth  float32 = 720
	settingsPanelMinHeight float32 = 520
	// 宽高上限只用于超大窗口收敛：4K 上铺满 3840 会让内容列宽到无法阅读。
	settingsPanelPreferredMaxW float32 = 1600
	settingsPanelPreferredMaxH float32 = 1080

	settingsPanelResizeHit      float32 = 6
	settingsPanelResizeFocusLen float32 = 24
)

// settingsPanelSize 推导当前窗口下弹窗的目标尺寸。
func settingsPanelSize(windowWidth, windowHeight float32) (width, height float32) {
	return panelSpan(windowWidth*settingsPanelWindowRatio, settingsPanelMinWidth,
			settingsPanelPreferredMaxW, windowWidth),
		panelSpan(windowHeight*settingsPanelWindowRatio, settingsPanelMinHeight,
			settingsPanelPreferredMaxH, windowHeight)
}

// panelSpanLimits 返回某个轴向上允许的 [min, max]：上限取「预设上限」与
// 「窗口减去两侧留白」中的较小者；窗口比下限还小时整段退化到窗口尺寸。
func panelSpanLimits(minimum, preferredMax, windowSpan float32) (lo, hi float32) {
	room := windowSpan - settingsPanelWindowInset*2
	if windowSpan > 0 && room < minimum {
		// 窗口本身就放不下：让面板=窗口，宁可放弃留白也不越界。
		return windowSpan, windowSpan
	}
	lo = minimum
	hi = min(preferredMax, room)
	if hi < lo {
		hi = lo
	}
	return lo, hi
}

// panelSpan 把一个长度夹进 [lo, hi]。
func panelSpan(value, minimum, preferredMax, windowSpan float32) float32 {
	lo, hi := panelSpanLimits(minimum, preferredMax, windowSpan)
	return min(max(value, lo), hi)
}

// settingsPanelSpan 返回本帧实际使用的宽高：拖过就用拖拽值（再夹一次，
// 防止拖完又缩小窗口导致面板超出），否则按窗口推导。
func (app *ChatApp) settingsPanelSpan(c *ui.Context) (width, height float32) {
	winW, winH := c.Size()
	width, height = settingsPanelSize(winW, winH)
	if app.SettingsPanelWidth > 0 {
		width = panelSpan(app.SettingsPanelWidth, settingsPanelMinWidth, settingsPanelPreferredMaxW, winW)
	}
	if app.SettingsPanelHeight > 0 {
		height = panelSpan(app.SettingsPanelHeight, settingsPanelMinHeight, settingsPanelPreferredMaxH, winH)
	}
	return width, height
}

// settingsPanelDragState 记录面板拖拽的越界记账：指针拖过边界后多走的距离记在
// overshoot 里，回拖时先抵消它，避免边界处抖动（与 sidebar_resize 同一套处理）。
type settingsPanelDragState struct {
	widthDragging   bool
	heightDragging  bool
	widthOvershoot  float32
	heightOvershoot float32
}

// dragSettingsPanelWidth / dragSettingsPanelHeight 处理一帧拖拽位移。
// 拖拽起点取当前渲染宽度：用户第一次拖动时 SettingsPanelWidth 还是 0，
// 直接用 0 当基线会让面板先跳到最小值再跟手。
func (app *ChatApp) dragSettingsPanelWidth(dx, windowWidth float32) {
	if dx == 0 {
		return
	}
	lo, hi := panelSpanLimits(settingsPanelMinWidth, settingsPanelPreferredMaxW, windowWidth)
	base, _ := settingsPanelSize(windowWidth, 0)
	if app.SettingsPanelWidth > 0 {
		base = min(max(app.SettingsPanelWidth, lo), hi)
	}
	st := &app.settingsPanelDrag
	want := base + dx + st.widthOvershoot
	got := min(max(want, lo), hi)
	st.widthOvershoot = want - got
	app.SettingsPanelWidth = got
}

func (app *ChatApp) dragSettingsPanelHeight(dy, windowHeight float32) {
	if dy == 0 {
		return
	}
	lo, hi := panelSpanLimits(settingsPanelMinHeight, settingsPanelPreferredMaxH, windowHeight)
	base := func() float32 { _, h := settingsPanelSize(0, windowHeight); return h }()
	if app.SettingsPanelHeight > 0 {
		base = min(max(app.SettingsPanelHeight, lo), hi)
	}
	st := &app.settingsPanelDrag
	want := base + dy + st.heightOvershoot
	got := min(max(want, lo), hi)
	st.heightOvershoot = want - got
	app.SettingsPanelHeight = got
}

// resetSettingsPanelSize 把尺寸交回窗口推导。
func (app *ChatApp) resetSettingsPanelSize() {
	app.SettingsPanelWidth, app.SettingsPanelHeight = 0, 0
	app.settingsPanelDrag.widthOvershoot, app.settingsPanelDrag.heightOvershoot = 0, 0
}

// settingsPanelResizeHandles 在面板右缘与下缘画拖拽把手。
//
// 必须在面板自己的 Children 回调里调用：Absolute 元素按创建时的 parent 决定所属，
// 建在外面再挂进来不会生效。把手覆盖在面板边缘最后 6px，不占布局，
// 内容列宽度仍严格等于面板宽度。
func (app *ChatApp) settingsPanelResizeHandles(c *ui.Context, tk *theme.Tokens) {
	windowWidth, windowHeight := c.Size()

	right := ui.Box(c).Absolute().Right(0).Top(0).Bottom(0).Width(settingsPanelResizeHit).
		Cursor(ui.CursorResizeEW).Focusable().Role(ui.RoleSplitter).Label(locales.SettingsGeometryResizeWidth())
	if dx, _, held := right.Dragged(); held {
		app.settingsPanelDrag.widthDragging = true
		app.dragSettingsPanelWidth(dx, windowWidth)
	} else if app.settingsPanelDrag.widthDragging {
		app.settingsPanelDrag.widthDragging = false
		app.settingsPanelDrag.widthOvershoot = 0
	}
	if right.DoubleClicked() {
		app.resetSettingsPanelSize()
	}
	panelResizeIndicator(right, false, app.settingsPanelDrag.widthDragging, tk)

	bottom := ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(settingsPanelResizeHit).
		Cursor(ui.CursorResizeNS).Focusable().Role(ui.RoleSplitter).Label(locales.SettingsGeometryResizeHeight())
	if _, dy, held := bottom.Dragged(); held {
		app.settingsPanelDrag.heightDragging = true
		app.dragSettingsPanelHeight(dy, windowHeight)
	} else if app.settingsPanelDrag.heightDragging {
		app.settingsPanelDrag.heightDragging = false
		app.settingsPanelDrag.heightOvershoot = 0
	}
	if bottom.DoubleClicked() {
		app.resetSettingsPanelSize()
	}
	panelResizeIndicator(bottom, true, app.settingsPanelDrag.heightDragging, tk)
}

// panelResizeIndicator 画把手上的 2px 指示线（内缩，只在 hover / 聚焦 / 拖动时出现）。
// 常驻一条线会让面板边缘看起来是「双描边」。
func panelResizeIndicator(el ui.Element, horizontal, dragging bool, tk *theme.Tokens) {
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if !dragging && !el.Hovered() && !el.FocusVisible() {
			return
		}
		if horizontal {
			w := r.W - settingsPanelResizeFocusLen*2
			if w <= 0 {
				return
			}
			p.Fill(ui.Rect{X: r.X + settingsPanelResizeFocusLen, Y: r.Y + 1, W: w, H: 2}, tk.Blue, 1)
			return
		}
		h := r.H - settingsPanelResizeFocusLen*2
		if h <= 0 {
			return
		}
		p.Fill(ui.Rect{X: r.X + 1, Y: r.Y + settingsPanelResizeFocusLen, W: 2, H: h}, tk.Blue, 1)
	})
}

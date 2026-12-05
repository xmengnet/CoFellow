package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/session"
)

// 侧栏拖拽调宽（P0-2）回归：规格见 docs/ui/ui-shell-spec.md §9。
// 依据 docs/ui-reference/01-app-shell.md §6.1–6.3：命中区 4px、min 264、
// max=容器 50%（再按 SidebarMaxWidth 收敛）、←/→ 16px、Home/End。
// 双击复位 264 是原版没有的行为，按「桌面端增强」单独覆盖。

// sidebarHandleX 把手左边界：侧栏宽度 - 命中区 4px - 右侧 1px 边框
// （Absolute 相对父级 padding box，边框已被扣掉）。
func sidebarHandleX(sidebarWidth float32) float32 {
	return sidebarWidth - sidebarResizeHitWidth - 1
}

// findResizeHandle 渲染一帧并返回把手矩形；找不到即失败。
func findResizeHandle(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	r, ok := tt.Find("Resize sidebar")
	if !ok {
		t.Fatal("sidebar resize handle not found")
	}
	return r
}

// dragHandle 在把手上按住并横向拖动 dx（窗口坐标）。
func dragHandle(t *testing.T, tt *ui.Tester, h ui.Rect, dx float32) {
	t.Helper()
	y := h.Y + h.H/2
	tt.Press(h.X+h.W/2, y)
	tt.Move(h.X+h.W/2+dx, y)
	tt.Release(h.X+h.W/2+dx, y)
}

// TestSidebarResizeHandleGeometry 把手必须贴在侧栏右缘、宽 4px、全高。
func TestSidebarResizeHandleGeometry(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findResizeHandle(t, tt)
	if h.W != sidebarResizeHitWidth {
		t.Errorf("handle width = %v, want %v", h.W, sidebarResizeHitWidth)
	}
	if wantX := sidebarHandleX(SidebarDefaultWidth); h.X != wantX {
		t.Errorf("handle x = %v, want %v (sidebar right edge)", h.X, wantX)
	}
	if h.H != 800-HeaderHeight {
		t.Errorf("handle height = %v, want %v (full body height)", h.H, float32(800-HeaderHeight))
	}
}

// TestSidebarResizeDrag 向右拖 100px：宽度与顶栏/消息列同步跟随。
func TestSidebarResizeDrag(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findResizeHandle(t, tt)
	dragHandle(t, tt, h, 100)

	if want := SidebarDefaultWidth + 100; app.SidebarWidth != want {
		t.Fatalf("after dragging +100: width = %v, want %v", app.SidebarWidth, want)
	}
	// 布局必须真的跟着走：把手随右缘右移。
	h2 := findResizeHandle(t, tt)
	if wantX := sidebarHandleX(app.SidebarWidth); h2.X != wantX {
		t.Errorf("handle x = %v, want %v after resize", h2.X, wantX)
	}
}

// TestSidebarResizeClamps 上下限：264 与 min(480, 容器 50%)。
func TestSidebarResizeClamps(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 左拖越界：夹在 264（侧栏最小值）。
	h := findResizeHandle(t, tt)
	dragHandle(t, tt, h, -80)
	if app.SidebarWidth != SidebarDefaultWidth {
		t.Fatalf("dragging left below min: width = %v, want %v", app.SidebarWidth, SidebarDefaultWidth)
	}

	// 右拖越界：夹在 SidebarMaxWidth（1180 的 50% = 590 > 480）。
	h = findResizeHandle(t, tt)
	dragHandle(t, tt, h, 400)
	if app.SidebarWidth != SidebarMaxWidth {
		t.Fatalf("dragging right past max: width = %v, want %v", app.SidebarWidth, SidebarMaxWidth)
	}
}

// TestSidebarResizeOvershoot 越界后回拖：先抵消越界距离，把手才跟着动。
func TestSidebarResizeOvershoot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findResizeHandle(t, tt)
	y := h.Y + h.H/2
	x := h.X + h.W/2
	tt.Press(x, y)

	// 往左拖过最小值 100px：宽度不动，越界量记账。
	tt.Move(x-100, y)
	if app.SidebarWidth != SidebarDefaultWidth {
		t.Fatalf("width = %v, want %v at min", app.SidebarWidth, SidebarDefaultWidth)
	}
	// 回拖 50px 仍在越界区间内：宽度依然不动。
	tt.Move(x-50, y)
	if app.SidebarWidth != SidebarDefaultWidth {
		t.Fatalf("回拖 50px 未抵消越界：width = %v, want %v", app.SidebarWidth, SidebarDefaultWidth)
	}
	// 再回拖 100px（越过原点 50px）：宽度只增加 50px，而不是 150px。
	tt.Move(x+50, y)
	if want := SidebarDefaultWidth + 50; app.SidebarWidth != want {
		t.Fatalf("回到把手后 width = %v, want %v", app.SidebarWidth, want)
	}
	tt.Release(x+50, y)
}

// TestSidebarResizeDoubleClickReset 双击把手复位 264（原版无此行为，增强项）。
func TestSidebarResizeDoubleClickReset(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarWidth = 400
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findResizeHandle(t, tt)
	x, y := h.X+h.W/2, h.Y+h.H/2
	tt.Press(x, y)
	tt.Release(x, y)
	tt.Press(x, y)
	tt.Release(x, y)
	tt.Frame()

	if app.SidebarWidth != SidebarDefaultWidth {
		t.Fatalf("double click reset: width = %v, want %v", app.SidebarWidth, SidebarDefaultWidth)
	}
}

// TestSidebarResizeKeyboard 聚焦把手后 ←/→ ±16、Home 264、End 上限。
func TestSidebarResizeKeyboard(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 点一下把手取得键盘焦点（点击本身不改变宽度）。
	h := findResizeHandle(t, tt)
	x, y := h.X+h.W/2, h.Y+h.H/2
	tt.Press(x, y)
	tt.Release(x, y)
	tt.Frame()

	tt.Key(0, ui.KeyRight)
	if want := SidebarDefaultWidth + sidebarResizeKeyStep; app.SidebarWidth != want {
		t.Fatalf("ArrowRight: width = %v, want %v", app.SidebarWidth, want)
	}
	tt.Key(0, ui.KeyLeft)
	if app.SidebarWidth != SidebarDefaultWidth {
		t.Fatalf("ArrowLeft: width = %v, want %v", app.SidebarWidth, SidebarDefaultWidth)
	}
	tt.Key(0, ui.KeyEnd)
	if app.SidebarWidth != SidebarMaxWidth {
		t.Fatalf("End: width = %v, want %v", app.SidebarWidth, SidebarMaxWidth)
	}
	tt.Key(0, ui.KeyHome)
	if app.SidebarWidth != SidebarDefaultWidth {
		t.Fatalf("Home: width = %v, want %v", app.SidebarWidth, SidebarDefaultWidth)
	}
}

// TestSidebarResizeHiddenWhenCollapsed 收起侧栏时把手不渲染，重新展开恢复宽度。
func TestSidebarResizeHiddenWhenCollapsed(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarWidth = 360
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	findResizeHandle(t, tt)

	app.SidebarOpen = false
	tt.Frame()
	if _, ok := tt.Find("Resize sidebar"); ok {
		t.Fatal("resize handle must not render while the sidebar is collapsed")
	}

	app.SidebarOpen = true
	tt.Frame()
	h := findResizeHandle(t, tt)
	if wantX := sidebarHandleX(360); h.X != wantX {
		t.Fatalf("restored handle x = %v, want %v", h.X, wantX)
	}
}

// TestSidebarWidthClampHelpers 纯函数：窗口变窄按上限收敛，但不改写用户偏好。
func TestSidebarWidthClampHelpers(t *testing.T) {
	cases := []struct{ width, window, want float32 }{
		{200, 1180, SidebarDefaultWidth}, // 低于最小值
		{600, 1180, SidebarMaxWidth},     // 高于 SidebarMaxWidth
		{480, 600, 300},                  // 容器 50% 上限
		{264, 1180, SidebarDefaultWidth}, // 默认值原样
		{300, 400, SidebarDefaultWidth},  // 容器极窄时仍保底 264
	}
	for _, c := range cases {
		if got := clampSidebarWidth(c.width, c.window); got != c.want {
			t.Errorf("clampSidebarWidth(%v, %v) = %v, want %v", c.width, c.window, got, c.want)
		}
	}

	// 窗口变窄只影响渲染宽度，不改写用户偏好。
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarWidth = 480
	tt := ui.NewTesterWith(app.View, 600, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	h := findResizeHandle(t, tt)
	if wantX := sidebarHandleX(300); h.X != wantX {
		t.Errorf("narrow window handle x = %v, want %v", h.X, wantX)
	}
	if app.SidebarWidth != 480 {
		t.Errorf("narrow window must not rewrite the preferred width, got %v", app.SidebarWidth)
	}
}

// TestSidebarResizeIndicatorOnHover 指示线默认不画，hover 时出现（2px 蓝色圆角线）。
func TestSidebarResizeIndicatorOnHover(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findResizeHandle(t, tt)
	// 指示线横向居中于 4px 命中区，纵向内缩 12px。
	sx := int(h.X + (h.W-sidebarResizeLineWidth)/2)
	sy := int(h.Y + sidebarResizeLineInset + 40)

	before := tt.Image()
	p0 := before.RGBAAt(sx, sy)

	tt.Move(h.X+h.W/2, h.Y+h.H/2)
	tt.Frame()

	after := tt.Image()
	p1 := after.RGBAAt(sx, sy)
	if p0 == p1 {
		t.Fatalf("hover indicator not painted: pixel at (%d,%d) unchanged %v", sx, sy, p0)
	}
	if p1.B <= p1.R {
		t.Errorf("hover indicator should be the blue resize line, got %v", p1)
	}
}

// TestSidebarResizeSnapshot 导出拖宽 + hover 指示线的视觉快照，便于人工验收。
func TestSidebarResizeSnapshot(t *testing.T) {
	tmpDir := t.TempDir()
	sessStore, err := session.NewSessionStore(tmpDir)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	s, _ := sessStore.CreateSession(".", "侧栏拖拽调宽视觉验收")
	if s != nil {
		_ = sessStore.SaveSession(s)
	}

	app := NewChatApp(nil, sessStore, nil, nil)
	app.CurrentSession = s
	app.SidebarWidth = 380

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findResizeHandle(t, tt)
	// 指针停在把手上：导出时应看到 2px 蓝色指示线。
	tt.Move(h.X+h.W/2, h.Y+h.H/2)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil image")
	}
	out := filepath.Join(os.TempDir(), "cofellow_sidebar_resized.png")
	savePNG(t, out, img)
	t.Logf("侧栏拖拽快照: %s", out)
}

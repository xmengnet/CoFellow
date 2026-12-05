package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/session"
)

// 右侧面板拖拽调宽回归：规格见 docs/ui/ui-shell-spec.md §15。
// 依据 docs/ui-reference/05-side-pane.md §1.2（minSize 240px、maxSize 100%，
// 本项目收敛为「给会话列留 360px」）。把手贴面板左缘，向左拖变宽。

// sidePaneHandleX 把手左边界：窗口宽 − 面板渲染宽度 + 左缘 1px 边框。
// Absolute 相对父级 padding box，而面板的 BorderWidth(0,0,0,1) 已占掉最左 1px。
func sidePaneHandleX(winW, paneW float32) float32 {
	return winW - paneW + 1
}

func findSidePaneHandle(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	r, ok := tt.Find("Resize side pane")
	if !ok {
		t.Fatal("side pane resize handle not found")
	}
	return r
}

func dragSidePaneHandle(t *testing.T, tt *ui.Tester, h ui.Rect, dx float32) {
	t.Helper()
	y := h.Y + h.H/2
	tt.Press(h.X+h.W/2, y)
	tt.Move(h.X+h.W/2+dx, y)
	tt.Release(h.X+h.W/2+dx, y)
}

// TestSidePaneResizeHandleGeometry 把手贴面板左缘、宽 4px、全高。
func TestSidePaneResizeHandleGeometry(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findSidePaneHandle(t, tt)
	if h.W != sidePaneResizeHitWidth {
		t.Errorf("handle width = %v, want %v", h.W, sidePaneResizeHitWidth)
	}
	if wantX := sidePaneHandleX(winW, SidePaneDefaultWidth); h.X != wantX {
		t.Errorf("handle x = %v, want %v (side pane left edge)", h.X, wantX)
	}
	if h.H != winH-HeaderHeight {
		t.Errorf("handle height = %v, want %v (full body height)", h.H, float32(winH-HeaderHeight))
	}
}

// TestSidePaneResizeDrag 向左拖 100px：面板变宽，会话列同步让位。
func TestSidePaneResizeDrag(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findSidePaneHandle(t, tt)
	dragSidePaneHandle(t, tt, h, -100)

	if want := SidePaneDefaultWidth + 100; app.SidePaneWidth != want {
		t.Fatalf("after dragging left 100: width = %v, want %v", app.SidePaneWidth, want)
	}
	// 布局必须真的跟着走：把手随左缘左移。
	h2 := findSidePaneHandle(t, tt)
	if wantX := sidePaneHandleX(winW, app.SidePaneWidth); h2.X != wantX {
		t.Errorf("handle x = %v, want %v after resize", h2.X, wantX)
	}
}

// TestSidePaneResizeClamps 上下限：240 与「窗口 − 侧栏 − 会话列 360」。
func TestSidePaneResizeClamps(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 右拖越界：夹在 240（面板最小值）。
	h := findSidePaneHandle(t, tt)
	dragSidePaneHandle(t, tt, h, 400)
	if app.SidePaneWidth != SidePaneMinWidth {
		t.Fatalf("dragging right below min: width = %v, want %v", app.SidePaneWidth, SidePaneMinWidth)
	}

	// 左拖越界：夹在 1180 − 264(侧栏) − 360(会话列最小) = 556。
	h = findSidePaneHandle(t, tt)
	dragSidePaneHandle(t, tt, h, -400)
	wantMax := float32(winW) - SidebarDefaultWidth - ConversationMinWidth
	if app.SidePaneWidth != wantMax {
		t.Fatalf("dragging left past max: width = %v, want %v", app.SidePaneWidth, wantMax)
	}
}

// TestSidePaneResizeOvershoot 越界后回拖：先抵消越界距离，把手才跟着动。
func TestSidePaneResizeOvershoot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	// 从最小值起步，往右拖才会立刻撞上限。
	app.SidePaneWidth = SidePaneMinWidth
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findSidePaneHandle(t, tt)
	x, y := h.X+h.W/2, h.Y+h.H/2
	tt.Press(x, y)

	// 往右拖过最小值 100px：宽度不动，越界量记账。
	tt.Move(x+100, y)
	if app.SidePaneWidth != SidePaneMinWidth {
		t.Fatalf("width = %v, want %v at min", app.SidePaneWidth, SidePaneMinWidth)
	}
	// 回拖 50px 仍在越界区间内：宽度依然不动。
	tt.Move(x+50, y)
	if app.SidePaneWidth != SidePaneMinWidth {
		t.Fatalf("回拖 50px 未抵消越界：width = %v, want %v", app.SidePaneWidth, SidePaneMinWidth)
	}
	// 再向左越过原点 50px：只变宽 50px，而不是 150px。
	tt.Move(x-50, y)
	if want := SidePaneMinWidth + 50; app.SidePaneWidth != want {
		t.Fatalf("回到把手后 width = %v, want %v", app.SidePaneWidth, want)
	}
	tt.Release(x-50, y)
}

// TestSidePaneResizeDoubleClickReset 双击把手复位到默认 420。
func TestSidePaneResizeDoubleClickReset(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	app.SidePaneWidth = 320
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findSidePaneHandle(t, tt)
	x, y := h.X+h.W/2, h.Y+h.H/2
	tt.Press(x, y)
	tt.Release(x, y)
	tt.Press(x, y)
	tt.Release(x, y)
	tt.Frame()

	if app.SidePaneWidth != SidePaneDefaultWidth {
		t.Fatalf("double click reset: width = %v, want %v", app.SidePaneWidth, SidePaneDefaultWidth)
	}
}

// TestSidePaneResizeKeyboard 聚焦把手后 ← 变宽、→ 变窄、Home 复位、End 到上限。
func TestSidePaneResizeKeyboard(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findSidePaneHandle(t, tt)
	x, y := h.X+h.W/2, h.Y+h.H/2
	tt.Press(x, y)
	tt.Release(x, y)
	tt.Frame()

	tt.Key(0, ui.KeyLeft)
	if want := SidePaneDefaultWidth + sidePaneResizeKeyStep; app.SidePaneWidth != want {
		t.Fatalf("ArrowLeft: width = %v, want %v", app.SidePaneWidth, want)
	}
	tt.Key(0, ui.KeyRight)
	if app.SidePaneWidth != SidePaneDefaultWidth {
		t.Fatalf("ArrowRight: width = %v, want %v", app.SidePaneWidth, SidePaneDefaultWidth)
	}
	tt.Key(0, ui.KeyEnd)
	wantMax := float32(1180) - SidebarDefaultWidth - ConversationMinWidth
	if app.SidePaneWidth != wantMax {
		t.Fatalf("End: width = %v, want %v", app.SidePaneWidth, wantMax)
	}
	tt.Key(0, ui.KeyHome)
	if app.SidePaneWidth != SidePaneDefaultWidth {
		t.Fatalf("Home: width = %v, want %v", app.SidePaneWidth, SidePaneDefaultWidth)
	}
}

// TestSidePaneResizeHiddenWhenClosed 收起时把手不渲染，重新展开恢复用户宽度。
func TestSidePaneResizeHiddenWhenClosed(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	app.SidePaneWidth = 360
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	findSidePaneHandle(t, tt)

	app.CloseSidePane()
	tt.Frame()
	if _, ok := tt.Find("Resize side pane"); ok {
		t.Fatal("resize handle must not render while the side pane is closed")
	}

	app.OpenSidePane()
	tt.Frame()
	h := findSidePaneHandle(t, tt)
	if wantX := sidePaneHandleX(1180, 360); h.X != wantX {
		t.Fatalf("restored handle x = %v, want %v", h.X, wantX)
	}
}

// TestSidePaneWidthFeedsConversationColumn 面板变宽后消息列变窄，且终端列数同步。
func TestSidePaneWidthFeedsConversationColumn(t *testing.T) {
	const winW = 1180
	if got := conversationContentWidthOf(winW, SidebarDefaultWidth, 0); got <= 0 {
		t.Fatalf("content width without side pane = %v", got)
	}
	narrow := conversationContentWidthOf(winW, SidebarDefaultWidth, SidePaneDefaultWidth)
	wide := conversationContentWidthOf(winW, SidebarDefaultWidth, SidePaneMinWidth)
	if wide <= narrow {
		t.Fatalf("narrower side pane must widen the conversation column: %v vs %v", wide, narrow)
	}
}

// TestSidePaneWidthClampHelpers 纯函数：窗口变窄只收敛渲染宽度，不改写偏好。
func TestSidePaneWidthClampHelpers(t *testing.T) {
	cases := []struct{ width, window, sidebar, want float32 }{
		{200, 1180, 264, SidePaneMinWidth},     // 低于最小值
		{700, 1180, 264, 556},                  // 超过 1180−264−360
		{420, 1180, 264, 420},                  // 常规窗口原样
		{420, 800, 264, SidePaneMinWidth},      // 放不下会话列时按下限
		{SidePaneDefaultWidth, 1180, 264, 420}, // 默认值
		{556, 1180, 264, 556},                  // 恰好到上限
		{420, 960, 480, SidePaneMinWidth},      // 侧栏拖到上限时的极窄余量
	}
	for _, c := range cases {
		if got := clampSidePaneWidth(c.width, c.window, c.sidebar); got != c.want {
			t.Errorf("clampSidePaneWidth(%v, %v, %v) = %v, want %v", c.width, c.window, c.sidebar, got, c.want)
		}
	}

	// 窗口变窄只影响渲染宽度，不改写用户偏好（1000 窗口下上限 376）。
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	app.SidePaneWidth = 556
	tt := ui.NewTesterWith(app.View, 1000, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	want := float32(1000) - SidebarDefaultWidth - ConversationMinWidth
	h := findSidePaneHandle(t, tt)
	if wantX := sidePaneHandleX(1000, want); h.X != wantX {
		t.Errorf("narrow window handle x = %v, want %v", h.X, wantX)
	}
	if app.SidePaneWidth != 556 {
		t.Errorf("narrow window must not rewrite the preferred width, got %v", app.SidePaneWidth)
	}
}

// TestSidePaneResizeIndicatorOnHover 指示线默认不画，hover 时出现（2px 蓝色圆角线）。
func TestSidePaneResizeIndicatorOnHover(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findSidePaneHandle(t, tt)
	sx := int(h.X + (h.W-sidePaneResizeLineWidth)/2)
	sy := int(h.Y + sidePaneResizeLineInset + 40)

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

// TestSidePaneResizeSnapshot 导出拖宽后的视觉快照，便于人工验收。
func TestSidePaneResizeSnapshot(t *testing.T) {
	tmpDir := t.TempDir()
	sessStore, err := session.NewSessionStore(tmpDir)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}

	app := NewChatApp(nil, sessStore, nil, nil)
	app.SidePaneOpen = true
	app.OpenDiffTab("internal/ui/chat.go", "@@ -1 +1 @@\n-old\n+new")
	app.SidePaneWidth = 320

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	h := findSidePaneHandle(t, tt)
	tt.Move(h.X+h.W/2, h.Y+h.H/2)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil image")
	}
	out := filepath.Join(os.TempDir(), "cofellow_sidepane_resized.png")
	savePNG(t, out, img)
	t.Logf("右侧面板拖拽快照: %s", out)
}

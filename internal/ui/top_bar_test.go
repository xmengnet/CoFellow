package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestTopBarWindowControls 验证自绘窗口控制按钮把点击转发给注入的原生回调。
// 无边框窗口下这三个按钮是唯一的窗口操作入口，必须真的驱动窗口。
func TestTopBarWindowControls(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	var minimized, maximized, closed int
	app.OnMinimize = func() { minimized++ }
	app.OnMaximize = func() { maximized++ }
	app.OnClose = func() { closed++ }

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, label := range []string{"Minimize window", "Maximize window", "Close window"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("expected window control %q to be rendered", label)
		}
	}

	if err := tt.Click("Minimize window"); err != nil {
		t.Fatalf("failed to click minimize: %v", err)
	}
	if minimized != 1 {
		t.Errorf("expected OnMinimize called once, got %d", minimized)
	}

	if err := tt.Click("Maximize window"); err != nil {
		t.Fatalf("failed to click maximize: %v", err)
	}
	if maximized != 1 {
		t.Errorf("expected OnMaximize called once, got %d", maximized)
	}

	if err := tt.Click("Close window"); err != nil {
		t.Fatalf("failed to click close: %v", err)
	}
	if closed != 1 {
		t.Errorf("expected OnClose called once, got %d", closed)
	}
}

// TestTopBarTerminalDrawerToggle 验证第二个面板按钮切换底部终端抽屉。
func TestTopBarTerminalDrawerToggle(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if app.TerminalDrawerOpen {
		t.Fatalf("terminal drawer should start closed")
	}
	if _, ok := tt.Find("终端"); ok {
		t.Errorf("terminal drawer content must not render while closed")
	}

	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("failed to click terminal toggle: %v", err)
	}
	tt.Frame()

	if !app.TerminalDrawerOpen {
		t.Fatalf("expected TerminalDrawerOpen after click")
	}
	// 展开时必须真的起了一个 PTY 会话，而不是空壳抽屉。
	if len(app.Terminals) != 1 {
		t.Fatalf("expected one terminal session after opening the drawer, got %d", len(app.Terminals))
	}
	if _, ok := tt.Find("关闭终端面板"); !ok {
		t.Errorf("expected terminal drawer header to render when open")
	}

	// 再点一次收起（会话保留，再次展开仍然可用）
	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("failed to click terminal toggle again: %v", err)
	}
	tt.Frame()
	if app.TerminalDrawerOpen {
		t.Errorf("expected TerminalDrawerOpen to be false after second click")
	}
	if len(app.Terminals) != 1 {
		t.Errorf("closing the drawer must keep the session alive, got %d", len(app.Terminals))
	}
}

// TestTopBarDetailsPopover 验证第一个面板按钮打开线程/项目详情浮层。
func TestTopBarDetailsPopover(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("Toggle thread details"); !ok {
		t.Fatalf("expected details toggle to be rendered")
	}
	if _, ok := tt.Find("在文件管理器中打开"); ok {
		t.Errorf("details popover must not render while closed")
	}

	if err := tt.Click("Toggle thread details"); err != nil {
		t.Fatalf("failed to click details toggle: %v", err)
	}
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	if !app.DetailsOpen {
		t.Fatalf("expected DetailsOpen after click")
	}
	if _, ok := tt.Find("在文件管理器中打开"); !ok {
		t.Errorf("expected details popover rows to render when open")
	}
	if _, ok := tt.Find("初始化 Git 仓库"); !ok {
		t.Errorf("expected git row in details popover")
	}
}

// TestTopBarSingleRowLayout 验证顶栏是单行通栏：标题栏与 Header 合并后
// 品牌区与会话标题处于同一水平带，且品牌区宽度与侧栏宽度一致。
func TestTopBarSingleRowLayout(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarOpen = true
	app.SidebarWidth = SidebarDefaultWidth

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	brand, ok := tt.Find("Toggle sidebar")
	if !ok {
		t.Fatalf("expected sidebar toggle in top bar")
	}
	title, ok := tt.Find("New Task")
	if !ok {
		t.Fatalf("expected session title in top bar")
	}
	if brand.Y != title.Y && absF32(brand.Y-title.Y) > 8 {
		t.Errorf("brand and title should share one row: brand.y=%v title.y=%v", brand.Y, title.Y)
	}
	if brand.Y > HeaderHeight {
		t.Errorf("brand controls must sit inside the 48px top bar, got y=%v", brand.Y)
	}

	winBtn, ok := tt.Find("Close window")
	if !ok {
		t.Fatalf("expected close button in top bar")
	}
	if winBtn.Y > HeaderHeight {
		t.Errorf("window controls must sit inside the top bar, got y=%v", winBtn.Y)
	}
	if winBtn.X < 900 {
		t.Errorf("window controls must be at the right edge, got x=%v", winBtn.X)
	}
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// TestTopBarSnapshot 导出顶栏三种状态的快照，便于人工核对视觉。
func TestTopBarSnapshot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	// 1. 线程详情浮层展开
	app.DetailsOpen = true
	ttDetails := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttDetails.Frame()
	time.Sleep(30 * time.Millisecond)
	ttDetails.Frame()
	if img := ttDetails.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_topbar_details.png")
		savePNG(t, p, img)
		t.Logf("✨ Top bar details snapshot: %s", p)
	}
	app.DetailsOpen = false

	// 2. 底部终端抽屉展开
	app.TerminalDrawerOpen = true
	ttTerm := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttTerm.Frame()
	time.Sleep(30 * time.Millisecond)
	ttTerm.Frame()
	if img := ttTerm.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_topbar_terminal.png")
		savePNG(t, p, img)
		t.Logf("✨ Top bar terminal drawer snapshot: %s", p)
	}
	app.TerminalDrawerOpen = false

	// 3. 右侧面板启动页（ZCode「打开一个视面」清单）
	app.SidePaneOpen = true
	app.SidePaneTabs = nil
	app.ActiveSidePaneTabID = ""
	ttSurface := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttSurface.Frame()
	time.Sleep(30 * time.Millisecond)
	ttSurface.Frame()
	if img := ttSurface.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_sidepane_surface.png")
		savePNG(t, p, img)
		t.Logf("✨ Side pane surface snapshot: %s", p)
	}
}

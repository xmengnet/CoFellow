package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// TestAppearanceControlsRespondToClicks 验证外观分区的控件真的可点且立即生效：
//   - 步进器增减；
//   - 主题下拉能展开并写入草稿，且整窗明暗立刻切换（即时预览）。
func TestAppearanceControlsRespondToClicks(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionAppearance)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 外观页新增了浅色/深色两组主题网格，代码设置被推到下方：
	// 先在内容区滚动到底，真实窗口里也是这么操作的。
	tt.Scroll(700, 500, 0, 4000)
	tt.Frame()

	// 1. 代码字号 +1。
	app.mu.Lock()
	sizeBefore := app.SettingsDraft.Appearance.CodeFontSize
	app.mu.Unlock()
	if err := tt.Click("增大代码字号"); err != nil {
		t.Fatalf("click 增大代码字号: %v", err)
	}
	tt.Frame()
	app.mu.Lock()
	sizeAfter := app.SettingsDraft.Appearance.CodeFontSize
	app.mu.Unlock()
	if sizeAfter != sizeBefore+1 {
		t.Errorf("code font size = %d, want %d", sizeAfter, sizeBefore+1)
	}

	// 2. 界面缩放 +5%，并且即时作用到当前帧（c.Zoom）。
	// 缩放控件在页面顶部，先滚回去。
	tt.Scroll(700, 500, 0, -4000)
	tt.Frame()
	app.mu.Lock()
	scaleBefore := app.SettingsDraft.Appearance.UIScale
	app.mu.Unlock()
	if err := tt.Click("增大界面缩放"); err != nil {
		t.Fatalf("click 增大界面缩放: %v", err)
	}
	tt.Frame()
	app.mu.Lock()
	scaleAfter := app.SettingsDraft.Appearance.UIScale
	app.mu.Unlock()
	if scaleAfter != scaleBefore+5 {
		t.Errorf("ui scale = %d, want %d", scaleAfter, scaleBefore+5)
	}

	var renderedZoom float32
	probe := ui.NewTesterWith(func(c *ui.Context) {
		app.applyTheme(c)
		renderedZoom = c.Zoom()
	}, 400, 100, ui.TesterOptions{Dark: true})
	probe.Frame()
	if want := float32(scaleAfter) / 100; renderedZoom != want {
		t.Errorf("rendered zoom = %v, want %v (即时预览未生效)", renderedZoom, want)
	}

	// 3. 主题下拉：展开后选「浅色」，整窗明暗立即切换。
	if err := tt.Click("跟随系统"); err != nil {
		t.Fatalf("open theme select: %v", err)
	}
	tt.Frame()
	if err := tt.Click("浅色"); err != nil {
		t.Fatalf("choose 浅色: %v", err)
	}
	tt.Frame()
	app.mu.Lock()
	mode := app.SettingsDraft.Appearance.ThemeMode
	app.mu.Unlock()
	if mode != config.ThemeModeLight {
		t.Errorf("theme mode = %q, want light", mode)
	}

	var dark bool
	probe2 := ui.NewTesterWith(func(c *ui.Context) {
		app.applyTheme(c)
		dark = Tokens(c).Dark
	}, 400, 100, ui.TesterOptions{Dark: true})
	probe2.Frame()
	if dark {
		t.Error("theme select did not preview immediately: tokens still dark")
	}
}

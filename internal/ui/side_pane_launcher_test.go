package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestSidePanePlusOpensLauncher 覆盖顶栏 + 的行为：
// 点开的是「打开一个视面」启动页，而不是直接打开审查变更；已有页签保留。
func TestSidePanePlusOpensLauncher(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	app.OpenChangesTab()

	tt := ui.NewTesterWith(app.View, 1200, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("打开一个视面"); err != nil {
		t.Fatalf("click plus launcher: %v", err)
	}
	tt.Frame()

	if !tt.HasText("从下面选择一个面板，或直接从对话里的工具卡跳转过来。") {
		t.Fatalf("side pane launcher not rendered: %v", tt.Texts())
	}
	if len(app.SidePaneTabs) != 1 || app.SidePaneTabs[0].Kind != SidePaneTabChanges {
		t.Fatalf("launcher must not drop existing tabs: %+v", app.SidePaneTabs)
	}
}

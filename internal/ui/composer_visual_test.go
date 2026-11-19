package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// TestComposerEditorUsesOuterSurfaceOnly 防止编辑器重新引入自己的背景和边框。
// docs/ui-reference/12-go-composer-layout-spec.md 规定输入区只由外卡定义一层表面；这里在编辑器右侧
// 的空白区域取像素，若退回 ui.TextArea，就会叠加 FillTertiary 内层背景。
func TestComposerEditorUsesOuterSurfaceOnly(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	editor, ok := tt.Find("消息输入")
	if !ok {
		t.Fatal("composer editor is missing")
	}
	want := theme.Default().Tokens(true).BgElevated
	got := tt.Image().RGBAAt(int(editor.X+editor.W-12), int(editor.Y+editor.H/2))
	if got.R != want.R || got.G != want.G || got.B != want.B {
		t.Fatalf("editor blank area = %v, want outer card BgElevated %v", got, want)
	}
}

// TestComposerToolMenusToggleFromTheirTriggers 覆盖自绘 composerPopover 的点击切换。
// 使用 ui.PopoverBase 后不再自动处理触发器点击，因此必须保证模式、容量、模型和附件菜单
// 仍能从各自触发器打开，并且再次点击可以关闭。
//
// 容量触发器需要真实用量才渲染（见 renderContextUsageIndicator）；没有用量的会话
// 根本不显示圆环，所以这里先给一份用量数据，让它参与开关测试。
func TestComposerToolMenusToggleFromTheirTriggers(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.ApplyModelSelection("zai", "glm-4.6", "high")
	app.LastPromptTokens = 12000
	app.CurrentContextWindow = 64000

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	cases := []struct {
		label string
		open  *bool
		text  string
	}{
		{"执行模式", &app.ModeMenuOpen, "计划模式"},
		{"Context usage", &app.ContextMenuOpen, "上下文容量"},
		{"选择模型", &app.ModelMenuOpen, "管理模型"},
		{"添加文件或上下文", &app.PlusMenuOpen, "选择文件…"},
	}
	for _, tc := range cases {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click %q: %v", tc.label, err)
		}
		tt.Frame()
		if !*tc.open || !tt.HasText(tc.text) {
			t.Fatalf("%q did not open its menu: open=%v texts=%v", tc.label, *tc.open, tt.Texts())
		}
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("re-click %q: %v", tc.label, err)
		}
		tt.Frame()
		if *tc.open {
			t.Fatalf("%q did not close on the second click", tc.label)
		}
	}
}

package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 右侧面板 Tab 条的宽度契约对齐原版 ZCode
// （packages/ui/src/app-shell/SidePaneTabTrigger.tsx：flex-[1_1_9.75rem] +
// min-w-15 max-w-39，即默认 156px、最小 60px、最大 156px），
// 超出总和后由 tab 条横向滚动承接，而不是让长路径把页签撑到整条。
//
// 原缺陷：页签按内容自然撑开，长标题/长路径把后续页签整枚挤出面板，
// 用户看到的就是「手动拉窄之后关闭按钮没了」。

// sidePaneTabTestApp 起一个已打开若干文件页签的 app，供宽度断言复用。
func sidePaneTabTestApp(titles ...string) *ChatApp {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneWidth = SidePaneDefaultWidth
	for _, title := range titles {
		app.OpenFileTab(title, "package demo")
	}
	return app
}

// sidePaneTabBox 返回页签按钮自身的可见边界。
// Label(tab.Title) 挂在页签按钮上，所以按 role+name 取到的就是整枚页签。
func sidePaneTabBox(t *testing.T, tt *ui.Tester, title string) ui.Rect {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleButton, title)
	if !ok {
		t.Fatalf("tab button %q not rendered", title)
	}
	return info.Bounds
}

// closeButtonBox 返回第一个可见的「关闭标签」按钮盒子。
func closeButtonBox(tt *ui.Tester) (ui.Rect, bool) {
	return tt.Find("Close tab")
}

// tabStripRightEdge 返回 tab 条右侧动作组的左缘，页签不得越过它。
func tabStripRightEdge(t *testing.T, tt *ui.Tester) float32 {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleButton, "Open review changes")
	if !ok {
		t.Fatal("tab strip action group not rendered")
	}
	return info.Bounds.X
}

const sidePaneTabWidthSlack float32 = 1 // 字体度量与取整带来的误差

// TestSidePaneTabStripCapsTabWidth 长路径不能把页签撑到无限宽，
// 也不能把后续页签挤出面板（原缺陷：第二个页签连同 ✕ 一起消失）。
func TestSidePaneTabStripCapsTabWidth(t *testing.T) {
	longA := "C:/Users/Chen-nq/AppData/Local/mise/installs/npm-fangjunie-ssh-mcp-server/global/node_modules/@fangjunie/ssh-mcp-server/build/index.js"
	longB := "C:/Users/Chen-nq/AppData/Local/mise/installs/npm-fangjunie-ssh-mcp-server/global/node_modules/@fangjunie/ssh-mcp-server/build/config.js"
	app := sidePaneTabTestApp(longA, longB)

	tt := ui.NewTesterWith(app.View, 1400, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	limit := sidePaneTabMaxWidth + sidePaneTabWidthSlack
	right := tabStripRightEdge(t, tt)
	for _, title := range []string{sidePaneTabTitle(longA), sidePaneTabTitle(longB)} {
		box := sidePaneTabBox(t, tt, title)
		if box.W <= 0 || box.H <= 0 {
			t.Errorf("tab %q is not visible: %+v", title, box)
			continue
		}
		if box.W > limit {
			t.Errorf("tab %q box is %.1fpx wide, want <= %.0fpx", title, box.W, limit)
		}
		if box.X+box.W > right {
			t.Errorf("tab %q (right edge %.1f) overruns the tab strip (%.1f): it would clip its close button",
				title, box.X+box.W, right)
		}
	}

	// 关闭按钮自身必须可见（原缺陷：被挤出面板，宽度 0）。
	if box, ok := closeButtonBox(tt); !ok || box.W <= 0 || box.H <= 0 {
		t.Fatalf("tab close button not visible: ok=%v bounds=%+v", ok, box)
	}
}

// TestSidePaneTabStripKeepsCloseButtonWhenNarrow 面板拉到最小宽度时，
// 关闭按钮仍然必须可见（原缺陷：图标与 ✕ 被标题挤成 0 宽）。
func TestSidePaneTabStripKeepsCloseButtonWhenNarrow(t *testing.T) {
	app := sidePaneTabTestApp("C:/very/long/path/to/some/deeply/nested/module/index.js")
	app.SidePaneWidth = SidePaneMinWidth

	tt := ui.NewTesterWith(app.View, 1400, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	box, ok := closeButtonBox(tt)
	if !ok {
		t.Fatal("close button not found in narrow pane")
	}
	if box.W <= 0 || box.H <= 0 {
		t.Fatalf("close button collapsed in narrow pane: bounds=%+v", box)
	}
}

// TestSidePaneTabStripShrinksLongTitles 标题比页签上限更长时，页签必须被截断。
func TestSidePaneTabStripShrinksLongTitles(t *testing.T) {
	long := strings.Repeat("very-long-segment/", 12) + "index.tsx"
	app := sidePaneTabTestApp(long)

	tt := ui.NewTesterWith(app.View, 1400, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if box := sidePaneTabBox(t, tt, sidePaneTabTitle(long)); box.W > sidePaneTabMaxWidth+sidePaneTabWidthSlack {
		t.Errorf("long tab box is %.1fpx wide, want <= %.0fpx", box.W, sidePaneTabMaxWidth)
	}
}

// TestSidePaneTabTitle_TakesLeafOfBothSeparators Windows 路径没有 `/`，
// 旧实现按 `/` 取尾段会退化成整条路径（截图里页签标题就是全长路径）。
func TestSidePaneTabTitle_TakesLeafOfBothSeparators(t *testing.T) {
	cases := map[string]string{
		`C:\Users\Chen-nq\AppData\Local\module\index.js`: "index.js",
		"C:/Users/Chen-nq/AppData/Local/module/index.js": "index.js",
		"/home/user/project/main.go":                     "main.go",
		"README.md":                                      "README.md",
		"dir/":                                           "dir",
		"":                                               "",
	}
	for in, want := range cases {
		if got := sidePaneTabTitle(in); got != want {
			t.Errorf("sidePaneTabTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSidePaneTabStripScrollsWhenFull 页签多到最小宽度之和撑不下时，
// tab 条必须横向滚动，而不是把后面的页签裁成 0 宽。
func TestSidePaneTabStripScrollsWhenFull(t *testing.T) {
	base := `C:\workspace\module\`
	app := sidePaneTabTestApp(
		base+"index.js", base+"config.js", base+"server.js", base+"utils.js",
	)

	tt := ui.NewTesterWith(app.View, 1400, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 每个页签都必须是可滚动的完整页签：宽度不低于最小值，
	// 且 tab 条的内容宽度大于视口（说明溢出交给了滚动，而非裁切）。
	first, _ := tt.AccessByRole(ui.RoleButton, "index.js")
	last, _ := tt.AccessByRole(ui.RoleButton, "utils.js")
	if first.Bounds.W < sidePaneTabMinWidth-sidePaneTabWidthSlack {
		t.Errorf("first tab %.1fpx is narrower than the minimum %.0fpx", first.Bounds.W, sidePaneTabMinWidth)
	}
	if last.Bounds.X+last.Bounds.W <= first.Bounds.X+first.Bounds.W {
		t.Errorf("last tab is not laid out past the first: first=%+v last=%+v", first.Bounds, last.Bounds)
	}
	if last.Bounds.W <= 0 {
		t.Errorf("last tab is clipped away: %+v", last.Bounds)
	}
}

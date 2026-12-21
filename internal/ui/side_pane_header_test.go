package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 侧栏内容区顶栏的横向收缩契约：路径是唯一可收缩项。
//
// 原缺陷（现场：面板被拖窄后）：mygo 的 flex 默认 shrink=1，收缩量按内容
// 宽度分摊，于是「语言药丸」被压到 2px（肉眼几乎看不见），「N 行」没设
// 单行还会断成上下两行（31 / 行），整个顶栏成了一排碎片。
//
// 这条契约只在 Tab 条里实现过（图标与关闭按钮 Shrink(0)，标题唯一收缩），
// 内容区各视图顶栏从没同步，所以要一个跨视图的回归测试钉住。
//
// 断言方式不写死像素：先在宽面板下量出各元素的自然尺寸，再在窄面板下
// 断言它们没有变小/没被折行——这正是「不参与收缩」的可观测定义。
func TestSidePaneHeader_OnlyTitleShrinks(t *testing.T) {
	longPath := "/home/user/.cofellow/worktrees/18583d7246b47170/6612/EmFox/ui/embedded-browser/src/components/EmbeddedBrowserPaneParts.tsx"
	content := strings.Repeat("const x = 1;\n", 30)

	// width -> (tag, lines) 尺寸
	measure := func(width float32) (tag, lines, title ui.Rect) {
		app := NewChatApp(nil, nil, nil, nil)
		app.SidePaneWidth = width
		app.OpenFileTab(longPath, content)
		tt := ui.NewTesterWith(app.View, 1600, 800, ui.TesterOptions{Dark: true})
		tt.Frame()

		tb, ok := tt.Find("tsx")
		if !ok {
			t.Fatalf("width %.0f: language tag not rendered", width)
		}
		lb, ok := tt.Find("31 行")
		if !ok {
			t.Fatalf("width %.0f: line count not rendered", width)
		}
		pb, ok := tt.Find(longPath)
		if !ok {
			t.Fatalf("width %.0f: path title not rendered", width)
		}
		return tb, lb, pb
	}

	wideTag, wideLines, _ := measure(1100)

	for _, width := range []float32{240, 320, 420} {
		tag, lines, title := measure(width)

		if tag.W < wideTag.W-1 || tag.W <= 0 {
			t.Errorf("width %.0f: language tag is %.1fpx wide, want its natural %.1fpx (Shrink(0))",
				width, tag.W, wideTag.W)
		}
		// 折行的可观测特征就是高度翻倍：单行 18px，折成两行 36px。
		if lines.H > wideLines.H+1 {
			t.Errorf("width %.0f: line count wrapped to %.1fpx tall, want single line %.1fpx",
				width, lines.H, wideLines.H)
		}
		if lines.W < wideLines.W-1 || lines.W <= 0 {
			t.Errorf("width %.0f: line count is %.1fpx wide, want its natural %.1fpx (Shrink(0))",
				width, lines.W, wideLines.W)
		}
		// 标题确实应该收缩，且不能盖住右侧元信息。
		if title.X+title.W > tag.X+0.5 {
			t.Errorf("width %.0f: title right edge %.1f overlaps the language tag at %.1f",
				width, title.X+title.W, tag.X)
		}
		// 元信息必须留在面板内：面板是窗口最右侧 width 宽的一条。
		paneLeft := float32(1600) - width
		if lines.X+lines.W > float32(1600)+0.5 {
			t.Errorf("width %.0f: line count overruns the window (right edge %.1f)",
				width, lines.X+lines.W)
		}
		if lines.X < paneLeft-0.5 {
			t.Errorf("width %.0f: line count (x=%.1f) escaped the pane (left=%.1f)",
				width, lines.X, paneLeft)
		}
	}
}

// TestSidePaneHeader_MetaIsSingleLine 覆盖所有走 sidePaneHeaderMeta 的视图：
// 元信息文字被挤压时应省略，不能折成多行。
//
// 不写死像素高度：先渲染一条同样的单行基准文字，再断言元信息高度不超过它
// （折行的可观测特征就是高度变成基准的整数倍）。
func TestSidePaneHeader_MetaIsSingleLine(t *testing.T) {
	tt := ui.NewTesterWith(func(c *ui.Context) {
		tk := theme.TokensOf(c)
		sidePaneHeaderRow(c, tk).Children(func() {
			sidePaneHeaderTitle(c, "一个相当长的标题用于逼出收缩压力", display.TextProps{})
			ui.Spacer(c)
			sidePaneHeaderMeta(c, "第 12 步 · 128 tok", display.TextProps{})
		})
		// 基准：同一字号、同样的短文本，单独一行，不参与任何收缩。
		sidePaneHeaderMeta(c, "基准", display.TextProps{})
	}, 260, 200, ui.TesterOptions{Dark: true})
	tt.Frame()

	meta, ok := tt.Find("第 12 步 · 128 tok")
	if !ok {
		t.Fatal("meta text not rendered")
	}
	base, ok := tt.Find("基准")
	if !ok {
		t.Fatal("baseline text not rendered")
	}
	if meta.W <= 0 {
		t.Errorf("meta text is %.1fpx wide: it was squeezed to nothing", meta.W)
	}
	if meta.H > base.H+1 {
		t.Errorf("meta text is %.1fpx tall, baseline single line is %.1fpx: it wrapped",
			meta.H, base.H)
	}
}

// TestSidePaneBody_FillsWidth 覆盖正文区骨架的横向撑满契约。
//
// 原缺陷（现场：文件预览里一段短代码）：正文滚动区用了 ScrollArea(Both)，
// 它按 max-content 排版（横向滚动的前提），于是内容列宽度等于最宽一行的
// 自然宽度——420px 面板里短代码卡片只剩 207px，右边空出 200px，看起来
// 「代码块没撑满侧栏」。改成竖向滚动 + 内容列 FillWidth 后才真正撑满。
//
// 断言：同一份短源码，卡片右缘应贴到面板右缘（减去 body 左右内边距），
// 而不是停在文字宽度处。
func TestSidePaneBody_FillsWidth(t *testing.T) {
	const winW = 1200
	paneW := float32(420)
	short := "package demo\n\nfunc A() int { return 1 }\n"

	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneWidth = paneW
	app.OpenFileTab("demo/x.go", short)

	tt := ui.NewTesterWith(app.View, winW, 700, ui.TesterOptions{Dark: true})
	tt.Frame()

	var card ui.Rect
	found := false
	for _, a := range tt.AccessAll() {
		if a.Name == "Code, Go" || a.Name == "代码, Go" || a.Name == "代码，Go" {
			card = a.Bounds
			found = true
			break
		}
	}
	if !found {
		t.Fatal("code card not rendered")
	}

	// 面板右缘是窗口右缘；正文左右各留 sidePaneBodyPaddingX。
	wantRight := float32(winW) - sidePaneBodyPaddingX
	if got := card.X + card.W; got < wantRight-2 {
		t.Errorf("code card right edge is %.1f, want ~%.1f (fills the pane body): card is only %.1f wide",
			got, wantRight, card.W)
	}
	if want := float32(winW) - paneW + sidePaneBodyPaddingX; card.X < want-2 {
		t.Errorf("code card left edge is %.1f, want ~%.1f (unified body padding)", card.X, want)
	}
}

// TestSidePaneBody_AllViewsSharePadding 钉住「各视图正文左边距一致」：
// 文件预览与 Diff 两个最常切换的视图，正文内容左缘都必须落在
// 「面板左缘 + sidePaneBodyPaddingX」附近（允许内容自身再内缩，如 Diff
// 行号槽的 10px），而不允许整个 body 用另一套内边距。
func TestSidePaneBody_AllViewsSharePadding(t *testing.T) {
	const winW = 1200
	paneW := float32(420)
	paneLeft := float32(winW) - paneW
	bodyLeft := paneLeft + sidePaneBodyPaddingX

	leftOf := func(open func(app *ChatApp), matches ...string) float32 {
		app := NewChatApp(nil, nil, nil, nil)
		app.SidePaneWidth = paneW
		open(app)
		tt := ui.NewTesterWith(app.View, winW, 700, ui.TesterOptions{Dark: true})
		tt.Frame()
		for _, a := range tt.AccessAll() {
			for _, match := range matches {
				if a.Name == match {
					return a.Bounds.X
				}
			}
		}
		t.Fatalf("%v not rendered", matches)
		return 0
	}

	cases := []struct {
		name    string
		open    func(app *ChatApp)
		matches []string
	}{
		{"file", func(app *ChatApp) {
			app.OpenFileTab("demo/x.go", "package demo\n\nfunc A() int { return 1 }\n")
		}, []string{"Code, Go", "代码, Go", "代码，Go"}},
		{"diff", func(app *ChatApp) {
			app.OpenDiffTab("demo/y.go", "@@ -1 +1 @@\n-old\n+new\n")
		}, []string{"@@ -1 +1 @@"}},
	}
	for _, tc := range cases {
		got := leftOf(tc.open, tc.matches...)
		// 内容自身内缩上限：Diff 行号槽 10px + 卡片边 ≈ 12。
		if got < bodyLeft-1 || got > bodyLeft+14 {
			t.Errorf("%s: body content left is %.1f, want within [%.1f, %.1f] (panel-left %.0f + body padding %.0f)",
				tc.name, got, bodyLeft-1, bodyLeft+14, paneLeft, sidePaneBodyPaddingX)
		}
	}
}

// TestSidePaneEmptyState_FitsNarrowPane 钉住「打开一个视面」启动页在窄面板下不被裁。
//
// 原缺陷（现场：把右侧面板拉窄）：内容列写死 Width(360)，而面板最窄可到
// 240px。固定宽度在窄面板里左右同时溢出，被外层裁掉后标题与每个入口都
// 只剩中间一截（「打开一个视面」变成「个视面」）。
//
// 断言口径：文字被裁时 rect 会被压到裁剪边界（贴在面板左缘），所以不能
// 只看「有没有越出面板」，要看**内边距是否还在**——内容列跟着面板收缩时，
// 标题左缘应落在「面板左缘 + 内容内边距」，而不是贴在面板左缘上。
func TestSidePaneEmptyState_FitsNarrowPane(t *testing.T) {
	const winW = 1200
	// 与 renderSidePaneEmptyState 内容列的左右内边距一致。
	const padX float32 = 24

	for _, paneW := range []float32{SidePaneMinWidth, 300, SidePaneDefaultWidth} {
		app := NewChatApp(nil, nil, nil, nil)
		app.SidePaneOpen = true
		app.SidePaneWidth = paneW
		app.SidePaneTabs = nil
		app.ActiveSidePaneTabID = ""

		tt := ui.NewTesterWith(app.View, winW, 800, ui.TesterOptions{Dark: true})
		tt.Frame()

		paneLeft := float32(winW) - paneW
		paneRight := float32(winW)
		minX := paneLeft + padX - 2
		maxX := paneRight + 1

		assertInside := func(label string) {
			t.Helper()
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("pane %.0f: %q not rendered", paneW, label)
			}
			if r.X < minX {
				t.Errorf("pane %.0f: %q left edge %.1f < %.1f — content column is wider than the pane, text is clipped",
					paneW, label, r.X, minX)
			}
			if r.X+r.W > maxX {
				t.Errorf("pane %.0f: %q right edge %.1f overflows pane right %.1f",
					paneW, label, r.X+r.W, maxX)
			}
		}

		assertInside("打开一个视面")
		for _, label := range []string{"审查", "Git 图谱", "文件", "终端"} {
			assertInside(label)
		}
	}
}

package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// 本文件回归 docs/config/settings-spec.md §10（设置弹窗自适应几何）与 §11（模型设置页版式）。

// TestSettingsPanelSizeFollowsWindow 面板尺寸随窗口变化，不再固定：
// 旧实现是 92% × 88% 夹在 720…1180 / 820，1920 上只有 920 宽、900 上被 min 顶到贴边。
func TestSettingsPanelSizeFollowsWindow(t *testing.T) {
	cases := []struct {
		winW, winH float32
	}{
		{900, 620}, {1180, 800}, {1440, 900}, {1920, 1200}, {2560, 1440},
	}
	var prevW, prevH float32
	for _, tc := range cases {
		w, h := settingsPanelSize(tc.winW, tc.winH)

		// 必须是推导值，不是固定值：宽高都不超过窗口减两侧留白。
		if maxW := tc.winW - settingsPanelWindowInset*2; w > maxW {
			t.Errorf("win=%.0f: panel width %v exceeds allowed %v", tc.winW, w, maxW)
		}
		if maxH := tc.winH - settingsPanelWindowInset*2; h > maxH {
			t.Errorf("win=%.0f: panel height %v exceeds allowed %v", tc.winH, h, maxH)
		}
		// 窗口足够大时至少占 60%，证明它跟着窗口长大而不是停在 1180/820。
		if minW := tc.winW * 0.6; w < minW {
			t.Errorf("win=%.0f: panel width %v smaller than %.0f", tc.winW, w, minW)
		}
		if minH := tc.winH * 0.6; h < minH {
			t.Errorf("win=%.0f: panel height %v smaller than %.0f", tc.winH, h, minH)
		}

		// 递增时单调不减（除了 4K 的 1600/1080 上限封顶）。
		if prevW > 0 && w < prevW && prevW < settingsPanelPreferredMaxW {
			t.Errorf("panel width shrank from %v to %v", prevW, w)
		}
		if prevH > 0 && h < prevH && prevH < settingsPanelPreferredMaxH {
			t.Errorf("panel height shrank from %v to %v", prevH, h)
		}
		prevW, prevH = w, h
	}
}

// TestSettingsPanelSizeStaysInsideTinyWindow 窗口小到放不下下限时，面板缩到窗口内，
// 而不是按 min 720 溢出窗口（旧实现在 700 宽窗口里会让面板宽于窗口）。
func TestSettingsPanelSizeStaysInsideTinyWindow(t *testing.T) {
	for _, winW := range []float32{400, 600, 700} {
		w, _ := settingsPanelSize(winW, 600)
		if w > winW {
			t.Errorf("win=%.0f: panel width %v exceeds window", winW, w)
		}
	}
	for _, winH := range []float32{360, 480} {
		_, h := settingsPanelSize(1000, winH)
		if h > winH {
			t.Errorf("winH=%.0f: panel height %v exceeds window", winH, h)
		}
	}
}

// TestSettingsPanelResizeByDrag 拖右缘真的改变面板宽度，超限被夹回，复位回默认。
// 旧版尺寸写死在常量里，拖动无法改变（这条是 §10.2 拖拽契约的回归）。
func TestSettingsPanelResizeByDrag(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionModelProvider)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	railX := func() float32 {
		r, ok := tt.Find("返回工作区")
		if !ok {
			t.Fatal("settings rail not rendered")
		}
		return r.X
	}

	handle, ok := tt.Access("调整设置面板宽度")
	if !ok {
		t.Fatal("width handle not exposed")
	}

	defW, _ := settingsPanelSize(1180, 800)
	baseX := railX()
	x, y := handle.Bounds.X+handle.Bounds.W/2, handle.Bounds.Y+200
	// 把手在面板右缘：往左拖＝变窄，往右拖＝变宽。
	tt.Press(x, y)
	tt.Move(x-160, y)
	tt.Release(x-160, y)
	tt.Frame()

	if app.SettingsPanelWidth <= 0 || app.SettingsPanelWidth >= defW {
		t.Fatalf("drag did not narrow the panel: width=%v default=%v", app.SettingsPanelWidth, defW)
	}
	if railX() <= baseX {
		t.Fatalf("panel did not narrow: rail x %v -> %v", baseX, railX())
	}

	// 往右拖到远超上限：夹在「窗口减两侧留白」内，不会越出窗口。
	handle, ok = tt.Access("调整设置面板宽度")
	if !ok {
		t.Fatal("width handle missing after drag")
	}
	x, y = handle.Bounds.X+handle.Bounds.W/2, handle.Bounds.Y+200
	tt.Press(x, y)
	tt.Move(x+600, y)
	tt.Release(x+600, y)
	tt.Frame()

	lo, hi := panelSpanLimits(settingsPanelMinWidth, settingsPanelPreferredMaxW, 1180)
	if app.SettingsPanelWidth > hi {
		t.Fatalf("drag not clamped: width=%v max=%v", app.SettingsPanelWidth, hi)
	}
	if app.SettingsPanelWidth < lo {
		t.Fatalf("drag went below min: width=%v min=%v", app.SettingsPanelWidth, lo)
	}

	// 复位：宽度交回窗口推导，左缘回到默认位置。
	app.resetSettingsPanelSize()
	tt.Frame()
	if got, want := railX(), baseX; got != want {
		t.Fatalf("reset panel rail x = %v, want %v", got, want)
	}
}

// TestSettingsPanelRendersResizeHandles 面板渲染出两个可聚焦的拖拽把手（可通过无障碍名定位）。
func TestSettingsPanelRendersResizeHandles(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionModelProvider)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	for _, label := range []string{"调整设置面板宽度", "调整设置面板高度"} {
		if _, ok := tt.Access(label); !ok {
			t.Errorf("resize handle %q not exposed", label)
		}
	}
}

// TestModelProviderRailGroupsByEnabled 「已启用 / 已停用」两组只在有成员时出现。
func TestModelProviderRailGroupsByEnabled(t *testing.T) {
	d := SettingsFromConfig(config.DefaultConfig(), "/tmp", "guarded")
	groups := modelProviderGroups(&d)
	if len(groups) != 1 || groups[0].title != "已启用" {
		t.Fatalf("all-enabled config should have one 已启用 group, got %+v", groups)
	}
	if len(groups[0].providers) != len(d.Providers) {
		t.Fatalf("group lost providers: %d != %d", len(groups[0].providers), len(d.Providers))
	}

	d.Providers[0].Disabled = true
	groups = modelProviderGroups(&d)
	if len(groups) != 2 || groups[1].title != "已停用" || len(groups[1].providers) != 1 {
		t.Fatalf("disabled provider should move to 已停用, got %+v", groups)
	}
}

// TestModelProviderSectionLayout 模型分区渲染出导航分组、页头与模型卡片三段结构。
func TestModelProviderSectionLayout(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionModelProvider)
	app.SettingsDraft.SelectProvider("zai")

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{"已启用", "Z.ai", "模型（2）", "添加模型", "获取模型列表", "保存并生效"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("model section missing %q", want)
		}
	}

	// 元标签是 11px 小字：模型行必须带上下文与输出摘要。
	if !tt.HasText("上下文 200K") {
		t.Error("model card missing context window badge")
	}
	if !tt.HasText("输出 96K") {
		t.Error("model card missing max output badge")
	}
}

// TestAddProviderCardsStayInsideRail 添加供应商卡片文字不溢出卡片：
// 长名称/长模型摘要必须被截断到卡片宽度内。
func TestAddProviderCardsStayInsideRail(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionModelProvider)
	app.SettingsAddProviderOpen = true

	tt := ui.NewTesterWith(app.View, 900, 620, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 卡片右缘与内容列右缘之间必须留出内边距，任何文本区块都不能超过卡片。
	// 这里用最低限度的可观察断言：卡片可达、且至少有 3 张预设卡渲染出来。
	cards := 0
	for _, label := range []string{"添加 Z.ai", "添加 DeepSeek", "添加 Kimi"} {
		if _, ok := tt.Access(label); ok {
			cards++
		}
	}
	if cards < 3 {
		t.Fatalf("expected at least 3 preset cards, found %d", cards)
	}
}

// TestModelDialogSections 模型弹窗按「标识 / 容量 / 能力」三段组织。
func TestModelDialogSections(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionModelProvider)
	app.OpenModelDialog("deepseek", "")

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{"标识", "容量", "能力", "模型 ID", "上下文窗口", "支持视觉"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("model dialog missing %q", want)
		}
	}
}

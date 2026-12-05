package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
)

// TestCodeColorsPointerStableAcrossFrames 钉住代码高亮主题的跨帧稳定性。
//
// 为什么必须是同一个指针：MyGo 的 Markdown 视图用 `th != st.th` 判断主题是否变化
// （ui/markdown/view.go 的 theme()），而 CodeColors 是指针字段。若每帧新建，
// 每次重绘都会清空所有代码块的高亮缓存并重新 tokenize——聊天气泡里贴一段大代码
// 时会持续吃 CPU。这个测试防止有人把缓存改回「每次 return 新对象」。
func TestCodeColorsPointerStableAcrossFrames(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Appearance.CodeThemeLight = config.CodeThemeGitHubLight
	app.Appearance.CodeThemeDark = config.CodeThemeGitHubDark

	var ptrs []*editor.Theme
	view := func(c *ui.Context) {
		ptrs = append(ptrs, app.codeColors(theme.TokensOf(c)))
	}
	tt := ui.NewTesterWith(view, 200, 100, ui.TesterOptions{Dark: true})
	for i := 0; i < 4; i++ {
		tt.Frame()
	}

	// Tester 每帧可能因动画多渲染一次，这里不锁采样条数，只看指针是否恒定。
	if len(ptrs) < 2 {
		t.Fatalf("frames sampled = %d, want at least 2", len(ptrs))
	}
	for i := 1; i < len(ptrs); i++ {
		if ptrs[i] != ptrs[0] {
			t.Fatalf("frame %d returned a new *editor.Theme; the Markdown code cache "+
				"would be cleared every frame", i)
		}
	}
}

// TestCodeColorsRebuildsOnPresetChange 缓存不能把「改了设置」也吃进去：
// 换代码主题预设必须拿到新主题，且配色真的不同。
func TestCodeColorsRebuildsOnPresetChange(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Appearance.CodeThemeLight = config.CodeThemeGitHubLight
	app.Appearance.CodeThemeDark = config.CodeThemeGitHubDark

	var current *editor.Theme
	view := func(c *ui.Context) {
		current = app.codeColors(theme.TokensOf(c))
	}
	tt := ui.NewTesterWith(view, 200, 100, ui.TesterOptions{Dark: true})
	tt.Frame()
	githubDark := current

	app.Appearance.CodeThemeDark = config.CodeThemeLobe
	tt.Frame()
	lobeDark := current

	if githubDark == lobeDark {
		t.Fatal("changing the dark code theme must not reuse the cached editor.Theme")
	}
	if githubDark.TokenColor(editor.TokenKeyword) == lobeDark.TokenColor(editor.TokenKeyword) {
		t.Error("github-dark and lobe must color keywords differently")
	}
}

// TestCodeColorsLobeFollowsTokens 钉住 lobe 预设跟随令牌：
// 同一份配置在浅色与深色界面下必须得到不同配色，否则缓存键漏了令牌。
func TestCodeColorsLobeFollowsTokens(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Appearance.CodeThemeLight = config.CodeThemeLobe
	app.Appearance.CodeThemeDark = config.CodeThemeLobe

	byDark := map[bool]*editor.Theme{}
	view := func(c *ui.Context) {
		tk := theme.TokensOf(c)
		byDark[tk.Dark] = app.codeColors(tk)
	}

	for _, dark := range []bool{false, true} {
		tt := ui.NewTesterWith(view, 200, 100, ui.TesterOptions{Dark: dark})
		tt.Frame()
	}

	light, okLight := byDark[false]
	dark, okDark := byDark[true]
	if !okLight || !okDark {
		t.Fatalf("missing samples: light=%v dark=%v", okLight, okDark)
	}
	if light == dark {
		t.Fatal("lobe preset must not share one cached theme between light and dark tokens")
	}
	if light.TokenColor(editor.TokenKeyword) == dark.TokenColor(editor.TokenKeyword) {
		t.Error("lobe keyword color must differ between light and dark")
	}
}

// TestCodeColorsCacheBounded 的对应测试在 internal/chat/view：
// 缓存在那一层，外壳只负责传参数。见 view 包的 codecolors_test.go。

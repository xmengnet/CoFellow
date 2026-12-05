package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
)

// TestCodeBlockSnippetRule 的对应测试在 internal/chat/view：
// 判定规则在那一层（见 view 包的 code_test.go），外壳只调它。
//
// 本文件保留的是「高亮颜色来自外观设置」这条外壳级断言——
// 它验证的是 app.Appearance → view.Options 的翻译是否正确。

// TestHighlightCodeFollowsConfiguredTheme 钉住 Snippet/终端命令行的高亮来源：
// token 颜色必须来自外观设置的代码主题，换主题要真的换色。
func TestHighlightCodeFollowsConfiguredTheme(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Appearance.CodeThemeLight = config.CodeThemeLobe
	app.Appearance.CodeThemeDark = config.CodeThemeLobe

	var keyword ui.Color
	var spanCount int
	view := func(c *ui.Context) {
		spans := app.highlightCode(theme.TokensOf(c), "go", "func main() {}")
		spanCount = len(spans)
		if len(spans) > 0 {
			keyword = spans[0].Color
		}
	}
	tt := ui.NewTesterWith(view, 100, 100, ui.TesterOptions{Dark: true})
	tt.Frame()
	lobeKeyword := keyword

	app.Appearance.CodeThemeDark = config.CodeThemeGitHubDark
	tt.Frame()
	githubKeyword := keyword

	if spanCount < 2 {
		t.Errorf("highlighted spans = %d, want the tokens split out", spanCount)
	}
	if lobeKeyword == githubKeyword {
		t.Error("changing the code theme must change snippet token colors")
	}
}

// TestHighlightCodePlainFallback 未知语言或空语言时退回纯文本色，不能崩。
func TestHighlightCodePlainFallback(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	var spans []ui.Span
	view := func(c *ui.Context) {
		spans = app.highlightCode(theme.TokensOf(c), "", "echo hi")
	}
	tt := ui.NewTesterWith(view, 100, 100, ui.TesterOptions{Dark: true})
	tt.Frame()

	if len(spans) != 1 || spans[0].Text != "echo hi" {
		t.Fatalf("plain fallback = %+v, want one unchanged span", spans)
	}
}

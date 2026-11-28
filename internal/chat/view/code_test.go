package view

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// TestCodeBlockSnippetRule 钉住 Lobe 的单行短代码判定：单行且不超过 32 个字符。
//
// 这条规则决定「一行 `ls -la` 画成小条还是画成带工具栏的卡片」，
// 是从 internal/ui 搬来的，两端共用。
func TestCodeBlockSnippetRule(t *testing.T) {
	cases := []struct {
		src  string
		want bool
	}{
		{"ls -la", true},
		{"", true},
		{"12345678901234567890123456789012", true},   // 32 runes
		{"123456789012345678901234567890123", false}, // 33 runes
		{"ls -la\npwd", false},
		{"中文命令", true}, // runes, not bytes
	}
	for _, c := range cases {
		if got := codeBlockIsSnippet(c.src); got != c.want {
			t.Errorf("codeBlockIsSnippet(%q) = %v, want %v", c.src, got, c.want)
		}
	}
}

// TestCodeColorsCacheBounded 累计多种预设×明暗组合后缓存不能无界增长。
//
// 缓存在本包而不是外壳：CodeColors 是跨帧稳定性的实现点，
// 上限一旦放开设成无界，换主题时会累积 *editor.Theme。
func TestCodeColorsCacheBounded(t *testing.T) {
	presets := []string{CodeThemeLobe, CodeThemeGitHubLight, CodeThemeGitHubDark}
	var tk *theme.Tokens
	tt := ui.NewTesterWith(func(c *ui.Context) {
		tk = theme.TokensOf(c)
	}, 200, 100, ui.TesterOptions{Dark: true})
	tt.Frame()

	for i := 0; i < 40; i++ {
		p := presets[i%len(presets)]
		CodeColors(tk, Options{CodeThemeLight: p, CodeThemeDark: p})
	}

	codeColorsMu.Lock()
	size := len(codeColorsCache)
	codeColorsMu.Unlock()
	if size > codeColorsCacheLimit {
		t.Fatalf("codeColorsCache grew to %d entries, limit is %d", size, codeColorsCacheLimit)
	}
}

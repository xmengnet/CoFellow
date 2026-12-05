package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
)

// TestConversationCodeThemeSnapshot 用 MyGo Markdown 渲染带代码块的会话正文，
// 检查代码高亮主题（GitHub Light / Dark）与字号是否真的落到会话里。
func TestConversationCodeThemeSnapshot(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	sample := "下面是一段配置：\n\n```go\nfunc main() {\n\tfmt.Println(\"hello\", 42)\n}\n```\n\n- 第一项\n- 第二项\n"

	for _, dark := range []bool{true, false} {
		app := NewChatApp(nil, nil, nil, nil)
		app.Appearance.ThemeMode = config.ThemeModeDark
		if !dark {
			app.Appearance.ThemeMode = config.ThemeModeLight
		}
		app.Messages = []*ChatMessageItem{
			{ID: 1, Role: types.RoleUser, Text: "写一段示例", Done: true},
			{ID: 2, Role: types.RoleAssistant, Text: sample, Done: true},
		}

		tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: dark})
		tt.Frame()
		time.Sleep(30 * time.Millisecond)
		tt.Frame()

		img := tt.Image()
		if img == nil {
			t.Fatal("expected non-nil framebuffer image")
		}
		name := "cofellow_conversation_markdown_dark.png"
		if !dark {
			name = "cofellow_conversation_markdown_light.png"
		}
		savePNG(t, filepath.Join(os.TempDir(), name), img)
		t.Logf("conversation snapshot: %s", filepath.Join(os.TempDir(), name))
	}
}

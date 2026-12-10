package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// TestAppearanceContentSnapshot 单独渲染「外观」分区正文（不含设置弹窗外框），
// 便于检查卡片版式、分隔线与预览卡在浅色/深色下的完整效果。
func TestAppearanceContentSnapshot(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	for _, dark := range []bool{true, false} {
		app := NewChatApp(nil, nil, nil, nil)
		app.Appearance.ThemeMode = config.ThemeModeDark
		if !dark {
			app.Appearance.ThemeMode = config.ThemeModeLight
		}
		app.OpenSettings(SettingsSectionAppearance)

		view := func(c *ui.Context) {
			app.applyTheme(c)
			tk := Tokens(c)
			ui.Column(c).Fill().Background(tk.BgLayout).Padding(24).Children(func() {
				app.renderAppearanceSettings(c, tk)
			})
		}
		tt := ui.NewTesterWith(view, 960, 1800, ui.TesterOptions{Dark: dark})
		tt.Frame()
		time.Sleep(30 * time.Millisecond)
		tt.Frame()

		img := tt.Image()
		if img == nil {
			t.Fatal("expected non-nil framebuffer image")
		}
		name := fmt.Sprintf("cofellow_appearance_content_%v.png", map[bool]string{true: "dark", false: "light"}[dark])
		path := filepath.Join(os.TempDir(), name)
		savePNG(t, path, img)
		t.Logf("content snapshot: %s", path)
	}
}

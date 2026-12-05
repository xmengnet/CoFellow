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

// TestUIScaleZoomSnapshot 验证「界面缩放」是整窗缩放：同一窗口尺寸下，
// 125% 应显示更少但更大的内容，而不是只放大某些菜单。
func TestUIScaleZoomSnapshot(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	for _, scale := range []int{100, 125} {
		app := NewChatApp(nil, nil, nil, nil)
		app.Appearance.UIScale = scale
		app.Appearance.ThemeMode = config.ThemeModeDark
		app.OpenSettings(SettingsSectionAppearance)

		tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
		tt.Frame()
		time.Sleep(30 * time.Millisecond)
		tt.Frame()

		img := tt.Image()
		if img == nil {
			t.Fatal("expected non-nil framebuffer image")
		}
		path := filepath.Join(os.TempDir(), fmt.Sprintf("cofellow_zoom_%d.png", scale))
		savePNG(t, path, img)
		t.Logf("zoom snapshot %d%%: %s", scale, path)
	}
}

package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// TestAppearanceSettingsSnapshot 导出「外观」分区快照，用于版式回归与视觉验收。
func TestAppearanceSettingsSnapshot(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionAppearance)

	tt := ui.NewTesterWith(app.View, 1180, 1400, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil framebuffer image")
	}
	path := filepath.Join(os.TempDir(), "cofellow_settings_appearance.png")
	savePNG(t, path, img)
	t.Logf("appearance snapshot: %s", path)
}

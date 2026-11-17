package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/config"
)

// TestSettingsVisualSnapshots 导出设置弹窗各状态快照，用于视觉回归：
// 模型设置详情、添加供应商栅格、计划中分区、常规分区。
func TestSettingsVisualSnapshots(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	cases := []struct {
		name    string
		prepare func()
	}{
		{"cofellow_settings_model.png", func() {
			app.OpenSettings(SettingsSectionModelProvider)
		}},
		{"cofellow_settings_add_provider.png", func() {
			app.OpenSettings(SettingsSectionModelProvider)
			app.SettingsAddProviderOpen = true
		}},
		{"cofellow_settings_planned.png", func() {
			app.OpenSettings(SettingsSectionShortcuts)
		}},
		{"cofellow_settings_general.png", func() {
			app.OpenSettings(SettingsSectionGeneral)
		}},
		{"cofellow_settings_projects.png", func() {
			app.OpenSettings(SettingsSectionProjects)
		}},
		{"cofellow_settings_archives.png", func() {
			app.OpenSettings(SettingsSectionArchives)
		}},
		{"cofellow_settings_model_disabled.png", func() {
			app.OpenSettings(SettingsSectionModelProvider)
			app.SettingsDraft.SelectProvider("kimi")
			app.ToggleModelEnabled("kimi", "moonshot-v1-128k")
			app.ToggleProviderEnabled("minimax")
		}},
		{"cofellow_settings_model_dialog.png", func() {
			app.OpenSettings(SettingsSectionModelProvider)
			app.OpenModelDialog("deepseek", "")
		}},
		{"cofellow_composer_model_menu.png", func() {
			app.CloseModelDialog()
			app.CloseSettings()
			app.ApplyModelSelection("zai", "glm-4.6", config.ReasoningHigh)
			app.ModelMenuOpen = true
		}},
	}

	for _, tc := range cases {
		tc.prepare()
		tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
		tt.Frame()
		time.Sleep(30 * time.Millisecond)
		tt.Frame()

		img := tt.Image()
		if img == nil {
			t.Fatalf("expected non-nil image for %s", tc.name)
		}
		path := filepath.Join(os.TempDir(), tc.name)
		savePNG(t, path, img)
		t.Logf("✨ settings snapshot exported: %s", path)
	}

	app.CloseSettings()
}

package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/config"
)

// TestApplyThemeHonorsMode 验证外观主题设置真的作用到渲染帧：
// light/dark 必须覆盖窗口初始外观，system 才跟随窗口（系统）设置。
func TestApplyThemeHonorsMode(t *testing.T) {
	cases := []struct {
		mode     string
		window   bool // 窗口/系统初始是否为深色
		wantDark bool
	}{
		{config.ThemeModeLight, true, false},
		{config.ThemeModeDark, false, true},
		{config.ThemeModeSystem, true, true},
		{config.ThemeModeSystem, false, false},
	}

	for _, tc := range cases {
		app := NewChatApp(nil, nil, nil, nil)
		app.Appearance.ThemeMode = tc.mode

		var gotDark bool
		view := func(c *ui.Context) {
			app.applyTheme(c)
			gotDark = Tokens(c).Dark
		}
		tt := ui.NewTesterWith(view, 400, 100, ui.TesterOptions{Dark: tc.window})
		tt.Frame()

		if gotDark != tc.wantDark {
			t.Errorf("mode=%s windowDark=%v: tokens dark=%v, want %v", tc.mode, tc.window, gotDark, tc.wantDark)
		}
	}
}

// TestAppearanceSettingsRendersControls 外观分区必须真的渲染出可操作的控件，
// 而不是继续显示"尚未接入"的占位说明。
func TestAppearanceSettingsRendersControls(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionAppearance)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{
		"外观", "界面主题", "会话正文字号", "代码字号",
		"代码预览", "浅色预览", "深色预览",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("appearance settings missing control/text %q", want)
		}
	}
	for _, removed := range []string{"显示行号", "长行自动换行"} {
		if _, ok := tt.Find(removed); ok {
			t.Errorf("appearance settings must not expose %q", removed)
		}
	}
	if _, ok := tt.Find("尚未接入"); ok {
		t.Error("appearance section still shows the placeholder text")
	}
}

// TestSaveSettingsPersistsAppearance 保存设置后：外观偏好写盘 + 当前界面立即采用。
func TestSaveSettingsPersistsAppearance(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionAppearance)

	app.mu.Lock()
	app.SettingsDraft.Appearance.ThemeMode = config.ThemeModeLight
	app.SettingsDraft.Appearance.ChatFontSize = 16
	app.SettingsDraft.Appearance.CodeFontSize = 13
	app.mu.Unlock()

	app.SaveSettings()

	if got := app.Appearance.ThemeMode; got != config.ThemeModeLight {
		t.Errorf("in-memory theme mode = %q, want light", got)
	}
	if got := app.chatFontSize(); got != 16 {
		t.Errorf("chat font size = %v, want 16", got)
	}
	if got := app.codeFontSize(); got != 13 {
		t.Errorf("code font size = %v, want 13", got)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Appearance.ThemeMode != config.ThemeModeLight ||
		cfg.Appearance.ChatFontSize != 16 ||
		cfg.Appearance.CodeFontSize != 13 {
		t.Errorf("persisted appearance = %+v, want light/16/13", cfg.Appearance)
	}
}

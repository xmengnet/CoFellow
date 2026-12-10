package config

import (
	"os"
	"testing"
)

// TestAppearanceNormalize 锁定外观偏好的取值规则：
// 空值回落默认、越界收敛、未知主题/代码主题回落到安全值。
func TestAppearanceNormalize(t *testing.T) {
	a := AppearanceConfig{}
	a.Normalize()
	if a.ThemeMode != ThemeModeSystem {
		t.Errorf("empty theme mode = %q, want system", a.ThemeMode)
	}
	if a.UIScale != 100 {
		t.Errorf("default ui scale = %d, want 100", a.UIScale)
	}
	if a.ChatFontSize != 14 || a.CodeFontSize != 12 {
		t.Errorf("default sizes = %d/%d, want 14/12", a.ChatFontSize, a.CodeFontSize)
	}
	if a.CodeThemeLight != CodeThemeLobe || a.CodeThemeDark != CodeThemeLobe {
		t.Errorf("default code themes = %q/%q, want lobe/lobe", a.CodeThemeLight, a.CodeThemeDark)
	}
	if a.ThemeLight != ThemeLobe || a.ThemeDark != ThemeLobe {
		t.Errorf("default ui themes = %q/%q, want lobe/lobe", a.ThemeLight, a.ThemeDark)
	}

	b := AppearanceConfig{
		ThemeMode:      "neon",
		UIScale:        500,
		ChatFontSize:   99,
		CodeFontSize:   1,
		CodeThemeLight: "solarized",
		CodeThemeDark:  CodeThemeLobe,
		ThemeLight:     "catppuccin-latte",
		ThemeDark:      "../etc/passwd",
	}
	b.Normalize()
	if b.ThemeMode != ThemeModeSystem {
		t.Errorf("unknown theme mode should fall back, got %q", b.ThemeMode)
	}
	if b.UIScale != 150 {
		t.Errorf("ui scale = %d, want clamped 150", b.UIScale)
	}
	if b.ChatFontSize != 22 {
		t.Errorf("chat font size = %d, want clamped 22", b.ChatFontSize)
	}
	if b.CodeFontSize != 10 {
		t.Errorf("code font size = %d, want clamped 10", b.CodeFontSize)
	}
	if b.CodeThemeLight != CodeThemeLobe {
		t.Errorf("unknown light code theme should fall back to lobe, got %q", b.CodeThemeLight)
	}
	if b.CodeThemeDark != CodeThemeLobe {
		t.Errorf("explicit dark code theme should be kept, got %q", b.CodeThemeDark)
	}
	if b.ThemeLight != "catppuccin-latte" {
		t.Errorf("合法主题 id 应保留，got %q", b.ThemeLight)
	}
	if b.ThemeDark != ThemeLobe {
		t.Errorf("非法主题 id 应回落到 lobe，got %q", b.ThemeDark)
	}
}

// TestAppearancePersistsWithConfig 外观偏好必须和模型配置一起落盘并读回。
func TestAppearancePersistsWithConfig(t *testing.T) {
	prev := AppHome()
	SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { SetCustomAppHome(prev) })

	cfg := DefaultConfig()
	cfg.Appearance = AppearanceConfig{
		ThemeMode:      ThemeModeLight,
		ChatFontSize:   16,
		CodeFontSize:   13,
		CodeThemeLight: CodeThemeGitHubLight,
		CodeThemeDark:  CodeThemeLobe,
		ThemeLight:     "catppuccin-latte",
		ThemeDark:      "catppuccin-mocha",
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Appearance != cfg.Appearance {
		t.Errorf("appearance roundtrip = %+v, want %+v", loaded.Appearance, cfg.Appearance)
	}
}

// TestConfigFileIsOwnerOnly 配置文件含 API Key，必须是 0600（仅当前用户可读写）。
func TestConfigFileIsOwnerOnly(t *testing.T) {
	prev := AppHome()
	SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { SetCustomAppHome(prev) })

	cfg := DefaultConfig()
	if p, ok := cfg.FindProvider("deepseek"); ok {
		p.APIKey = "sk-secret-for-perm-test"
		cfg.UpsertProvider(p)
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	info, err := os.Stat(ConfigFilePath())
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config file mode = %o, want 600", perm)
	}
}

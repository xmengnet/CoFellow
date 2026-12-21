package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// 界面语言：写盘后规范化、空串表示跟随系统，并回调宿主。
func TestSetUILanguageWritesAndProjects(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionGeneral)

	var got []string
	app.OnUILanguageChanged = func(language string) { got = append(got, language) }

	app.SetUILanguage("en-US")
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.UILanguageValue(); got != config.UILanguageEn {
		t.Fatalf("disk uiLanguage = %q, want en", got)
	}
	if app.SettingsDraft.UILanguage != config.UILanguageEn {
		t.Fatalf("draft uiLanguage = %q, want en", app.SettingsDraft.UILanguage)
	}
	if len(got) != 1 || got[0] != config.UILanguageEn {
		t.Fatalf("callback = %v, want [en]", got)
	}

	app.SetUILanguage("")
	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.UILanguageValue(); got != config.UILanguageSystem {
		t.Fatalf("disk uiLanguage = %q, want system", got)
	}
	if app.SettingsDraft.UILanguage != config.UILanguageSystem {
		t.Fatalf("draft uiLanguage = %q, want system", app.SettingsDraft.UILanguage)
	}
	if len(got) != 2 || got[1] != config.UILanguageSystem {
		t.Fatalf("callback = %v, want [en system]", got)
	}
}

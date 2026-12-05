package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

func writeUserInstructionsFile(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile(config.UserInstructionsPath(), []byte(content), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
}

func TestPersonalizationLoadKeepsDraftUntilFileChanges(t *testing.T) {
	withTempHome(t)
	writeUserInstructionsFile(t, "old")

	app := NewChatApp(nil, nil, nil, nil)
	app.loadPersonalization()

	st := &app.Personalization
	if !st.Loaded || st.LoadError != "" {
		t.Fatalf("load state = %+v, want loaded without error", st)
	}
	if st.Baseline != "old" || st.Draft != "old" {
		t.Fatalf("baseline/draft = %q/%q, want old/old", st.Baseline, st.Draft)
	}

	// 文件未变：重进分区保留未保存草稿。
	st.Draft = "draft"
	app.loadPersonalization()
	if st.Draft != "draft" {
		t.Fatalf("unchanged file must keep draft, got %q", st.Draft)
	}

	// 外部改写文件：文件优先，旧草稿不覆盖新内容。
	writeUserInstructionsFile(t, "external")
	app.loadPersonalization()
	if st.Draft != "external" || st.Baseline != "external" {
		t.Fatalf("external change must win, draft/baseline = %q/%q", st.Draft, st.Baseline)
	}
}

func TestPersonalizationSaveWritesFileAndNotifiesHost(t *testing.T) {
	withTempHome(t)
	writeUserInstructionsFile(t, "old")

	app := NewChatApp(nil, nil, nil, nil)
	app.loadPersonalization()
	app.Personalization.Draft = "new instructions"

	notified := 0
	app.OnUserInstructionsChanged = func() { notified++ }
	app.savePersonalization()

	result, err := config.LoadUserInstructions()
	if err != nil {
		t.Fatalf("load saved instructions: %v", err)
	}
	if result.Content != "new instructions" {
		t.Fatalf("saved content = %q, want new instructions", result.Content)
	}
	if app.Personalization.Baseline != "new instructions" || app.Personalization.dirty() {
		t.Fatalf("save must update baseline: %+v", app.Personalization)
	}
	if notified != 1 {
		t.Fatalf("OnUserInstructionsChanged called %d times, want 1", notified)
	}
}

func TestPersonalizationOverLimitBlocksSave(t *testing.T) {
	withTempHome(t)
	writeUserInstructionsFile(t, "keep me")

	app := NewChatApp(nil, nil, nil, nil)
	app.loadPersonalization()
	app.Personalization.Draft = strings.Repeat("中", config.UserInstructionsMaxBytes/3+1)

	if app.Personalization.canSave() {
		t.Fatal("over-limit draft must not be savable")
	}
	app.savePersonalization()

	result, err := config.LoadUserInstructions()
	if err != nil {
		t.Fatalf("load file: %v", err)
	}
	if result.Content != "keep me" {
		t.Fatalf("blocked save must leave the file untouched, got %q", result.Content)
	}
}

func TestPersonalizationLoadErrorDisablesSaving(t *testing.T) {
	withTempHome(t)
	// 目录占用 AGENTS.md 路径：打开成功但读取失败，读取错误不能当空文件建立基线。
	if err := os.Mkdir(config.UserInstructionsPath(), 0o755); err != nil {
		t.Fatalf("mkdir AGENTS.md: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.loadPersonalization()

	st := &app.Personalization
	if st.LoadError == "" {
		t.Fatalf("expected load error, got %+v", st)
	}
	if st.canSave() {
		t.Fatal("load failure must disable saving")
	}
}

func TestPersonalizationCtrlSSaves(t *testing.T) {
	withTempHome(t)
	writeUserInstructionsFile(t, "old")

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionPersonalization)

	view := func(c *ui.Context) {
		app.applyTheme(c)
		tk := Tokens(c)
		ui.Column(c).Fill().Background(tk.BgLayout).Padding(24).Children(func() {
			app.renderSettingsPersonalization(c, tk)
		})
	}
	tt := ui.NewTesterWith(view, 960, 900, ui.TesterOptions{})
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	if err := tt.Click("个性化指令编辑器"); err != nil {
		t.Fatalf("click editor: %v", err)
	}
	tt.Type(" 新增指令")
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyS)
	tt.Frame()

	result, err := config.LoadUserInstructions()
	if err != nil {
		t.Fatalf("load saved file: %v", err)
	}
	if !strings.Contains(result.Content, "新增指令") {
		t.Fatalf("Ctrl+S did not save the draft: %q", result.Content)
	}
}

func TestPersonalizationContentSnapshot(t *testing.T) {
	withTempHome(t)
	writeUserInstructionsFile(t, "# 偏好\n\n- 始终使用中文回复\n- 回答前先给结论\n")

	for _, dark := range []bool{true, false} {
		app := NewChatApp(nil, nil, nil, nil)
		app.Appearance.ThemeMode = config.ThemeModeDark
		if !dark {
			app.Appearance.ThemeMode = config.ThemeModeLight
		}
		app.OpenSettings(SettingsSectionPersonalization)

		view := func(c *ui.Context) {
			app.applyTheme(c)
			tk := Tokens(c)
			ui.Column(c).Fill().Background(tk.BgLayout).Padding(24).Children(func() {
				app.renderSettingsPersonalization(c, tk)
			})
		}
		tt := ui.NewTesterWith(view, 960, 900, ui.TesterOptions{Dark: dark})
		tt.Frame()
		time.Sleep(20 * time.Millisecond)
		tt.Frame()

		if !tt.HasText("保存") || !tt.HasText("取消") {
			t.Fatalf("personalization actions missing in dark=%v", dark)
		}
		if !tt.HasText("1 KB / 100 KB") {
			t.Fatalf("size counter missing in dark=%v", dark)
		}
		img := tt.Image()
		if img == nil {
			t.Fatal("expected non-nil framebuffer image")
		}
		name := "cofellow_personalization_" + map[bool]string{true: "dark", false: "light"}[dark] + ".png"
		savePNG(t, filepath.Join(os.TempDir(), name), img)
	}
}

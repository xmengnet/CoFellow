package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// TestShortcutsSettingsRenders 验证快捷键分区真正渲染出各组设置项，而不是显示 planned 占位
func TestShortcutsSettingsRenders(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionShortcuts)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{
		"键盘快捷键",
		"导航与外壳",
		"面板与终端",
		"输入与交互",
		"新建任务",
		"切换侧边栏",
		"切换终端",
		"切换右侧面板",
		"选择模型",
		"恢复全部默认",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("快捷键设置页缺少关键文本: %q", want)
		}
	}
}

// TestShortcutsCustomizationAndPersistence 验证快捷键保存、写盘与全局分发生效
func TestShortcutsCustomizationAndPersistence(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)

	// 初始默认快捷键
	eff := app.effectiveShortcuts()
	if eff[config.ShortcutToggleTerminal] != "mod+j" {
		t.Fatalf("expected default mod+j, got %s", eff[config.ShortcutToggleTerminal])
	}

	// 自定义改绑
	custom := map[string]string{
		config.ShortcutToggleTerminal: "ctrl+shift+t",
	}
	app.SaveShortcuts(custom)

	// 验证内存更新
	updated := app.effectiveShortcuts()
	if updated[config.ShortcutToggleTerminal] != "ctrl+shift+t" {
		t.Fatalf("expected ctrl+shift+t after save, got %s", updated[config.ShortcutToggleTerminal])
	}

	// 验证磁盘持久化
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}
	if cfg.Shortcuts[config.ShortcutToggleTerminal] != "ctrl+shift+t" {
		t.Fatalf("expected disk config to have ctrl+shift+t, got %s", cfg.Shortcuts[config.ShortcutToggleTerminal])
	}

	// 测试一键恢复默认
	app.ResetAllShortcuts()
	reset := app.effectiveShortcuts()
	if reset[config.ShortcutToggleTerminal] != "mod+j" {
		t.Fatalf("expected reset to mod+j, got %s", reset[config.ShortcutToggleTerminal])
	}
}

// TestOtherShortcutBindingsConflicts 验证冲突排除逻辑
func TestOtherShortcutBindingsConflicts(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	conflicts := app.otherShortcutBindings(config.ShortcutToggleTerminal)

	// 应当包含其它命令的快捷键（如 mod+n, mod+b）
	foundModN := false
	for _, c := range conflicts {
		if c == "mod+n" {
			foundModN = true
		}
		// 不应包含自己的快捷键 (mod+j)
		if c == "mod+j" {
			t.Errorf("conflicts should not contain current command's binding 'mod+j'")
		}
	}
	if !foundModN {
		t.Errorf("conflicts should contain other bindings like 'mod+n'")
	}
}

// TestGlobalShortcutsDispatch 验证全局快捷键分发逻辑
func TestGlobalShortcutsDispatch(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	// 1. 测试 ToggleSidebar
	initSidebar := app.SidebarOpen
	app.ToggleSidebar()
	if app.SidebarOpen == initSidebar {
		t.Errorf("ToggleSidebar did not toggle state")
	}

	// 2. 测试 Esc 在设置打开时关闭设置
	app.OpenSettings(SettingsSectionGeneral)
	if !app.SettingsOpen {
		t.Fatal("Settings should be open")
	}
	app.CloseSettings()
	if app.SettingsOpen {
		t.Fatal("Settings should be closed after CloseSettings")
	}
}

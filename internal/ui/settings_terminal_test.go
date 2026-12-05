package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/pkg/shell"
)

// 本文件锁定「集成终端 Shell」设置项的接线：
// 界面可见、写盘生效、持久化到 config.json 的 terminal.shell。

// TestTerminalSettingsGroupVisible 分组与下拉必须出现在「行为与工具」页。
func TestTerminalSettingsGroupVisible(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := settingsAllText(tt)
	for _, want := range []string{"终端", "集成终端 Shell"} {
		if !strings.Contains(joined, want) {
			t.Errorf("设置页缺少 %q", want)
		}
	}
}

// TestSetTerminalShell_PersistsAndProjects 选择后要写进 config.json，
// 并更新界面事实（新建终端按它解析）。
func TestSetTerminalShell_PersistsAndProjects(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	app.SetTerminalShell("bash")

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Terminal.ShellValue(); got != "bash" {
		t.Fatalf("disk shell = %q, want bash", got)
	}

	app.mu.Lock()
	projected := app.TerminalShell
	draft := app.SettingsDraft.TerminalShell
	app.mu.Unlock()
	if projected != "bash" || draft != "bash" {
		t.Fatalf("projection = %q / draft = %q, want bash", projected, draft)
	}
}

// TestSetTerminalShell_AutoClearsPreference 选「自动选择」应把配置清空
// （而不是存字符串 "auto"），这样换平台/换机器都不会残留无效值。
func TestSetTerminalShell_AutoClearsPreference(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	app.SetTerminalShell("bash")
	app.SetTerminalShell(shell.AutoID)

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Terminal.ShellValue(); got != "" {
		t.Fatalf("disk shell = %q, want empty (auto)", got)
	}

	app.mu.Lock()
	projected := app.TerminalShell
	app.mu.Unlock()
	if projected != "" {
		t.Fatalf("projection = %q, want empty", projected)
	}
}

// TestApplyExternalConfig_ProjectsTerminalShell 外部改写 config.json 后，
// 界面投影要同步（否则设置页显示旧值）。
func TestApplyExternalConfig_ProjectsTerminalShell(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)

	cfg := config.DefaultConfig()
	cfg.Terminal.Shell = "zsh"
	app.ApplyExternalConfig(cfg)

	app.mu.Lock()
	projected := app.TerminalShell
	draft := app.SettingsDraft.TerminalShell
	app.mu.Unlock()
	if projected != "zsh" || draft != "zsh" {
		t.Fatalf("projection = %q / draft = %q, want zsh", projected, draft)
	}
}

// TestTerminalShellLabel 标签解析：auto 显示中文，已知 ID 显示选项名，
// 未知值原样显示（手改配置排障时不能变成空白）。
func TestTerminalShellLabel(t *testing.T) {
	if got := terminalShellLabel(""); got != "自动选择" {
		t.Errorf("empty => %q", got)
	}
	if got := terminalShellLabel(shell.AutoID); got != "自动选择" {
		t.Errorf("auto => %q", got)
	}
	if got := terminalShellLabel("this-id-does-not-exist"); got != "this-id-does-not-exist" {
		t.Errorf("unknown => %q", got)
	}
}

// TestStartTerminalSession_UsesPreference 新建终端时，Tab 要记录实际启动的
// shell（标题栏据此显示），且与偏好解析结果一致。
func TestStartTerminalSession_UsesPreference(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app, _, _ := newIsolatedChatApp(t)
	defer app.CloseAllTerminals()

	app.ApplyExternalConfig(&config.AppConfig{Terminal: config.TerminalConfig{Shell: "bash"}})
	tab := app.StartTerminalSession()
	if tab == nil {
		t.Fatal("no terminal session started")
	}
	want := shell.ResolvePreference("bash").Path
	if tab.ShellPath != want {
		t.Fatalf("ShellPath = %q, want %q", tab.ShellPath, want)
	}
	if got := app.activeTerminalShellName(); got != want {
		t.Fatalf("header shell = %q, want %q", got, want)
	}
}

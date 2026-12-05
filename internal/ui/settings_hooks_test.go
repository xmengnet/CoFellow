package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/hooks"
)

// TestSettingsHooksRendersList 验证 Hooks 设置面板正常渲染列表、事件与匹配规则
func TestSettingsHooksRendersList(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionHooks)
	app.SettingsDraft.HooksConfig = hooks.HooksConfig{
		Hooks: map[string][]hooks.HookDefinition{
			hooks.EventPreToolUse: {
				{
					ID:         "hook_1",
					Event:      hooks.EventPreToolUse,
					Matcher:    "bash|write",
					Command:    "python3 check_safety.py",
					TimeoutSec: 10,
					Disabled:   false,
				},
			},
			hooks.EventPostToolUse: {
				{
					ID:         "hook_2",
					Event:      hooks.EventPostToolUse,
					Matcher:    "*",
					Command:    "git status --porcelain",
					TimeoutSec: 5,
					Disabled:   true,
				},
			},
		},
	}

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 验证标题与关键元素渲染
	if _, ok := tt.Find("工具执行钩子 (Hooks)"); !ok {
		t.Errorf("expected Hooks page title to render")
	}
	if _, ok := tt.Find("PreToolUse"); !ok {
		t.Errorf("expected PreToolUse event to render")
	}
	if _, ok := tt.Find("PostToolUse"); !ok {
		t.Errorf("expected PostToolUse event to render")
	}
	if _, ok := tt.Find("python3 check_safety.py"); !ok {
		t.Errorf("expected python3 command to render")
	}
	if _, ok := tt.Find("已启用"); !ok {
		t.Errorf("expected enabled tag to render")
	}
	if _, ok := tt.Find("已停用"); !ok {
		t.Errorf("expected disabled tag to render")
	}
}

// TestSettingsHooksAddAndEditModal 验证 Hooks 添加弹窗与保存
func TestSettingsHooksAddAndEditModal(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionHooks)
	app.SettingsDraft.HooksConfig = hooks.HooksConfig{
		Hooks: make(map[string][]hooks.HookDefinition),
	}

	app.SettingsDraft.HooksManager.EditModalOpen = true
	app.SettingsDraft.HooksManager.IsNew = true
	app.SettingsDraft.HooksManager.DraftEvent = hooks.EventPreToolUse
	app.SettingsDraft.HooksManager.DraftMatcher = "bash"
	app.SettingsDraft.HooksManager.DraftCommand = "echo test"

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("添加新钩子"); !ok {
		t.Errorf("expected add hook modal title to render")
	}
	if _, ok := tt.Find("超时 (秒)"); !ok {
		t.Errorf("expected timeout field in hook modal")
	}
}

// TestSettingsHooksPresetPicker 验证「常用预设」展开并添加模板钩子
func TestSettingsHooksPresetPicker(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionHooks)
	app.SettingsDraft.HooksConfig = hooks.HooksConfig{
		Hooks: make(map[string][]hooks.HookDefinition),
	}

	tt := ui.NewTesterWith(app.View, 1180, 1000, ui.TesterOptions{Dark: false})
	tt.Frame()

	if err := tt.Click("常用预设"); err != nil {
		t.Fatalf("click 常用预设: %v", err)
	}
	if !app.SettingsDraft.HooksManager.PresetMenuOpen {
		t.Fatal("expected preset menu to open")
	}

	tt.Frame()
	if !tt.HasText("危险命令拦截") || !tt.HasText("工具调用审计日志") {
		t.Fatal("expected builtin presets rendered")
	}
	if err := tt.Click("添加"); err != nil {
		t.Fatalf("click preset 添加: %v", err)
	}
	if len(app.SettingsDraft.HooksConfig.Hooks[hooks.EventPreToolUse]) != 1 {
		t.Fatalf("expected 1 PreToolUse preset hook added, got %d",
			len(app.SettingsDraft.HooksConfig.Hooks[hooks.EventPreToolUse]))
	}
}

// TestSettingsHooksTabSwitching 验证事件筛选 Tabs 与编辑弹窗事件 Tabs 均可点击切换
func TestSettingsHooksTabSwitching(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionHooks)
	app.SettingsDraft.HooksConfig = hooks.HooksConfig{
		Hooks: map[string][]hooks.HookDefinition{
			hooks.EventPreToolUse: {
				{ID: "h1", Event: hooks.EventPreToolUse, Matcher: "bash", Command: "echo ok", TimeoutSec: 5},
			},
			hooks.EventPostToolUse: {
				{ID: "h2", Event: hooks.EventPostToolUse, Matcher: "*", Command: "echo post", TimeoutSec: 5},
			},
		},
	}

	tt := ui.NewTesterWith(app.View, 1180, 1000, ui.TesterOptions{Dark: false})
	tt.Frame()

	if err := tt.Click("工具前 (1)"); err != nil {
		t.Fatalf("click event filter tab: %v", err)
	}
	if app.SettingsDraft.HooksManager.SelectedEvent != hooks.EventPreToolUse {
		t.Fatalf("selected event = %q, want %q", app.SettingsDraft.HooksManager.SelectedEvent, hooks.EventPreToolUse)
	}
	tt.Frame()
	if tt.HasText("echo post") {
		t.Error("PostToolUse hook should be filtered out when 工具前 tab is active")
	}

	// 打开新增弹窗并切换事件 tab
	if err := tt.Click("添加钩子"); err != nil {
		t.Fatalf("click 添加钩子: %v", err)
	}
	tt.Frame()
	if err := tt.Click("失败后"); err != nil {
		t.Fatalf("click modal event tab 失败后: %v", err)
	}
	if app.SettingsDraft.HooksManager.DraftEvent != hooks.EventPostToolUseFailure {
		t.Fatalf("draft event = %q, want %q", app.SettingsDraft.HooksManager.DraftEvent, hooks.EventPostToolUseFailure)
	}
}

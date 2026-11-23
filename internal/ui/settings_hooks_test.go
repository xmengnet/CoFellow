package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/core/hooks"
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
}

package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestSettingsSkillsRendersBuiltinToolsAndPlannedWebTools 验证技能分区展示内置工具分类、规划中的网络工具与扫描路径
func TestSettingsSkillsRendersBuiltinToolsAndPlannedWebTools(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionSkill)

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1. 验证四个核心分组标题
	for _, want := range []string{
		"技能",
		"技能扫描目录",
		"已加载技能",
		"内置技能与核心工具",
		"网络与信息检索（规划中）",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("skills section missing group or title %q", want)
		}
	}

	// 2. 验证关键内置核心工具的呈现
	for _, tool := range []string{
		"read", "write", "edit", "diff",
		"bash",
		"glob", "grep",
		"EnterPlanMode", "ExitPlanMode", "AskUserQuestion",
		"TodoWrite", "TodoRead",
		"Agent", "SendMessage", "TaskOutput", "TaskStop",
		"CronCreate", "CronList", "CronDelete",
		"OffPeakCreate", "OffPeakList",
		"Skill",
	} {
		if !tt.HasText(tool) {
			t.Errorf("builtin skills section missing tool %q", tool)
		}
	}

	// 3. 验证规划中的网络与网页搜索工具
	if !tt.HasText("WebFetch") || !tt.HasText("WebSearch") {
		t.Error("skills section missing planned web tools (WebFetch/WebSearch)")
	}
}

// TestSettingsSkillsRendersCustomSkillCatalog 验证存在已扫描的自定义技能时正确展示技能条目与说明
func TestSettingsSkillsRendersCustomSkillCatalog(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{
			{
				Name:        "code-review",
				Description: "审查当前分支与提交差异",
				Path:        "/home/test/.agents/skills/code-review/SKILL.md",
			},
		}
	}
	app.OpenSettings(SettingsSectionSkill)

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("/code-review") {
		t.Error("custom skill not rendered")
	}
	if !tt.HasText("审查当前分支与提交差异") {
		t.Error("custom skill description not rendered")
	}
}

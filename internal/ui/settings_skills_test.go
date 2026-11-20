package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/tools"
)

// TestSettingsSkillsRendersBuiltinToolsAndPlannedWebTools 验证技能分区展示内置工具分类、规划中的网络工具与扫描路径
func TestSettingsSkillsRendersBuiltinToolsAndPlannedWebTools(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	app.OpenSettings(SettingsSectionSkill)

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1. 验证核心分组标题与原版对齐命名
	for _, want := range []string{
		"技能",
		"技能扫描目录",
		"已安装",
		"内置技能与核心工具",
		"联网搜索（规划中）",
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
		"web_fetch",
		"Skill",
	} {
		if !tt.HasText(tool) {
			t.Errorf("builtin skills section missing tool %q", tool)
		}
	}

	// 3. 验证网络与网页搜索工具
	if !tt.HasText("WebFetch") || !tt.HasText("WebSearch") {
		t.Error("skills section missing web tools (WebFetch/WebSearch)")
	}
}

// TestSettingsSkillsRendersCustomSkillCatalog 验证存在已扫描的自定义技能时正确展示技能条目与说明
func TestSettingsSkillsRendersCustomSkillCatalog(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{
			{
				Name:        "code-review",
				Description: "审查当前分支与提交差异",
				Path:        "/home/test/.agents/skills/code-review/SKILL.md",
			},
			{
				Name:        "agent-browser",
				Description: "Browser automation for agents",
				Path:        "/home/test/.agents/skills/agent-browser/SKILL.md",
			},
		}
	}
	app.OpenSettings(SettingsSectionSkill)

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("code-review") {
		t.Error("custom skill not rendered")
	}
	if !tt.HasText("审查当前分支与提交差异") {
		t.Error("custom skill description not rendered")
	}
	if !tt.HasText("浏览器操作") {
		t.Error("browser-action category not rendered for agent-browser")
	}
	if !tt.HasText("agent-browser") {
		t.Error("browser skill not rendered")
	}
}

// TestSettingsSkillsToggleSwitch 验证原版 Switch 开关可切换开启与停用状态
func TestSettingsSkillsToggleSwitch(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{
			{
				Name:        "paseo-advisor",
				Description: "Spin up a single agent as an advisor",
			},
		}
	}

	// 1. 初始状态为开启
	if !app.IsSkillEnabled("paseo-advisor") {
		t.Fatal("expected skill to be enabled by default")
	}

	// 2. 切换为禁用
	app.ToggleSkill("paseo-advisor")
	if app.IsSkillEnabled("paseo-advisor") {
		t.Fatal("expected skill to be disabled after toggle")
	}

	// 3. 渲染检查
	app.OpenSettings(SettingsSectionSkill)
	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("已停用") {
		t.Fatal("expected disabled badge on disabled skill")
	}

	// 4. 再次切换恢复开启
	app.ToggleSkill("paseo-advisor")
	if !app.IsSkillEnabled("paseo-advisor") {
		t.Fatal("expected skill to be enabled again")
	}
}

// TestSettingsSkillsSearchQueryFilter 验证原版顶栏搜索框可实时过滤技能
func TestSettingsSkillsSearchQueryFilter(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{
			{Name: "weread-skills", Description: "微信读书助手"},
			{Name: "git-commit", Description: "自动生成规范提交信息"},
		}
	}

	app.SetSkillSearchQuery("weread")
	defer app.SetSkillSearchQuery("")
	app.OpenSettings(SettingsSectionSkill)
	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("weread-skills") {
		t.Error("expected matching skill weread-skills to be visible")
	}
	if tt.HasText("git-commit") {
		t.Error("expected non-matching skill git-commit to be filtered out")
	}
}

// TestSettingsSkillsScopeDropdownMenu 验证原版图一中的二级作用域下拉菜单交互与项目过滤
func TestSettingsSkillsScopeDropdownMenu(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = []*ProjectItem{
		{ID: "proj-zcode", Name: "ZCode", Path: "/home/user/ZCode"},
		{ID: "proj-aur", Name: "Aur", Path: "/home/user/Aur"},
	}
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{
			{Name: "user-skill", Description: "Global user skill", Path: "/home/user/.agents/skills/user-skill/SKILL.md"},
			{Name: "zcode-skill", Description: "ZCode exclusive skill", Path: "/home/user/ZCode/.agents/skills/zcode-skill/SKILL.md"},
		}
	}

	app.OpenSettings(SettingsSectionSkill)

	// 1. 默认展示本机·用户
	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("💻 本机 · 用户") {
		t.Fatal("expected scope label '💻 本机 · 用户'")
	}

	// 2. 打开二级下拉菜单
	app.SetScopeMenuOpen(true)
	tt.Frame()

	if !tt.HasText("本机") || !tt.HasText("用户") || !tt.HasText("项目") {
		t.Fatal("expected scope dropdown menu items (本机, 用户, 项目)")
	}

	// 3. 切换到项目作用域（选择 ZCode）
	app.SetSkillScope("project", "proj-zcode", "ZCode")
	tt.Frame()

	if !tt.HasText("📁 项目 · ZCode") {
		t.Fatal("expected scope label '📁 项目 · ZCode'")
	}
	// 项目作用域下只包含 ZCode 技能
	if !tt.HasText("zcode-skill") {
		t.Fatal("expected zcode exclusive skill to be visible in project scope")
	}
	if tt.HasText("user-skill") {
		t.Fatal("expected user-skill to be filtered out in ZCode project scope")
	}

	// 4. 切回用户级作用域
	app.SetSkillScope("user", "", "")
	tt.Frame()
	if !tt.HasText("user-skill") {
		t.Fatal("expected user-skill to be visible in user scope")
	}
}

// TestSettingsSkillsOpenSkillCreator 验证原版图二中新建技能按钮切到新任务草稿态并填充 /skill-creator
func TestSettingsSkillsOpenSkillCreator(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionSkill)

	// 验证处于设置页
	if !app.SettingsOpen {
		t.Fatal("expected settings modal to be open")
	}

	// 触发新建技能（点击 + 新建）
	app.OpenSkillCreator()

	// 验证设置页已关闭
	if app.SettingsOpen {
		t.Fatal("expected settings modal to be closed after OpenSkillCreator")
	}

	// 验证进入草稿态且处于主对话标签 (ActiveTab=0)
	if !app.Draft {
		t.Fatal("expected app to be in draft state")
	}
	if app.ActiveTab != 0 {
		t.Fatalf("expected ActiveTab=0, got %d", app.ActiveTab)
	}

	// 验证输入框自动填充了 /skill-creator
	if app.Input != "/skill-creator " {
		t.Fatalf("expected composer Input to be '/skill-creator ', got %q", app.Input)
	}
	if !app.pendingCaretSet || app.pendingCaret != len(app.Input) {
		t.Fatalf("expected pendingCaret to be set to %d, got %d", len(app.Input), app.pendingCaret)
	}
}

// TestSettingsSkillsReloadAndActions 验证刷新按钮与操作按钮栏联动
func TestSettingsSkillsReloadAndActions(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	reloaded := false
	app.OnSkillsReload = func() {
		reloaded = true
	}

	app.ReloadSkills()
	if !reloaded {
		t.Fatal("expected OnSkillsReload callback to be invoked")
	}
	if app.StatusMessage != "技能目录已重新扫描" {
		t.Fatalf("unexpected StatusMessage: %s", app.StatusMessage)
	}
}

// TestSettingsSkillsDelete 验证技能删除逻辑与回调
func TestSettingsSkillsDelete(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	deletedName := ""
	app.OnSkillDelete = func(name, path string) error {
		deletedName = name
		return nil
	}

	app.DeleteSkill("test-skill", "/path/to/test-skill/SKILL.md")
	if deletedName != "test-skill" {
		t.Fatalf("expected test-skill to be deleted, got %q", deletedName)
	}
	if app.StatusMessage != "已删除技能: test-skill" {
		t.Fatalf("unexpected StatusMessage: %s", app.StatusMessage)
	}
}

// TestSettingsSkillsDynamicBuiltinToolCatalog 验证从 Runtime 动态注入 BuiltinToolCatalog 时 UI 自动反射发现新工具
func TestSettingsSkillsDynamicBuiltinToolCatalog(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")

	// 动态注入包含新自定义工具的元数据列表
	app.BuiltinToolCatalog = func() []tools.ToolMetadata {
		return []tools.ToolMetadata{
			{
				Name:        "dynamic_custom_tool",
				Category:    "自动化测试",
				Description: "动态注册的插件工具说明文本",
				Icon:        "terminal",
				ReadOnly:    true,
			},
		}
	}

	app.OpenSettings(SettingsSectionSkill)
	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1. 验证动态工具名称与描述已成功渲染
	if !tt.HasText("dynamic_custom_tool") {
		t.Fatal("expected dynamic_custom_tool to be rendered from BuiltinToolCatalog")
	}
	if !tt.HasText("动态注册的插件工具说明文本") {
		t.Fatal("expected dynamic tool description to be rendered")
	}
	if !tt.HasText("自动化测试") {
		t.Fatal("expected dynamic tool category to be rendered")
	}

	// 2. 验证搜索能命中动态工具
	app.SetSkillSearchQuery("dynamic")
	tt.Frame()
	if !tt.HasText("dynamic_custom_tool") {
		t.Fatal("expected dynamic_custom_tool to match search query 'dynamic'")
	}

	// 3. 验证未匹配时过滤掉
	app.SetSkillSearchQuery("non_existent_tool_xyz")
	tt.Frame()
	if tt.HasText("dynamic_custom_tool") {
		t.Fatal("expected dynamic_custom_tool to be filtered out")
	}
	app.SetSkillSearchQuery("")
}

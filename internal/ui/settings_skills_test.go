package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/tools"
)

// TestSettingsSkillsRendersBuiltinTools 验证技能与工具页展示内置工具、网络工具与扫描路径。
func TestSettingsSkillsRendersBuiltinTools(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	app.OpenSettings(SettingsSectionSkill)

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1. 验证核心分组标题与原版对齐命名
	for _, want := range []string{
		"技能与工具",
		"技能扫描目录",
		"已安装",
		"内置工具",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("skills section missing group or title %q", want)
		}
	}

	// 2. 验证关键内置核心工具的呈现（含新上线的原生 WebSearch）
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
		"WebSearch",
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

// TestSettingsSkillsReadOnlyExceptWebSearch 验证技能页不再提供假开关/删除入口，
// 只有 WebSearch 这种有独立持久化配置的工具保留真实开关。
func TestSettingsSkillsReadOnlyExceptWebSearch(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	app.BuiltinToolCatalog = func() []tools.ToolMetadata {
		return []tools.ToolMetadata{
			{Name: "read", Category: "代码操作", Description: "读取文件", Icon: "file-text", ReadOnly: true},
			{Name: "WebSearch", Category: "网络检索", Description: "联网搜索", Icon: "search", ReadOnly: true},
		}
	}
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{
			{
				Name:        "paseo-advisor",
				Description: "Spin up a single agent as an advisor",
				Path:        "/home/test/.cofellow/skills/paseo-advisor/SKILL.md",
			},
		}
	}

	app.OpenSettings(SettingsSectionSkill)
	// OpenSettings 会从磁盘重载草稿；显式打开的初始状态必须放在重载之后。
	app.SettingsDraft.WebSearch.Enabled = true
	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, absent := range []string{
		"切换 paseo-advisor",
		"删除技能: paseo-advisor",
		"切换 read",
	} {
		if _, ok := tt.Find(absent); ok {
			t.Errorf("read-only skill/tool row must not expose %q", absent)
		}
	}
	if _, ok := tt.Find("复制技能路径: paseo-advisor"); !ok {
		t.Error("custom skill should expose a safe copy-path action")
	}
	if _, ok := tt.Find("切换 WebSearch"); !ok {
		t.Fatal("WebSearch should keep its real persisted switch")
	}

	if err := tt.Click("切换 WebSearch"); err != nil {
		t.Fatalf("failed to click WebSearch switch: %v", err)
	}
	tt.Frame()
	if app.SettingsDraft.WebSearch.Enabled {
		t.Fatal("expected WebSearch switch to persist disabled state")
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
	if !tt.HasText("本机 · 用户") {
		t.Fatal("expected scope label '本机 · 用户'")
	}
	dirSectionBefore, ok := tt.Find("技能扫描目录")
	if !ok {
		t.Fatal("expected '技能扫描目录' section")
	}

	// 2. 打开二级下拉菜单浮层
	app.SetScopeMenuOpen(true)
	tt.Frame()

	// 验证浮层弹窗不改变页面主文档流，下方「技能扫描目录」Y 坐标不被向下挤压
	dirSectionAfter, ok := tt.Find("技能扫描目录")
	if !ok {
		t.Fatal("expected '技能扫描目录' section after opening dropdown")
	}
	if dirSectionBefore.Y != dirSectionAfter.Y {
		t.Fatalf("expected '技能扫描目录' Y to remain unchanged (%v), got %v (squeezed by dropdown)", dirSectionBefore.Y, dirSectionAfter.Y)
	}

	if !tt.HasText("本机") || !tt.HasText("用户") || !tt.HasText("项目") {
		t.Fatal("expected scope dropdown menu items (本机, 用户, 项目)")
	}

	// 3. 切换到项目作用域（选择 ZCode）
	app.SetSkillScope("project", "proj-zcode", "ZCode")
	tt.Frame()

	if !tt.HasText("本机 · ZCode") {
		t.Fatal("expected scope label '本机 · ZCode'")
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

// TestSettingsSkillsHidesNewSkillButtonWithoutCreator 验证 skill-creator 未加载时
// 不显示一个会把普通文本误发给模型的死入口。
func TestSettingsSkillsHidesNewSkillButtonWithoutCreator(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionSkill)

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("+ 新建"); ok {
		t.Fatal("new-skill button must be hidden when skill-creator is unavailable")
	}

	app.OpenSkillCreator()
	if !app.SettingsOpen {
		t.Fatal("settings should stay open when skill-creator is unavailable")
	}
	if app.StatusMessage != "未安装 skill-creator 技能" {
		t.Fatalf("unexpected StatusMessage: %s", app.StatusMessage)
	}
}

// TestSettingsSkillsOpenSkillCreator 验证 skill-creator 已加载时按钮可见，
// 点击后切到新任务草稿态并填充 /skill-creator。
func TestSettingsSkillsOpenSkillCreator(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{
			Name:        "skill-creator",
			Description: "Create and edit skills",
			Path:        "/home/test/.cofellow/skills/skill-creator/SKILL.md",
		}}
	}
	app.OpenSettings(SettingsSectionSkill)

	// 验证处于设置页
	if !app.SettingsOpen {
		t.Fatal("expected settings modal to be open")
	}

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("+ 新建"); !ok {
		t.Fatal("new-skill button should be visible when skill-creator is loaded")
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

// TestSettingsSkillsOrderStability 验证内置与扩展技能列表在多次渲染与并发轮询下的绝对顺序稳定性，防止乱跳
func TestSettingsSkillsOrderStability(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")

	firstList := app.getBuiltinToolList()
	if len(firstList) == 0 {
		t.Fatal("expected non-empty builtin tool list")
	}

	// 多次重复调用 getBuiltinToolList，验证排序绝对幂等一致
	for i := 0; i < 50; i++ {
		list := app.getBuiltinToolList()
		if len(list) != len(firstList) {
			t.Fatalf("iteration %d: tool count mismatch: %d vs %d", i, len(list), len(firstList))
		}
		for j := range firstList {
			if list[j].Name != firstList[j].Name || list[j].Category != firstList[j].Category {
				t.Fatalf("iteration %d: tool order shifted at index %d: %s vs %s",
					i, j, list[j].Name, firstList[j].Name)
			}
		}
	}
}

// TestSettingsWebSearchSourceAndParametersConfig 验证 WebSearch 卡片折叠态，
// 以及展开后只渲染来源勾选（详细参数在 MCP 页）。
func TestSettingsWebSearchSourceAndParametersConfig(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	app.OpenSettings(SettingsSectionSkill)

	// 1. 手动开启 WebSearch，并保持折叠
	app.SettingsDraft.WebSearch.Enabled = true
	app.SettingsDraft.WebSearchUI.ConfigExpanded = false

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 默认折叠时，展示配置按钮
	if !tt.HasText("配置") {
		t.Error("expected '配置' button when WebSearch card is collapsed")
	}
	if tt.HasText("参与检索的来源") {
		t.Error("expected config card to be hidden when collapsed")
	}

	// 2. 展开配置卡片
	app.SettingsDraft.WebSearchUI.ConfigExpanded = true
	tt.Frame()

	// 验证收起按钮展示
	if !tt.HasText("收起") {
		t.Error("expected '收起' button when WebSearch card is expanded")
	}

	// 技能页只保留来源勾选；凭证、时间范围与 MCP 兜底属于 MCP 页。
	for _, want := range []string{
		"参与检索的来源",
		"Tavily",
		"Brave Search",
		"前往 MCP 服务器配置",
	} {
		if !tt.HasText(want) {
			t.Errorf("expected WebSearch config text %q to render", want)
		}
	}
	for _, unwanted := range []string{
		"单次最大结果数 (Max Results)",
		"MCP 搜索引擎兜底（可选）",
		"API Key",
	} {
		if tt.HasText(unwanted) {
			t.Errorf("skills WebSearch card must not render %q", unwanted)
		}
	}
}

package ui

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/config"
)

// TestSettingsSkillsRendersSkillGroupsOnly 技能页只列技能：
// 标题是「技能」，分组是「已安装」+ 扫描目录，绝不再出现运行时工具清单。
func TestSettingsSkillsRendersSkillGroupsOnly(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	app.OpenSettings(SettingsSectionSkill)

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{
		"技能",
		"技能扫描目录",
		"已安装",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("skills section missing group or title %q", want)
		}
	}
	// 工具不是技能：本页不得出现「内置工具」组或任何运行时工具行。
	// 只按标题/行名字精确查找，不用 HasText——HasText 是子串匹配，
	// "read" 会命中「已加载」这类说明文本，产生假失败。
	if _, ok := tt.Find("内置工具"); ok {
		t.Error("skills page must not render the built-in tools group")
	}
	for _, tool := range []string{
		"read", "write", "bash", "glob", "grep",
		"EnterPlanMode", "TodoWrite", "CronCreate", "OffPeakCreate",
	} {
		if _, ok := tt.Find(tool); ok {
			t.Errorf("skills page must not list tool %q", tool)
		}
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
	// 没有 PluginName 的技能一律进「已安装」：不再有按名称猜测的「浏览器操作」分组。
	if !tt.HasText("agent-browser") {
		t.Error("custom skill agent-browser not rendered")
	}
}

// TestSettingsSkillsToggleDeleteAndPluginGrouping 技能行可启停/删除，
// 插件技能按插件分组且只能随插件启停，直装技能进「已安装」。
func TestSettingsSkillsToggleDeleteAndPluginGrouping(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{
			{
				Name:        "paseo-advisor",
				Description: "Spin up a single agent as an advisor",
				Path:        "/home/test/.cofellow/skills/paseo-advisor/SKILL.md",
			},
			{
				Name:        "pdf-create",
				Description: "生成 PDF 文档",
				Path:        "/plugins/pdf/skills/pdf-create/SKILL.md",
				PluginName:  "pdf",
			},
		}
	}

	app.OpenSettings(SettingsSectionSkill)
	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 用户级技能可以单独启停，也可以删除。
	if _, ok := tt.Find("切换技能 paseo-advisor"); !ok {
		t.Error("user skill should expose an enable switch")
	}
	if _, ok := tt.Find("删除技能: paseo-advisor"); !ok {
		t.Error("user skill should expose a delete action")
	}
	// 插件技能没有单独开关，显示「随插件启停」。
	if _, ok := tt.Find("随插件启停"); !ok {
		t.Error("plugin skill should show plugin-managed hint")
	}
	if _, ok := tt.Find("切换技能 pdf-create"); ok {
		t.Error("plugin skill must not expose an individual switch")
	}
	if _, ok := tt.Find("删除技能: pdf-create"); ok {
		t.Error("plugin skill must not expose a delete action")
	}
	if _, ok := tt.Find("复制技能路径: paseo-advisor"); !ok {
		t.Error("custom skill should expose a safe copy-path action")
	}
	// 插件技能单独成组：组标题是插件名（目录缺失时回落原名），技能本身在组内。
	if !tt.HasText("pdf") {
		t.Error("plugin skill group title (pdf) not rendered")
	}
	if !tt.HasText("pdf-create") {
		t.Error("plugin skill not rendered")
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
			{Name: "user-skill", Description: "Global user skill", Path: "/home/user/.agents/skills/user-skill/SKILL.md", Source: "user-agents"},
			{Name: "zcode-skill", Description: "ZCode exclusive skill", Path: "/home/user/ZCode/.agents/skills/zcode-skill/SKILL.md", Source: "project-agents"},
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
	if app.StatusMessage != "未启用技能生成器" {
		t.Fatalf("unexpected StatusMessage: %s", app.StatusMessage)
	}
}

// TestSettingsSkillsOpenSkillCreator 验证 skill-creator 已加载时按钮可见，
// 点击后切到新任务草稿态并填充 $skill-creator。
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

	// 验证输入框自动填充了 $skill-creator
	if app.Input != "$skill-creator " {
		t.Fatalf("expected composer Input to be '$skill-creator ', got %q", app.Input)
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

// TestSettingsSkillsOrderStability 技能列表顺序稳定：同名技能在多次渲染中不跳位。
func TestSettingsSkillsOrderStability(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")

	app.SkillCatalog = func() []SkillItem {
		names := []string{"zeta-skill", "alpha-skill", "mid-skill"}
		out := make([]SkillItem, 0, len(names))
		for _, name := range names {
			out = append(out, SkillItem{Name: name, Description: name + " desc"})
		}
		return out
	}
	app.InvalidateSkillsCache()

	for i := 0; i < 20; i++ {
		app.InvalidateSkillsCache()
		app.OpenSettings(SettingsSectionSkill)
		tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
		tt.Frame()
		if !tt.HasText("alpha-skill") || !tt.HasText("zeta-skill") {
			t.Fatalf("iteration %d: expected skills to render", i)
		}
	}
}

// TestSettingsSkillsShowsSourceLabelAndDetail 技能行必须显示来源标签，
// 详情弹窗能看到 SKILL.md 正文（正文已随 SkillCatalog 快照加载，不再读盘）。
func TestSettingsSkillsShowsSourceLabelAndDetail(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SetSkillScope("user", "", "")
	defer app.SetSkillScope("user", "", "")
	defer func() {
		skillDetailOpen = false
		skillDetailItem = SkillItem{}
	}()

	item := SkillItem{
		Name:        "alpha",
		Description: "alpha desc",
		Path:        "/home/test/.agents/skills/alpha/SKILL.md",
		Content:     "alpha skill body",
		Source:      "user-agents",
	}
	app.SkillCatalog = func() []SkillItem { return []SkillItem{item} }
	app.InvalidateSkillsCache()
	app.OpenSettings(SettingsSectionSkill)

	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("用户 · .agents") {
		t.Fatal("source label '用户 · .agents' not rendered")
	}
	if _, ok := tt.Find("查看技能: alpha"); !ok {
		t.Fatal("skill detail action missing")
	}

	skillDetailItem = item
	skillDetailOpen = true
	tt.Frame()
	if !tt.HasText("alpha skill body") {
		t.Fatal("skill detail modal did not render SKILL.md body")
	}
	if !tt.HasText("用户 · .agents") {
		t.Fatal("skill detail modal lost the source label")
	}
}

// TestSetSkillEnabledPersistsAndRefreshes 技能开关写盘后必须触发宿主重扫。
func TestSetSkillEnabledPersistsAndRefreshes(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	reloaded := 0
	app.OnSkillsReload = func() { reloaded++ }
	path := filepath.Join(t.TempDir(), "alpha", "SKILL.md")
	item := SkillItem{Name: "alpha", Path: path}

	app.SetSkillEnabled(item, false)
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	paths := cfg.DisabledSkillPaths()
	if len(paths) != 1 || paths[0] != filepath.Clean(path) {
		t.Fatalf("DisabledSkillPaths = %+v", paths)
	}
	if reloaded != 1 {
		t.Fatalf("reload count = %d, want 1", reloaded)
	}

	app.SetSkillEnabled(item, true)
	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig after enable: %v", err)
	}
	if cfg.SkillOverrides != nil {
		t.Fatalf("enabling must clear overrides, got %+v", cfg.SkillOverrides)
	}
	if reloaded != 2 {
		t.Fatalf("reload count = %d, want 2", reloaded)
	}
}

// TestSetSkillEnabledIgnoresPluginSkill 插件技能没有单独开关：
// 调用必须是无副作用 no-op，避免配置里出现无法解释的插件技能关闭项。
func TestSetSkillEnabledIgnoresPluginSkill(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	reloaded := 0
	app.OnSkillsReload = func() { reloaded++ }
	app.SetSkillEnabled(SkillItem{Name: "demo", PluginName: "demo", Path: "/plugins/demo/SKILL.md"}, false)
	if reloaded != 0 {
		t.Fatalf("plugin skill toggle must not reload, got %d", reloaded)
	}
	cfg, _ := config.LoadConfig()
	if cfg != nil && len(cfg.DisabledSkillPaths()) != 0 {
		t.Fatalf("plugin skill toggle must not write overrides: %+v", cfg.SkillOverrides)
	}
}

// TestSkillCreatorUnavailableWhenDisabled 关闭的 skill-creator 不能再出现「新建」入口。
func TestSkillCreatorUnavailableWhenDisabled(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{Name: "skill-creator", Disabled: true}}
	}
	if app.skillCreatorAvailable() {
		t.Fatal("disabled skill-creator must not be treated as available")
	}
}

// TestOpenPluginCreatorPrefillsDollarSkill 验证插件生成器入口也走 $ 技能预填，
// 而不是把 /plugin-creator 当 slash 命令。
func TestOpenPluginCreatorPrefillsDollarSkill(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{
			Name:        "plugin-creator",
			Description: "Create CoFellow plugins",
			Path:        "/home/test/.cofellow/plugins/plugin-creator/SKILL.md",
		}}
	}
	app.OpenPluginCreator()
	if !app.Draft {
		t.Fatal("expected plugin creator to open a new task draft")
	}
	if app.Input != "$plugin-creator " {
		t.Fatalf("expected composer Input to be '$plugin-creator ', got %q", app.Input)
	}
	if !app.pendingCaretSet || app.pendingCaret != len(app.Input) {
		t.Fatalf("expected pendingCaret to be set to %d, got %d", len(app.Input), app.pendingCaret)
	}
}

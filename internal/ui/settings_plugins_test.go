package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/plugin"
)

// 本文件覆盖「设置 → 插件」页：真实列表（已安装 / 内置）、开关落盘与只读边界。
//
// 旧版页面只有一个「打开插件市场」按钮，用户在市场里启用插件后回到这里
// 仍然一片空白——启用态是真实存在的，只是没有渲染。这些用例钉住该回归。

// TestSettingsPluginsRendersRealGroups 页面渲染真实条目：
// fixture 里 pdf 有安装记录 → 归「已安装」；没有只带 cachePath 的条目 → 不显示「内置」组。
func TestSettingsPluginsRendersRealGroups(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenSettings(SettingsSectionPlugin)

	tt := ui.NewTesterWith(app.View, 1400, 1400, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{"插件", "已安装", "PDF"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("plugin settings page missing %q", want)
		}
	}
	// 现在总有随二进制分发的内置指南：内置组必须出现，且显示人类可读名称。
	if _, ok := tt.Find("内置"); !ok {
		t.Error("builtin group must be rendered for cofellow-guide")
	}
	if !tt.HasText("CoFellow 使用指南") {
		t.Error("builtin cofellow-guide row missing")
	}
	// 内置插件随二进制分发：插件/技能生成器都必须出现在「内置」组里，
	// 否则用户会以为原版 creator 被删掉后没有替代品。
	for _, want := range []string{"CoFellow 插件生成器", "CoFellow 技能生成器"} {
		if !tt.HasText(want) {
			t.Errorf("builtin plugin row %q missing", want)
		}
	}
	// 顶部动作必须都在（市场 / 导入），否则用户没有安装入口。
	for _, want := range []string{"插件市场", "从外部 Agent 导入"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("plugin settings page missing action %q", want)
		}
	}
	// 空白的根因之一：页面从不初始化 store。这里强制断言它已经初始化并读到目录。
	if app.PluginStore == nil {
		t.Fatal("opening the plugin settings page must initialize the plugin store")
	}
	if len(app.PluginStoreState.Catalogs) == 0 {
		t.Fatal("plugin settings page must load marketplace catalogs")
	}
}

// TestSettingsPluginsTogglesPersistedState 行内开关直接写 enabled_plugins.json。
func TestSettingsPluginsTogglesPersistedState(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenSettings(SettingsSectionPlugin)

	tt := ui.NewTesterWith(app.View, 1400, 1400, ui.TesterOptions{Dark: true})
	tt.Frame()

	// fixture 里 pdf 是启用态；点它的开关后必须落盘为 false。
	if err := tt.Click("切换插件 pdf"); err != nil {
		t.Fatalf("failed to click pdf switch: %v", err)
	}
	tt.Frame()

	enabledPath := filepath.Join(app.PluginStore.BaseDir(), "enabled_plugins.json")
	data, err := os.ReadFile(enabledPath)
	if err != nil {
		t.Fatalf("read enabled_plugins.json: %v", err)
	}
	var state struct {
		Plugins map[string]bool `json:"plugins"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("parse enabled_plugins.json: %v", err)
	}
	if state.Plugins["pdf@"+plugin.OfficialMarketplaceID] {
		t.Fatalf("toggling pdf off must persist false, got %v", state.Plugins)
	}
}

// TestSettingsPluginsHidesUninstallForBuiltin 内置插件只允许停用，不提供卸载入口。
func TestSettingsPluginsHidesUninstallForBuiltin(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenSettings(SettingsSectionPlugin)

	tt := ui.NewTesterWith(app.View, 1400, 1400, ui.TesterOptions{Dark: true})
	tt.Frame()

	// fixture 的 pdf 既是内置（cachePath）又有安装记录：这里验证「有安装记录的行」可卸载。
	if _, ok := tt.Find("Uninstall pdf"); !ok {
		// 安装记录存在的插件应提供卸载；若目录里还带 cachePath 则归入内置。
		// fixture 的 pdf 有 installed_plugins.json 记录，因此属「已安装」组。
		t.Fatal("user-installed plugin must expose an uninstall action")
	}
	// 目录里只带 cachePath、没有安装记录的插件（presentations 之类）属内置组，
	// 不应出现卸载入口。fixture 未装它，因此断言它根本不在渲染结果中。
	if _, ok := tt.Find("Uninstall presentations"); ok {
		t.Fatal("builtin plugin must not expose uninstall")
	}
}

// TestSettingsPluginsShowsDeferrableToolCounts 常规页的「工具面统计」反映真实注册表构成。
func TestSettingsToolLoadingTogglesConfig(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionAgentBehavior)

	tt := ui.NewTesterWith(app.View, 1400, 2400, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{"Agent 工具", "工具加载", "按需加载", "全量下发", "工具面统计"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("general settings missing tool loading UI %q", want)
		}
	}

	// 默认按需加载（config.BehaviorConfig.Normalize 的收敛方向）。
	if !app.SettingsDraft.ToolLoadingDeferred {
		t.Fatal("expected deferred tool loading to be the default")
	}

	// 切到「全量下发」：写盘 + 草稿同步。
	app.SetToolLoading(false)
	tt.Frame()
	if app.SettingsDraft.ToolLoadingDeferred {
		t.Fatal("expected draft to switch to full loading")
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Behavior.ToolLoading != "full" {
		t.Fatalf("expected toolLoading=full on disk, got %q", cfg.Behavior.ToolLoading)
	}

	// 切回按需加载。
	app.SetToolLoading(true)
	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Behavior.ToolLoading != "defer" {
		t.Fatalf("expected toolLoading=defer on disk, got %q", cfg.Behavior.ToolLoading)
	}
}

// TestSettingsPluginsShowsBuiltinGroup 只带 cachePath、没有安装记录的插件归「内置」组，
// 并且不提供卸载入口（随应用分发，删掉下次启动也会回来）。
func TestSettingsPluginsShowsBuiltinGroup(t *testing.T) {
	pluginRoot := fixturePlugin(t)
	// 额外声明一个只带 cachePath 的内置插件，且不写 installed_plugins.json。
	builtinDir := filepath.Join(pluginRoot, "cache", "zcode-plugins-official", "notes", "0.1.0")
	writeFile(t, filepath.Join(builtinDir, ".zcode-plugin", "plugin.json"),
		`{"name":"notes","version":"0.1.0","description":"Notes plugin"}`)
	catalogPath := filepath.Join(pluginRoot, "marketplaces", "zcode-plugins-official", "marketplace.json")
	data, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatalf("read catalog: %v", err)
	}
	var catalog map[string]any
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	plugins, _ := catalog["plugins"].([]any)
	plugins = append(plugins, map[string]any{
		"name":           "notes",
		"version":        "0.1.0",
		"publisherType":  "official",
		"description":    "Notes plugin",
		"source":         "filesystem",
		"cachePath":      filepath.ToSlash(builtinDir),
		"componentTypes": []any{"skill"},
	})
	catalog["plugins"] = plugins
	encoded, err := json.Marshal(catalog)
	if err != nil {
		t.Fatalf("marshal catalog: %v", err)
	}
	if err := os.WriteFile(catalogPath, encoded, 0o644); err != nil {
		t.Fatalf("write catalog: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.InitPluginStore()
	app.OpenSettings(SettingsSectionPlugin)

	tt := ui.NewTesterWith(app.View, 1400, 1400, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("内置"); !ok {
		t.Fatal("builtin group must render when a builtin-only plugin exists")
	}
	if _, ok := tt.Find("notes"); !ok {
		t.Fatal("builtin plugin entry must be listed")
	}
	if _, ok := tt.Find("Uninstall notes"); ok {
		t.Fatal("builtin plugin must not expose an uninstall action")
	}
}

// TestSettingsPluginsScopeMenuAndProjectOverride 覆盖项目级插件管理：
// 选择项目、项目开关写 workspace 覆盖、用户级文件不被改写。
func TestSettingsPluginsScopeMenuAndProjectOverride(t *testing.T) {
	app := newFixtureApp(t)
	projectPath := t.TempDir()
	app.Projects = []*ProjectItem{{ID: "p1", Name: "项目 A", Path: projectPath}}
	app.OpenSettings(SettingsSectionPlugin)

	tt := ui.NewTesterWith(app.View, 1400, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Plugin Scope: 本机 · 用户"); err != nil {
		t.Fatalf("open plugin scope menu: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("ProjectItem:项目 A"); !ok {
		t.Fatal("project option missing from plugin scope menu")
	}
	if err := tt.Click("ProjectItem:项目 A"); err != nil {
		t.Fatalf("select project scope: %v", err)
	}
	tt.Frame()
	tt.Frame()

	key := plugin.NormalizeWorkspaceKey(projectPath)
	if app.pluginScopeKey() != key {
		t.Fatalf("plugin scope key = %q, want %q", app.pluginScopeKey(), key)
	}
	if _, ok := tt.Find("Plugin Scope: 本机 · 项目 A"); !ok {
		t.Fatal("scope trigger did not switch to the project")
	}

	// 项目开关写 workspace 覆盖；用户 enabled_plugins.json 仍是 true。
	if err := tt.Click("切换插件 pdf"); err != nil {
		t.Fatalf("toggle pdf in project scope: %v", err)
	}
	tt.Frame()
	overrides := app.PluginStore.WorkspacePluginOverrides(key)
	if enabled, ok := overrides["pdf@"+plugin.OfficialMarketplaceID]; !ok || enabled {
		t.Fatalf("project override = %+v, want pdf=false", overrides)
	}
	userEnabledPath := filepath.Join(app.PluginStore.BaseDir(), plugin.EnabledPluginsFile)
	data, err := os.ReadFile(userEnabledPath)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Plugins map[string]bool `json:"plugins"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if !state.Plugins["pdf@"+plugin.OfficialMarketplaceID] {
		t.Fatalf("user enabled state must stay true, got %v", state.Plugins)
	}
}

// TestSettingsPluginsProjectOverrideRestore 覆盖「恢复用户默认」。
func TestSettingsPluginsProjectOverrideRestore(t *testing.T) {
	app := newFixtureApp(t)
	projectPath := t.TempDir()
	app.Projects = []*ProjectItem{{ID: "p1", Name: "项目 A", Path: projectPath}}
	key := plugin.NormalizeWorkspaceKey(projectPath)
	pdfID := "pdf@" + plugin.OfficialMarketplaceID
	if err := app.PluginStore.SetPluginEnabledForWorkspace(key, pdfID, false); err != nil {
		t.Fatal(err)
	}
	app.OpenSettings(SettingsSectionPlugin)
	app.selectPluginScopeProject(app.Projects[0])

	tt := ui.NewTesterWith(app.View, 1400, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("Restore user default pdf"); !ok {
		t.Fatal("project override should expose restore action")
	}
	if err := tt.Click("Restore user default pdf"); err != nil {
		t.Fatalf("restore user default: %v", err)
	}
	tt.Frame()
	if got := app.PluginStore.WorkspacePluginOverrides(key); len(got) != 0 {
		t.Fatalf("override should be cleared, got %+v", got)
	}
}

// TestSettingsPluginsProjectScopeHidesStaleDiagnostics 诊断只对当前绑定的项目展示。
func TestSettingsPluginsProjectScopeHidesStaleDiagnostics(t *testing.T) {
	app := newFixtureApp(t)
	projectPath := t.TempDir()
	app.Projects = []*ProjectItem{{ID: "p1", Name: "项目 A", Path: projectPath}}
	app.boundProjectPath = t.TempDir() // 当前运行的是另一个项目
	app.PluginDiagnostics = func() []plugin.DiagnosticItem {
		return []plugin.DiagnosticItem{{PluginID: "pdf@zcode-plugins-official", Severity: "error", Message: "boom"}}
	}
	app.OpenSettings(SettingsSectionPlugin)
	app.selectPluginScopeProject(app.Projects[0])

	tt := ui.NewTesterWith(app.View, 1400, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("诊断来自当前运行工作区") {
		t.Fatal("stale diagnostics should be replaced by a hint")
	}
	if tt.HasText("boom") {
		t.Fatal("diagnostics from another project must not be shown")
	}
}

// TestSettingsPluginsScopeSnapshot 写出插件页项目 Scope 菜单快照，便于人工核对。
func TestSettingsPluginsScopeSnapshot(t *testing.T) {
	app := newFixtureApp(t)
	app.Projects = []*ProjectItem{
		{ID: "p1", Name: "CoFellow", Path: t.TempDir()},
		{ID: "p2", Name: "ZCode", Path: t.TempDir()},
	}
	app.OpenSettings(SettingsSectionPlugin)
	tt := ui.NewTesterWith(app.View, 1400, 1200, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Plugin Scope: 本机 · 用户"); err != nil {
		t.Fatalf("open plugin scope menu: %v", err)
	}
	tt.Frame()
	savePNG(t, "/tmp/cofellow_settings_plugins_scope.png", tt.Image())
}

// TestSettingsPluginsProjectScopeSnapshot 写出项目 Scope 列表快照（含项目覆盖标签）。
func TestSettingsPluginsProjectScopeSnapshot(t *testing.T) {
	app := newFixtureApp(t)
	projectPath := t.TempDir()
	app.Projects = []*ProjectItem{{ID: "p1", Name: "CoFellow", Path: projectPath}}
	key := plugin.NormalizeWorkspaceKey(projectPath)
	if err := app.PluginStore.SetPluginEnabledForWorkspace(key, "pdf@"+plugin.OfficialMarketplaceID, false); err != nil {
		t.Fatal(err)
	}
	app.OpenSettings(SettingsSectionPlugin)
	app.selectPluginScopeProject(app.Projects[0])
	tt := ui.NewTesterWith(app.View, 1400, 1400, ui.TesterOptions{Dark: true})
	tt.Frame()
	savePNG(t, "/tmp/cofellow_settings_plugins_project.png", tt.Image())
}

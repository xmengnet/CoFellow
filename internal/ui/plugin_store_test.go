package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/config"
	"zcode-go/internal/plugin"
)

// fixturePlugin 构造一个与 CoFellow 插件存储一致的目录：
//
//	<root>/plugins/enabled_plugins.json              （启用态，CoFellow 自有）
//	<root>/plugins/known_marketplaces.json
//	<root>/plugins/installed_plugins.json
//	<root>/plugins/marketplaces/<id>/marketplace.json
//	<root>/plugins/cache/<marketplace>/<name>/<version>/  （内置插件实体）
//
// 注意不再写 <root>/config.json：启用态已从原版 ZCode 的 config.json 迁到
// CoFellow 自己的 enabled_plugins.json（见 internal/plugin/store.go）。
func fixturePlugin(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	pluginRoot := filepath.Join(root, "plugins")
	for _, dir := range []string{
		filepath.Join(pluginRoot, "marketplaces", "zcode-plugins-official"),
		filepath.Join(pluginRoot, "marketplaces", "my-market"),
		filepath.Join(pluginRoot, "cache", "zcode-plugins-official", "pdf", "0.2.2"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	// 内置插件实体（真实 manifest 语义：skills 目录 + ui.surfaces）
	pdfDir := filepath.Join(pluginRoot, "cache", "zcode-plugins-official", "pdf", "0.2.2")
	writeFile(t, filepath.Join(pdfDir, ".zcode-plugin", "plugin.json"), `{
	  "name": "pdf",
	  "version": "0.2.2",
	  "description": "PDF production skills",
	  "skills": "skills",
	  "ui": {"surfaces": [{"id": "pdf", "title": {"zh-CN": "PDF"}}]}
	}`)
	writeFile(t, filepath.Join(pdfDir, "skills", "pdf-report", "SKILL.md"),
		"---\nname: pdf-report\ndescription: 生成 PDF 报告\n---\n正文")

	// 官方市场目录：一个内置（filesystem + cachePath）、一个 CDN（url+zip）、一个社区条目
	writeFile(t, filepath.Join(pluginRoot, "marketplaces", "zcode-plugins-official", "marketplace.json"), `{
	  "name": "zcode-plugins-official",
	  "plugins": [
	    {
	      "name": "pdf",
	      "version": "0.2.2",
	      "category": "productivity",
	      "publisherType": "official",
	      "displayName": "PDF",
	      "description": "PDF production skills and a PDF viewer panel.",
	      "source": "filesystem",
	      "cachePath": "`+filepath.ToSlash(pdfDir)+`",
	      "componentTypes": ["ui", "skill"]
	    },
	    {
	      "name": "github",
	      "version": "0.1.4",
	      "category": "developer-tools",
	      "publisherType": "official",
	      "description": "GitHub CLI workflows.",
	      "source": {"source": "url", "type": "zip", "url": "https://example.invalid/github.zip", "sha256": "deadbeef"},
	      "componentTypes": ["skill"]
	    },
	    {
	      "name": "autoresearch",
	      "version": "0.1.0",
	      "category": "developer-tools",
	      "publisherType": "community",
	      "description": "Autonomous experiment loop.",
	      "source": {"source": "url", "type": "zip", "url": "https://example.invalid/autoresearch.zip", "sha256": "deadbeef"},
	      "componentTypes": ["skill"]
	    }
	  ]
	}`)

	// 用户自己添加的第二个市场（不再是历史版本自动种入的 Claude 市场：
	// 那个源已被 PruneAutoSeededMarketplaces 移除，用它会掩盖真实行为）。
	writeFile(t, filepath.Join(pluginRoot, "marketplaces", "my-market", "marketplace.json"), `{
	  "name": "my-market",
	  "plugins": [
	    {"name": "playwright", "category": "development", "description": "Browser automation.",
	     "source": {"source": "git-subdir", "repo": "example/plugins", "path": "plugins/playwright"}}
	  ]
	}`)

	writeFile(t, filepath.Join(pluginRoot, "known_marketplaces.json"), `{
	  "version": 1,
	  "marketplaces": [
	    {"id": "zcode-plugins-official", "name": "zcode-plugins-official", "pluginCount": 3},
	    {"id": "my-market", "name": "my-market", "pluginCount": 1}
	  ]
	}`)

	// 已安装：pdf（安装记录只存安装事实；启用态在 enabled_plugins.json）
	writeFile(t, filepath.Join(pluginRoot, "installed_plugins.json"), `{
	  "version": 1,
	  "plugins": [
	    {"id": "pdf@zcode-plugins-official", "name": "pdf", "marketplace": "zcode-plugins-official",
	     "version": "0.2.2", "installPath": "`+filepath.ToSlash(pdfDir)+`", "scope": "user"}
	  ]
	}`)

	writeFile(t, filepath.Join(pluginRoot, "enabled_plugins.json"), `{"version": 1, "plugins": {"pdf@zcode-plugins-official": true}}`)

	t.Setenv("COFELLOW_PLUGIN_DIR", pluginRoot)
	prevHome := config.AppHome()
	config.SetCustomAppHome(filepath.Join(root, "cofellow"))
	// 还原到调用前的值：ResetAppHome 会回落到真实 ~/.cofellow，污染用户数据。
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	return pluginRoot
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func newFixtureApp(t *testing.T) *ChatApp {
	t.Helper()
	fixturePlugin(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.InitPluginStore()
	return app
}

func TestPluginStore_LoadsRealCatalogs(t *testing.T) {
	app := newFixtureApp(t)

	if got := len(app.PluginStoreState.Catalogs); got != 2 {
		t.Fatalf("expected 2 marketplaces loaded, got %d", got)
	}

	official := app.PluginStoreState.officialCatalog()
	if official == nil {
		t.Fatal("official catalog missing")
	}
	if len(official.Plugins) != 3 {
		t.Fatalf("expected 3 official entries, got %d", len(official.Plugins))
	}

	// 不再有「公开 / 社区 / 个人」分段：两个市场的条目全部出现在同一个列表里。
	if got := len(app.PluginStoreState.FilterPlugins()); got != 4 {
		t.Errorf("list should show all 4 entries across marketplaces, got %d", got)
	}

	// 按插件类别分组：pdf(productivity) 进「应用插件」，其余三条进「开发者工具」。
	groups := map[string]int{}
	for _, s := range app.PluginStoreState.GroupedPlugins() {
		groups[s.Name] = s.Total
	}
	if groups[PluginSectionApps] != 1 || groups[PluginSectionDev] != 3 {
		t.Errorf("expected apps=1 dev=3, got %v", groups)
	}
}

func TestPluginStore_SectionPagination(t *testing.T) {
	app := newFixtureApp(t)

	// 造一个超过一页的目录，确认首屏只渲染一页、Total 反映真实条数。
	var plugins []plugin.MarketplaceEntry
	for i := 0; i < pluginListPageSize*2+3; i++ {
		plugins = append(plugins, plugin.MarketplaceEntry{
			Name:     fmt.Sprintf("dev-%02d", i),
			Category: "developer-tools",
		})
	}
	app.PluginStoreState.Catalogs = []plugin.MarketplaceCatalog{{
		ID:   plugin.OfficialMarketplaceID,
		Name: "zcode-plugins-official",
		Catalog: &plugin.MarketplaceManifest{
			Name:    "zcode-plugins-official",
			Plugins: plugins,
		},
	}}

	section := findSection(t, app.PluginStoreState.GroupedPlugins(), PluginSectionDev)
	if section.Total != pluginListPageSize*2+3 {
		t.Fatalf("Total should be full count, got %d", section.Total)
	}
	if len(section.Items) != pluginListPageSize {
		t.Fatalf("first page should render %d items, got %d", pluginListPageSize, len(section.Items))
	}
	if !section.HasMore {
		t.Fatal("first page should report HasMore")
	}

	// 「显示更多」逐页追加。
	app.PluginStoreState.ShowMoreSection(PluginSectionDev)
	section = findSection(t, app.PluginStoreState.GroupedPlugins(), PluginSectionDev)
	if len(section.Items) != pluginListPageSize*2 {
		t.Fatalf("after one ShowMore expected %d items, got %d", pluginListPageSize*2, len(section.Items))
	}

	// 推进到超过总数的位置时全部展开且不再有更多。
	app.PluginStoreState.ShowMoreSection(PluginSectionDev)
	app.PluginStoreState.ShowMoreSection(PluginSectionDev)
	section = findSection(t, app.PluginStoreState.GroupedPlugins(), PluginSectionDev)
	if section.HasMore {
		t.Fatal("all items rendered, HasMore should be false")
	}
	if len(section.Items) != section.Total {
		t.Fatalf("expected %d items, got %d", section.Total, len(section.Items))
	}

	// 搜索不分页：命中结果全部返回（用户明确要全部结果）。
	app.PluginStoreState.SearchQuery = "dev-"
	section = findSection(t, app.PluginStoreState.GroupedPlugins(), PluginSectionDev)
	if section.HasMore || len(section.Items) != section.Total {
		t.Errorf("search results should not paginate, got %d/%d hasMore=%v",
			len(section.Items), section.Total, section.HasMore)
	}
}

// findSection 在分组结果里按名字取一段，缺失直接失败。
func findSection(t *testing.T, sections []PluginSection, name string) PluginSection {
	t.Helper()
	for _, s := range sections {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("section %q not found", name)
	return PluginSection{}
}

func TestPluginStore_InstalledStateFromRealStorage(t *testing.T) {
	app := newFixtureApp(t)

	// 已安装记录来自 installed_plugins.json，启用态来自 enabled_plugins.json
	inst, ok := app.IsPluginInstalled("pdf", plugin.OfficialMarketplaceID)
	if !ok {
		t.Fatal("expected pdf listed as installed")
	}
	if !inst.Enabled {
		t.Error("expected pdf enabled from enabled_plugins.json")
	}

	// 详情页能从真实安装目录读到 skills
	app.OpenPluginDetail(plugin.MarketplaceEntry{Name: "pdf", Version: "0.2.2", Category: "productivity"})
	manifest := app.PluginStoreState.SelectedManifest
	if manifest == nil {
		t.Fatal("expected manifest loaded from install dir")
	}
	if len(manifest.Skills) == 0 {
		t.Errorf("expected skills from real manifest, got %+v", manifest)
	}
}

func TestPluginStore_InstallBuiltinAdoptsCachePath(t *testing.T) {
	app := newFixtureApp(t)

	var pdfEntry plugin.MarketplaceEntry
	for _, p := range app.PluginStoreState.officialCatalog().Plugins {
		if p.Name == "pdf" {
			pdfEntry = p
		}
	}
	if pdfEntry.Name == "" {
		t.Fatal("pdf entry missing")
	}
	if pdfEntry.CachePath == "" {
		t.Fatal("expected cachePath on builtin entry")
	}

	outcome, err := plugin.InstallFromCatalog(
		t.Context(), app.PluginStore, plugin.OfficialMarketplaceID, pdfEntry, nil)
	if err != nil {
		t.Fatalf("install builtin failed: %v", err)
	}
	if outcome.Record.InstallPath != pdfEntry.CachePath {
		t.Errorf("builtin install should adopt cachePath, got %s", outcome.Record.InstallPath)
	}
}

func TestPluginStore_CannotInstallUnreachableCDN(t *testing.T) {
	app := newFixtureApp(t)

	var github plugin.MarketplaceEntry
	for _, p := range app.PluginStoreState.officialCatalog().Plugins {
		if p.Name == "github" {
			github = p
		}
	}

	// 不可达地址必须返回错误，且不得留下安装记录（不能假装装好了）
	if _, err := plugin.InstallFromCatalog(
		t.Context(), app.PluginStore, plugin.OfficialMarketplaceID, github, nil); err == nil {
		t.Fatal("expected install to fail for unreachable CDN url")
	}
	if _, ok := app.IsPluginInstalled("github", plugin.OfficialMarketplaceID); ok {
		t.Error("failed install must not write an installed record")
	}
}

func TestPluginStore_TogglePersistsEnabledPlugins(t *testing.T) {
	app := newFixtureApp(t)

	id := "pdf@" + plugin.OfficialMarketplaceID
	app.TogglePluginEnable(id)

	inst, _ := app.IsPluginInstalled("pdf", plugin.OfficialMarketplaceID)
	if inst.Enabled {
		t.Fatal("expected pdf disabled after toggle")
	}

	enabledPath := filepath.Join(app.PluginStore.BaseDir(), "enabled_plugins.json")
	data, err := os.ReadFile(enabledPath)
	if err != nil {
		t.Fatalf("read enabled_plugins.json: %v", err)
	}
	var cfg struct {
		Plugins map[string]bool `json:"plugins"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse enabled_plugins.json: %v", err)
	}
	if cfg.Plugins[id] {
		t.Errorf("enabled plugins should record disabled plugin as false, got %v", cfg.Plugins)
	}
}

func TestPluginStore_SectionCollapseAndSearch(t *testing.T) {
	app := newFixtureApp(t)

	app.PluginStoreState.ToggleSection(PluginSectionDev)
	for _, s := range app.PluginStoreState.GroupedPlugins() {
		if s.Name == PluginSectionDev && !s.Collapsed {
			t.Errorf("dev section should be collapsed")
		}
	}

	app.PluginStoreState.SearchQuery = "github"
	if got := len(app.PluginStoreState.FilterPlugins()); got != 1 {
		t.Errorf("search 'github' should match 1 plugin, got %d", got)
	}

	app.PluginStoreState.SearchQuery = "不存在的关键字"
	if got := len(app.PluginStoreState.FilterPlugins()); got != 0 {
		t.Errorf("unmatched search should return 0, got %d", got)
	}
}

func TestPluginStore_ExportVisualSnapshot(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenPluginStore()

	tt := ui.NewTesterWith(app.View, 1280, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("插件市场") {
		t.Errorf("expected title, texts=%v", tt.Texts())
	}

	img := tt.Image()
	if img == nil {
		t.Fatal("expected framebuffer image")
	}
	darkPath := filepath.Join(os.TempDir(), "cofellow_plugin_store_dark.png")
	savePNG(t, darkPath, img)
	t.Logf("✨ plugin store (dark) snapshot: %s", darkPath)

	lightTT := ui.NewTesterWith(app.View, 1280, 860, ui.TesterOptions{Dark: false})
	lightTT.Frame()
	if lightImg := lightTT.Image(); lightImg != nil {
		lightPath := filepath.Join(os.TempDir(), "cofellow_plugin_store_light.png")
		savePNG(t, lightPath, lightImg)
		t.Logf("✨ plugin store (light) snapshot: %s", lightPath)
	}
}

func TestEntryUpdateAvailable(t *testing.T) {
	installed := &plugin.InstalledPluginRecord{Version: "1.0.0"}

	if !entryUpdateAvailable(plugin.MarketplaceEntry{Version: "1.0.1"}, installed) {
		t.Errorf("newer catalog version should be updatable")
	}
	if entryUpdateAvailable(plugin.MarketplaceEntry{Version: "1.0.0"}, installed) {
		t.Errorf("same version must not be updatable")
	}
	if entryUpdateAvailable(plugin.MarketplaceEntry{Version: "2.0.0", CachePath: "/builtin"}, installed) {
		t.Errorf("builtin plugins must not offer online update")
	}
	if entryUpdateAvailable(plugin.MarketplaceEntry{Version: "2.0.0"}, nil) {
		t.Errorf("not-installed plugin must not offer update")
	}
}

func TestUserConfigDefaultString(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{in: "abc", want: "abc"},
		{in: true, want: "true"},
		{in: false, want: "false"},
		{in: float64(42), want: "42"},
		{in: 2.5, want: "2.5"},
		{in: nil, want: ""},
	}

	for _, tc := range cases {
		if got := userConfigDefaultString(tc.in); got != tc.want {
			t.Errorf("userConfigDefaultString(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestPluginUserConfigRoundTrip 覆盖配置弹窗的完整读写路径：
// 默认值填充、必填校验、保存落盘与内置插件补记录。
func TestPluginUserConfigRoundTrip(t *testing.T) {
	pluginRoot := fixturePlugin(t)

	pdfDir := filepath.Join(pluginRoot, "cache", "zcode-plugins-official", "pdf", "0.2.2")
	writeFile(t, filepath.Join(pdfDir, ".zcode-plugin", "plugin.json"), `{
	  "name": "pdf",
	  "version": "0.2.2",
	  "userConfig": {
	    "apiKey": {"type": "string", "title": "API Key", "sensitive": true, "required": true},
	    "port": {"type": "number", "default": 8080}
	  }
	}`)

	app := NewChatApp(nil, nil, nil, nil)
	app.InitPluginStore()

	entry := plugin.MarketplaceEntry{Name: "pdf", Version: "0.2.2", CachePath: pdfDir}
	app.OpenPluginUserConfig(entry)
	state := &app.PluginStoreState

	if !state.UserConfigOpen {
		t.Fatal("expected config modal to open")
	}
	if got := *state.UserConfigValues["port"]; got != "8080" {
		t.Errorf("expected default port 8080, got %q", got)
	}

	// 必填项为空时拒绝保存。
	app.SavePluginUserConfig()
	if state.UserConfigError == "" {
		t.Fatalf("expected required-field error, modal closed=%v", !state.UserConfigOpen)
	}

	*state.UserConfigValues["apiKey"] = "key-123"
	*state.UserConfigValues["port"] = "9090"
	app.SavePluginUserConfig()

	if state.UserConfigOpen {
		t.Errorf("modal should close after successful save")
	}
	record, ok := app.PluginStore.GetInstalled("pdf@" + plugin.OfficialMarketplaceID)
	if !ok {
		t.Fatalf("expected installed record after saving config")
	}
	if record.UserConfig["apiKey"] != "key-123" || record.UserConfig["port"] != "9090" {
		t.Errorf("unexpected persisted config: %+v", record.UserConfig)
	}
}

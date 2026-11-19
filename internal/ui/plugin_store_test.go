package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/config"
	"zcode-go/internal/plugin"
)

// fixturePlugin 构造一个与真实 ZCode 存储一致的插件存储根目录：
//
//	<root>/config.json                          （plugins.enabledPlugins）
//	<root>/plugins/known_marketplaces.json
//	<root>/plugins/installed_plugins.json
//	<root>/plugins/marketplaces/<id>/marketplace.json
//	<root>/plugins/cache/<marketplace>/<name>/<version>/  （内置插件实体）
func fixturePlugin(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	pluginRoot := filepath.Join(root, "plugins")
	for _, dir := range []string{
		filepath.Join(pluginRoot, "marketplaces", "zcode-plugins-official"),
		filepath.Join(pluginRoot, "marketplaces", "claude-plugins-official"),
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

	// 个人来源市场：Claude 官方
	writeFile(t, filepath.Join(pluginRoot, "marketplaces", "claude-plugins-official", "marketplace.json"), `{
	  "name": "claude-plugins-official",
	  "plugins": [
	    {"name": "playwright", "category": "development", "description": "Browser automation.",
	     "source": {"source": "git-subdir", "repo": "anthropics/claude-plugins-official", "path": "external_plugins/playwright"}}
	  ]
	}`)

	writeFile(t, filepath.Join(pluginRoot, "known_marketplaces.json"), `{
	  "version": 1,
	  "marketplaces": [
	    {"id": "zcode-plugins-official", "name": "zcode-plugins-official", "pluginCount": 3},
	    {"id": "claude-plugins-official", "name": "claude-plugins-official", "pluginCount": 1}
	  ]
	}`)

	// 已安装：pdf（真实 ZCode 不写 enabled，启用态在 config.json）
	writeFile(t, filepath.Join(pluginRoot, "installed_plugins.json"), `{
	  "version": 1,
	  "plugins": [
	    {"id": "pdf@zcode-plugins-official", "name": "pdf", "marketplace": "zcode-plugins-official",
	     "version": "0.2.2", "installPath": "`+filepath.ToSlash(pdfDir)+`", "scope": "user"}
	  ]
	}`)

	writeFile(t, filepath.Join(root, "config.json"), `{"plugins": {"enabledPlugins": {"pdf@zcode-plugins-official": true}}}`)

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

	// 公开分段只含 official；社区只含 community
	app.PluginStoreState.ActiveSegment = 0
	if got := len(app.PluginStoreState.FilterPlugins()); got != 2 {
		t.Errorf("public segment should list 2 official plugins, got %d", got)
	}
	app.PluginStoreState.ActiveSegment = 1
	if got := len(app.PluginStoreState.FilterPlugins()); got != 1 {
		t.Errorf("community segment should list 1 plugin, got %d", got)
	}

	// 个人分段来自官方市场之外的市场
	app.PluginStoreState.ActiveSegment = 2
	personal := app.PluginStoreState.FilterSourcedPlugins()
	if len(personal) != 1 || personal[0].Marketplace != plugin.ClaudeMarketplaceID {
		t.Fatalf("personal segment should list claude entry, got %+v", personal)
	}

	// 公开分段按「应用插件 / 开发者工具」分组
	app.PluginStoreState.ActiveSegment = 0
	names := map[string]bool{}
	for _, s := range app.PluginStoreState.GroupedPlugins() {
		names[s.Name] = true
	}
	if !names[PluginSectionApps] || !names[PluginSectionDev] {
		t.Errorf("expected both sections, got %v", names)
	}
}

func TestPluginStore_InstalledStateFromRealStorage(t *testing.T) {
	app := newFixtureApp(t)

	// 已安装记录来自 installed_plugins.json，启用态来自 config.json
	inst, ok := app.IsPluginInstalled("pdf", plugin.OfficialMarketplaceID)
	if !ok {
		t.Fatal("expected pdf listed as installed")
	}
	if !inst.Enabled {
		t.Error("expected pdf enabled from config.json enabledPlugins")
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

	configPath := filepath.Join(filepath.Dir(app.PluginStore.BaseDir()), "config.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	var cfg struct {
		Plugins struct {
			EnabledPlugins map[string]bool `json:"enabledPlugins"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse config.json: %v", err)
	}
	if cfg.Plugins.EnabledPlugins[id] {
		t.Errorf("enabledPlugins should drop disabled plugin, got %v", cfg.Plugins.EnabledPlugins)
	}
}

func TestPluginStore_SectionCollapseAndSearch(t *testing.T) {
	app := newFixtureApp(t)

	app.PluginStoreState.ActiveSegment = 0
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

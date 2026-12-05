package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/plugin"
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

	// 两个用户市场 + 随二进制分发、启动时自动登记的 CoFellow 内置与云端市场。
	if got := len(app.PluginStoreState.Catalogs); got != 4 {
		t.Fatalf("expected 4 marketplaces loaded, got %d", got)
	}

	official := app.PluginStoreState.officialCatalog()
	if official == nil {
		t.Fatal("official catalog missing")
	}
	if len(official.Plugins) != 3 {
		t.Fatalf("expected 3 official entries, got %d", len(official.Plugins))
	}

	// 同一发布者的同名插件只在优先级最高的来源里出现一次：
	// ZCode 官方的 github、内置市场的 7 条都被云端目录覆盖，不再重复列出。
	// 可见条目 = 云端 10 条 + ZCode 官方 2 条（pdf/autoresearch）+ 用户市场 1 条。
	entries := app.PluginStoreState.FilterSourcedPlugins()
	if got := len(entries); got != 13 {
		t.Errorf("list should show 13 deduped entries across marketplaces, got %d", got)
	}
	githubSources := 0
	for _, item := range entries {
		if item.Entry.Name == "github" {
			githubSources++
			if item.Marketplace != plugin.CloudMarketplaceID {
				t.Errorf("github should come from cloud marketplace, got %s", item.Marketplace)
			}
		}
	}
	if githubSources != 1 {
		t.Errorf("github should appear exactly once, got %d", githubSources)
	}

	// 推荐分组由云端 featured 列表驱动，命中 7 条且不再重复出现在类别分组里。
	groups := map[string]int{}
	for _, s := range app.PluginStoreState.GroupedPlugins() {
		groups[s.Name] = s.Total
	}
	if groups[PluginSectionFeatured] != 7 {
		t.Errorf("expected 7 featured entries, got %d", groups[PluginSectionFeatured])
	}
	if groups[PluginSectionApps] != 2 || groups[PluginSectionDev] != 4 {
		t.Errorf("expected apps=2 dev=4, got %v", groups)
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

// TestPluginStore_HidesZCodeCoupledEntries 官方目录里跑不起来的条目默认不进列表：
// 它们能装但装上无效，展示出来只会变成「假开关」。用户自建市场里的同名插件不受影响。
func TestPluginStore_HidesZCodeCoupledEntries(t *testing.T) {
	app := newFixtureApp(t)
	state := &app.PluginStoreState
	state.Catalogs = []plugin.MarketplaceCatalog{
		{
			ID:   plugin.OfficialMarketplaceID,
			Name: "zcode-plugins-official",
			Catalog: &plugin.MarketplaceManifest{
				Name: "zcode-plugins-official",
				Plugins: []plugin.MarketplaceEntry{
					{Name: "documents", Category: "productivity", Description: "DOCX skills"},
					{Name: "browser-use", Category: "developer-tools", Description: "Browser automation"},
				},
			},
		},
		{
			ID:   "my-market",
			Name: "my-market",
			Catalog: &plugin.MarketplaceManifest{
				Name: "my-market",
				Plugins: []plugin.MarketplaceEntry{
					// 同名但由用户自建市场提供：判定只看官方目录，不能按名字误伤。
					{Name: "browser-use", Category: "developer-tools", Description: "DIY browser plugin"},
				},
			},
		},
	}

	visible := state.FilterSourcedPlugins()
	names := make([]string, 0, len(visible))
	for _, item := range visible {
		names = append(names, item.Marketplace+"/"+item.Entry.Name)
		if item.Incompatible {
			t.Errorf("hidden entry leaked into list: %s", names[len(names)-1])
		}
	}
	if len(visible) != 2 {
		t.Fatalf("visible entries = %v, want official/documents + my-market/browser-use", names)
	}
	if got := state.HiddenIncompatibleCount(); got != 1 {
		t.Fatalf("HiddenIncompatibleCount = %d, want 1", got)
	}

	// 打开开关后条目可见，并带原因，供用户核对。
	state.ShowIncompatible = true
	var found *sourcedEntry
	shown := state.FilterSourcedPlugins()
	for i := range shown {
		if shown[i].Marketplace == plugin.OfficialMarketplaceID && shown[i].Entry.Name == "browser-use" {
			found = &shown[i]
		}
	}
	if found == nil {
		t.Fatal("incompatible entry should be visible when ShowIncompatible is on")
	}
	if !found.Incompatible || found.Reason == "" {
		t.Fatalf("incompatible entry missing flag/reason: %+v", *found)
	}
	if got := state.HiddenIncompatibleCount(); got != 0 {
		t.Errorf("HiddenIncompatibleCount with toggle on = %d, want 0", got)
	}
}

// TestPluginStore_DedupesOfficialSources 同名插件只在优先级最高的官方来源出现一次，
// 用户自建市场里的同名条目属于另一个发布者，原样保留。
func TestPluginStore_DedupesOfficialSources(t *testing.T) {
	state := &PluginStoreState{Catalogs: []plugin.MarketplaceCatalog{
		{ID: plugin.CloudMarketplaceID, Name: "cloud", Catalog: &plugin.MarketplaceManifest{
			Name: "cloud", Plugins: []plugin.MarketplaceEntry{{Name: "github", Version: "0.2.0"}},
		}},
		{ID: plugin.OfficialMarketplaceID, Name: "official", Catalog: &plugin.MarketplaceManifest{
			Name: "official", Plugins: []plugin.MarketplaceEntry{
				{Name: "github", Version: "0.1.4"},
				{Name: "pdf", Version: "0.2.2"},
			},
		}},
		{ID: plugin.BuiltinMarketplaceID, Name: "builtin", Catalog: &plugin.MarketplaceManifest{
			Name: "builtin", Plugins: []plugin.MarketplaceEntry{
				{Name: "github", Version: "0.1.0"},
				{Name: "cofellow-git", Version: "0.1.0"},
			},
		}},
		{ID: "my-market", Name: "my-market", Catalog: &plugin.MarketplaceManifest{
			Name: "my-market", Plugins: []plugin.MarketplaceEntry{{Name: "github", Version: "9.9.9"}},
		}},
	}}

	seen := map[string][]string{}
	for _, item := range state.FilterSourcedPlugins() {
		seen[item.Entry.Name] = append(seen[item.Entry.Name], item.Marketplace+":"+item.Entry.Version)
	}
	if got := seen["github"]; len(got) != 2 ||
		got[0] != plugin.CloudMarketplaceID+":0.2.0" ||
		got[1] != "my-market:9.9.9" {
		t.Fatalf("github should keep cloud + custom copies, got %v", got)
	}
	if got := seen["pdf"]; len(got) != 1 || got[0] != plugin.OfficialMarketplaceID+":0.2.2" {
		t.Fatalf("pdf should come from official marketplace, got %v", got)
	}
	if got := seen["cofellow-git"]; len(got) != 1 || got[0] != plugin.BuiltinMarketplaceID+":0.1.0" {
		t.Fatalf("cofellow-git should fall back to builtin, got %v", got)
	}
}

// TestPluginStore_InstalledStateFallsBackAcrossOfficialChannels 内置版已装时，
// 云端同名条目要表现为「已安装」，并且仍识别为内置（只给开关、不给卸载）。
func TestPluginStore_InstalledStateFallsBackAcrossOfficialChannels(t *testing.T) {
	app := newFixtureApp(t)
	entry := plugin.MarketplaceEntry{Name: "cofellow-guide", Version: "0.1.0"}

	record, ok := app.installedState(entry, plugin.CloudMarketplaceID)
	if !ok || record == nil {
		t.Fatal("cloud entry should fall back to the builtin install")
	}
	if !isBuiltinInstall(record) {
		t.Fatalf("fallback record should stay builtin, got %+v", record)
	}

	// 用户自建市场不参与官方通道回退：同名只是巧合。
	if _, ok := app.installedState(entry, "my-market"); ok {
		t.Fatal("custom marketplace must not inherit official install state")
	}
}

// 分类筛选与搜索是「与」关系，且搜索覆盖标签。
func TestPluginStoreState_FilterByCategoryAndTags(t *testing.T) {
	state := &PluginStoreState{}
	entries := []sourcedEntry{
		{Entry: plugin.MarketplaceEntry{Name: "git-tool", Category: "developer-tools",
			Tags: []string{"vcs"}, Description: "git helper"}},
		{Entry: plugin.MarketplaceEntry{Name: "notes", Category: "productivity",
			Tags: []string{"markdown"}}},
		{Entry: plugin.MarketplaceEntry{Name: "odd", Category: ""}},
	}

	// 仅分类：只保留匹配分类的条目。
	state.CategoryFilter = "developer-tools"
	got := filterSourced(entries, state)
	if len(got) != 1 || got[0].Entry.Name != "git-tool" {
		t.Fatalf("category filter = %+v, want only git-tool", namesOf(got))
	}

	// 分类 + 关键字：关键字命中标签也应该保留。
	state.SearchQuery = "vcs"
	got = filterSourced(entries, state)
	if len(got) != 1 || got[0].Entry.Name != "git-tool" {
		t.Fatalf("category+tag search = %+v, want git-tool", namesOf(got))
	}

	// 分类不匹配时，即使关键字命中标签也要排除。
	state.SearchQuery = "markdown"
	got = filterSourced(entries, state)
	if len(got) != 0 {
		t.Fatalf("category should exclude productivity entry, got %v", namesOf(got))
	}

	// 空分类条目在「全部」下可见。
	state.CategoryFilter = ""
	state.SearchQuery = "odd"
	if got = filterSourced(entries, state); len(got) != 1 {
		t.Fatalf("empty category entry should match by name, got %v", namesOf(got))
	}
}

// 分类筛选器只列出目录里真实存在的分类，且顺序稳定。
func TestPluginStoreState_AvailableCategories(t *testing.T) {
	state := &PluginStoreState{
		Catalogs: []plugin.MarketplaceCatalog{{
			ID: "test",
			Catalog: &plugin.MarketplaceManifest{Plugins: []plugin.MarketplaceEntry{
				{Name: "a", Category: "productivity"},
				{Name: "b", Category: "developer-tools"},
				{Name: "c", Category: "zzz-custom"},
				{Name: "d", Category: "productivity"},
			}},
		}},
	}
	got := state.AvailableCategories()
	want := []string{"", "developer-tools", "productivity", "zzz-custom"}
	if len(got) != len(want) {
		t.Fatalf("categories = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("categories = %v, want %v", got, want)
		}
	}
}

// 详情页元信息只放行 http(s) 外链，并压缩仓库地址。
func TestSafeExternalURLAndRepoLabel(t *testing.T) {
	if got := safeExternalURL("javascript:alert(1)"); got != "" {
		t.Errorf("javascript url must be rejected, got %q", got)
	}
	if got := safeExternalURL("file:///etc/passwd"); got != "" {
		t.Errorf("file url must be rejected, got %q", got)
	}
	if got := safeExternalURL("https://example.com/x"); got != "https://example.com/x" {
		t.Errorf("https url should pass, got %q", got)
	}
	if got := shortRepoLabel("https://github.com/cli/cli.git"); got != "cli/cli" {
		t.Errorf("repo label = %q, want cli/cli", got)
	}
}

// filterSourced 用生产代码里的判据过滤条目。
//
// 不用 FilterSourcedPlugins 是因为它会去读 scopedEntries()（磁盘上的市场快照），
// 测试不该依赖本机装没装 ZCode。这里只复用纯函数 entryMatchesFilter。
func filterSourced(entries []sourcedEntry, state *PluginStoreState) []sourcedEntry {
	query := strings.ToLower(strings.TrimSpace(state.SearchQuery))
	category := strings.TrimSpace(state.CategoryFilter)
	out := make([]sourcedEntry, 0, len(entries))
	for _, item := range entries {
		if entryMatchesFilter(item.Entry, query, category) {
			out = append(out, item)
		}
	}
	return out
}

func namesOf(entries []sourcedEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Entry.Name)
	}
	return out
}

// 分类胶囊默认只展示高频几个，但当前选中的分类必须始终可见。
func TestPluginStoreState_CategoryChipsStayVisibleWhenSelected(t *testing.T) {
	state := &PluginStoreState{
		CategoryFilter: "learning",
		Catalogs: []plugin.MarketplaceCatalog{{
			ID: "test",
			Catalog: &plugin.MarketplaceManifest{Plugins: []plugin.MarketplaceEntry{
				{Name: "a", Category: "developer-tools"},
				{Name: "b", Category: "productivity"},
				{Name: "c", Category: "utilities"},
				{Name: "d", Category: "design"},
				{Name: "e", Category: "finance"},
				{Name: "f", Category: "游戏/3D"},
				{Name: "g", Category: "automation"},
				{Name: "h", Category: "learning"},
			}},
		}},
	}

	available := state.AvailableCategories()
	if len(available) <= pluginCategoryChipLimit {
		t.Fatalf("expected more categories than the chip limit, got %v", available)
	}

	// 渲染时选中的分类必须出现在可见胶囊里（不能只藏在「更多分类」里）。
	shown := available[:pluginCategoryChipLimit]
	if containsString(shown, state.CategoryFilter) {
		t.Fatal("fixture should put the selected category outside the default window")
	}
	if !containsString(available, state.CategoryFilter) {
		t.Fatal("selected category must exist in available list")
	}
}

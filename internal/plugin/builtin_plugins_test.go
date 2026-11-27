package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"zcode-go/internal/skills"
)

// TestBuiltinCofellowGuideProjectsSkills 内置指南必须作为「内置插件」出现，
// 并把 6 个诊断技能投影进技能注册表（插件为容器、技能为组件的模型）。
func TestBuiltinCofellowGuideProjectsSkills(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", filepath.Join(tmpDir, "store"))
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	var found *EffectivePlugin
	for _, p := range store.EffectivePlugins() {
		if p.Name == "cofellow-guide" {
			copied := p
			found = &copied
		}
	}
	if found == nil {
		t.Fatal("builtin cofellow-guide not in EffectivePlugins")
	}
	if !found.Builtin || !found.Enabled {
		t.Fatalf("builtin guide = %+v, want builtin+enabled", found)
	}

	reg := skills.NewRegistry()
	count := LoadPluginSkills(store, reg)
	if count < 6 {
		t.Fatalf("LoadPluginSkills count = %d, want at least 6", count)
	}
	guide, ok := reg.Get("cofellow-configuration-guide")
	if !ok {
		t.Fatal("cofellow-configuration-guide not registered")
	}
	if guide.PluginName != "cofellow-guide" || guide.Source != skills.SourcePlugin || !guide.Enabled {
		t.Fatalf("guide skill = %+v", guide)
	}
	search, ok := reg.Get("web-search")
	if !ok {
		t.Fatal("web-search skill not registered from cofellow-search")
	}
	if search.PluginName != "cofellow-search" || !search.Enabled {
		t.Fatalf("search skill = %+v", search)
	}
}

// TestBuiltinCreatorsProjectSkills 两个内置生成器必须自带 CoFellow 品牌的技能，
// 并保留 `plugin-creator` / `skill-creator` 这两个技能名（UI 的「新建」入口按名查找）。
func TestBuiltinCreatorsProjectSkills(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", filepath.Join(tmpDir, "store"))
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	reg := skills.NewRegistry()
	if count := LoadPluginSkills(store, reg); count < 9 {
		t.Fatalf("LoadPluginSkills count = %d, want at least 9", count)
	}

	for pluginName, skillName := range map[string]string{
		"cofellow-plugin-creator": "plugin-creator",
		"cofellow-skill-creator":  "skill-creator",
	} {
		sk, ok := reg.Get(skillName)
		if !ok {
			t.Fatalf("%s not registered from %s", skillName, pluginName)
		}
		if sk.PluginName != pluginName {
			t.Fatalf("%s plugin = %q, want %q", skillName, sk.PluginName, pluginName)
		}
	}

	// 原版同名插件必须被门控跳过，否则两套技能同名、路径口径还互相矛盾。
	for _, name := range []string{"plugin-creator", "skill-creator"} {
		if _, coupled := IsZCodeCoupledPlugin(name); !coupled {
			t.Fatalf("original %s must be gated out", name)
		}
	}
}

// TestEffectivePluginsHidesUnsupportedBuiltins 官方内置里纯 Go 端跑不起来的条目
// 不再进入「设置 → 插件 → 内置」，避免假开关；可用条目仍保留。
func TestEffectivePluginsHidesUnsupportedBuiltins(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", filepath.Join(tmpDir, "store"))
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	makePluginDir := func(name string) string {
		dir := filepath.Join(tmpDir, "cache", name)
		if err := os.MkdirAll(filepath.Join(dir, ".zcode-plugin"), 0o755); err != nil {
			t.Fatalf("mkdir plugin: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".zcode-plugin", "plugin.json"),
			[]byte(`{"name":"`+name+`","version":"1.0.0"}`), 0o644); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
		return dir
	}
	browserDir := makePluginDir("browser-use")
	documentsDir := makePluginDir("documents")

	if err := store.AddMarketplace(KnownMarketplaceRecord{
		ID: "test-market", Name: "test-market",
		Source: MarketplaceSource{Type: SourceTypeURL, URL: "https://example.invalid/marketplace.json"},
	}); err != nil {
		t.Fatalf("AddMarketplace: %v", err)
	}
	if err := store.SaveMarketplaceCatalog("test-market", &MarketplaceManifest{
		Name: "test-market",
		Plugins: []MarketplaceEntry{
			{Name: "browser-use", Version: "1.0.0", CachePath: browserDir},
			{Name: "documents", Version: "1.0.0", CachePath: documentsDir},
		},
	}); err != nil {
		t.Fatalf("SaveMarketplaceCatalog: %v", err)
	}

	var sawBrowser, sawDocuments bool
	for _, p := range store.EffectivePlugins() {
		if p.Name == "browser-use" {
			sawBrowser = true
		}
		if p.Name == "documents" {
			sawDocuments = true
		}
	}
	if sawBrowser {
		t.Fatal("unsupported browser-use must not appear in builtin plugins")
	}
	if !sawDocuments {
		t.Fatal("supported documents must remain in builtin plugins")
	}
}

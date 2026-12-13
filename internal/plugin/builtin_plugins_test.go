package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/skills"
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

// TestBuiltinGitPluginProjectsSkills 内置 Git 工作流插件必须把四个技能
// 全部投影出来，且技能来源归属到 cofellow-git。
func TestBuiltinGitPluginProjectsSkills(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", filepath.Join(tmpDir, "store"))
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	reg := skills.NewRegistry()
	LoadPluginSkills(store, reg)

	for _, name := range []string{"git-commit", "git-clean-branches", "git-worktree", "git-rollback"} {
		sk, ok := reg.Get(name)
		if !ok {
			t.Fatalf("skill %s not registered from cofellow-git", name)
		}
		if sk.PluginName != "cofellow-git" {
			t.Fatalf("skill %s plugin = %q, want cofellow-git", name, sk.PluginName)
		}
		if !sk.Enabled {
			t.Fatalf("skill %s should be enabled by default", name)
		}
	}
}

// TestBuiltinReviewPluginProjectsSkills 内置代码审查插件必须注册 code-review 技能，
// 并带上按需读取的审查清单。
func TestBuiltinReviewPluginProjectsSkills(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", filepath.Join(tmpDir, "store"))
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	reg := skills.NewRegistry()
	LoadPluginSkills(store, reg)

	sk, ok := reg.Get("code-review")
	if !ok {
		t.Fatal("code-review skill not registered from cofellow-review")
	}
	if sk.PluginName != "cofellow-review" {
		t.Fatalf("code-review plugin = %q, want cofellow-review", sk.PluginName)
	}
	if !sk.Enabled {
		t.Fatal("code-review should be enabled by default")
	}

	checklist := filepath.Join(store.BaseDir(), "builtin", "cofellow-review", "0.1.1",
		"skills", "code-review", "references", "review-checklist.md")
	if _, err := os.Stat(checklist); err != nil {
		t.Fatalf("review checklist not extracted: %v", err)
	}
}

// TestBuiltinProjectDoctorPluginProjectsSkills 内置项目体检插件必须注册
// project-doctor 技能，并带上按需读取的命令矩阵。
func TestBuiltinProjectDoctorPluginProjectsSkills(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", filepath.Join(tmpDir, "store"))
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	reg := skills.NewRegistry()
	LoadPluginSkills(store, reg)

	sk, ok := reg.Get("project-doctor")
	if !ok {
		t.Fatal("project-doctor skill not registered from cofellow-project-doctor")
	}
	if sk.PluginName != "cofellow-project-doctor" {
		t.Fatalf("project-doctor plugin = %q, want cofellow-project-doctor", sk.PluginName)
	}
	if !sk.Enabled {
		t.Fatal("project-doctor should be enabled by default")
	}

	checks := filepath.Join(store.BaseDir(), "builtin", "cofellow-project-doctor", "0.1.1",
		"skills", "project-doctor", "references", "health-checks.md")
	if _, err := os.Stat(checks); err != nil {
		t.Fatalf("health checks reference not extracted: %v", err)
	}
}

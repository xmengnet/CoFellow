package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/skills"
)

// TestLoadPluginSkills_DoesNotOverrideUserSkill 插件技能必须低于用户级：
// 这是「刷新技能」路径与 ProjectAll 共用的注册规则，不能只在其中一条路径生效。
func TestLoadPluginSkills_DoesNotOverrideUserSkill(t *testing.T) {
	tmpDir := t.TempDir()
	// 隔离插件存储：否则 EffectivePlugins 会从真实 ~/.zcode/cli/plugins 继承内置插件，
	// 用例会被机器上装了什么插件影响。
	t.Setenv("COFELLOW_PLUGIN_DIR", filepath.Join(tmpDir, "store"))
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	pluginDir := filepath.Join(tmpDir, "installed", "demo")
	if err := os.MkdirAll(filepath.Join(pluginDir, ".zcode-plugin"), 0o755); err != nil {
		t.Fatalf("mkdir manifest dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"),
		[]byte(`{"name":"demo","version":"1.0.0","skills":["skills/demo-skill"]}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	skillDir := filepath.Join(pluginDir, "skills", "demo-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: shared\ndescription: plugin version\n---\nplugin body"), 0o644); err != nil {
		t.Fatalf("write plugin skill: %v", err)
	}
	if err := store.SaveInstalled(&InstalledPluginRecord{
		ID:          "demo@" + OfficialMarketplaceID,
		Name:        "demo",
		Marketplace: OfficialMarketplaceID,
		Version:     "1.0.0",
		InstallPath: pluginDir,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("SaveInstalled: %v", err)
	}

	reg := skills.NewRegistry()
	if err := reg.RegisterWithSource(&skills.Skill{
		Name:    "shared",
		Path:    "/home/user/.agents/skills/shared/SKILL.md",
		Content: "user body",
	}, skills.SourceUserAgents); err != nil {
		t.Fatalf("register user skill: %v", err)
	}

	count := LoadPluginSkills(store, reg)
	if count < 1 {
		t.Fatalf("LoadPluginSkills count = %d, want at least 1", count)
	}
	got, ok := reg.Get("shared")
	if !ok {
		t.Fatal("shared skill missing")
	}
	if got.Content != "user body" || got.PluginName != "" {
		t.Fatalf("plugin skill overrode user skill: %+v", got)
	}
	shadowed := reg.Shadowed()
	if len(shadowed) != 1 || shadowed[0].Source != skills.SourcePlugin {
		t.Fatalf("plugin shadow not recorded: %+v", shadowed)
	}
}

// TestLoadPluginSkills_MarksPluginSource 插件技能必须带 SourcePlugin，
// UI 才能把它分到插件组、显示正确来源。
func TestLoadPluginSkills_MarksPluginSource(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", filepath.Join(tmpDir, "store"))
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	pluginDir := filepath.Join(tmpDir, "installed", "demo")
	if err := os.MkdirAll(filepath.Join(pluginDir, ".zcode-plugin"), 0o755); err != nil {
		t.Fatalf("mkdir manifest dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"),
		[]byte(`{"name":"demo","version":"1.0.0","skills":["skills/alpha"]}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	skillDir := filepath.Join(pluginDir, "skills", "alpha")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: alpha\ndescription: alpha desc\n---\nalpha body"), 0o644); err != nil {
		t.Fatalf("write plugin skill: %v", err)
	}
	if err := store.SaveInstalled(&InstalledPluginRecord{
		ID:          "demo@" + OfficialMarketplaceID,
		Name:        "demo",
		Marketplace: OfficialMarketplaceID,
		Version:     "1.0.0",
		InstallPath: pluginDir,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("SaveInstalled: %v", err)
	}

	reg := skills.NewRegistry()
	LoadPluginSkills(store, reg)
	got, ok := reg.Get("alpha")
	if !ok {
		t.Fatal("alpha skill missing")
	}
	if got.Source != skills.SourcePlugin {
		t.Fatalf("source = %q, want %q", got.Source, skills.SourcePlugin)
	}
	if got.PluginName != "demo" {
		t.Fatalf("plugin name = %q, want demo", got.PluginName)
	}
}

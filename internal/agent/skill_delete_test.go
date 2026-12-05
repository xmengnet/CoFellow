package agent

import (
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/skills"
)

func useTempAppHome(t *testing.T) {
	t.Helper()
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
}

// TestDeleteSkill_RemovesDirectoryAndOverride 删除技能目录并清理启停覆盖。
func TestDeleteSkill_RemovesDirectoryAndOverride(t *testing.T) {
	useTempAppHome(t)
	root := t.TempDir()
	writeTestSkill(t, root, "alpha", "alpha body")
	skillPath := filepath.Join(root, "alpha", "SKILL.md")

	cfg := &config.AppConfig{}
	cfg.SetSkillEnabled(skillPath, false)
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	sources := []skills.SourceDir{{Path: root, Source: skills.SourceUserAgents}}
	reg := buildSkillRegistry(cfg.SkillOverrides, sources)
	rt := &Runtime{Config: cfg, SkillReg: reg, skillSources: sources}
	if err := rt.DeleteSkill("alpha", skillPath); err != nil {
		t.Fatalf("DeleteSkill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "alpha")); !os.IsNotExist(err) {
		t.Fatalf("skill directory still exists: %v", err)
	}
	if _, ok := rt.SkillReg.Get("alpha"); ok {
		t.Fatal("deleted skill still registered")
	}
	loaded, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(loaded.DisabledSkillPaths()) != 0 {
		t.Fatalf("stale skill override remains: %+v", loaded.SkillOverrides)
	}
}

// TestDeleteSkill_RejectsPluginSkill 插件技能只能随插件停用/卸载。
func TestDeleteSkill_RejectsPluginSkill(t *testing.T) {
	useTempAppHome(t)
	root := t.TempDir()
	pluginDir := filepath.Join(root, "plugin-skill")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	skillPath := filepath.Join(pluginDir, "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("---\nname: p\n---\nbody"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	reg := skills.NewRegistry()
	_ = reg.RegisterWithSource(&skills.Skill{Name: "p", Path: skillPath, Content: "body"}, skills.SourcePlugin)
	rt := &Runtime{SkillReg: reg, skillSources: []skills.SourceDir{{Path: root, Source: skills.SourceUserAgents}}}
	if err := rt.DeleteSkill("p", skillPath); err == nil {
		t.Fatal("plugin skill deletion must be rejected")
	}
	if _, err := os.Stat(pluginDir); err != nil {
		t.Fatalf("plugin skill directory must remain: %v", err)
	}
}

// TestDeleteSkill_RejectsOutsideRoots 只允许删除当前扫描根内的技能目录。
func TestDeleteSkill_RejectsOutsideRoots(t *testing.T) {
	useTempAppHome(t)
	root := t.TempDir()
	outside := t.TempDir()
	writeTestSkill(t, outside, "evil", "body")
	skillPath := filepath.Join(outside, "evil", "SKILL.md")

	reg := skills.NewRegistry()
	_ = reg.RegisterWithSource(&skills.Skill{Name: "evil", Path: skillPath, Content: "body"}, skills.SourceUserAgents)
	rt := &Runtime{SkillReg: reg, skillSources: []skills.SourceDir{{Path: root, Source: skills.SourceUserAgents}}}
	if err := rt.DeleteSkill("evil", skillPath); err == nil {
		t.Fatal("skill outside controlled roots must not be deleted")
	}
	if _, err := os.Stat(filepath.Join(outside, "evil")); err != nil {
		t.Fatalf("outside skill directory must remain: %v", err)
	}
}

// TestDeleteSkill_RejectsRootItself 不能把整个技能根当作技能目录删除。
func TestDeleteSkill_RejectsRootItself(t *testing.T) {
	useTempAppHome(t)
	root := t.TempDir()
	// 技能直接放在根下（不是 <root>/<name>/SKILL.md），删除它会等于删根。
	skillPath := filepath.Join(root, "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("---\nname: root\ndescription: root\n---\nbody"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	reg := skills.NewRegistry()
	_ = reg.RegisterWithSource(&skills.Skill{Name: "root", Path: skillPath, Content: "body"}, skills.SourceUserAgents)
	rt := &Runtime{SkillReg: reg, skillSources: []skills.SourceDir{{Path: root, Source: skills.SourceUserAgents}}}
	if err := rt.DeleteSkill("root", skillPath); err == nil {
		t.Fatal("deleting a skill root itself must be rejected")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("skill root must remain: %v", err)
	}
}

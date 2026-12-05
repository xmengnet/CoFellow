package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/skills"
)

// writeTestSkill 在 dir/<name>/SKILL.md 写一个技能。
func writeTestSkill(t *testing.T, dir, name, body string) {
	t.Helper()
	skillDir := filepath.Join(dir, name)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", skillDir, err)
	}
	content := "---\nname: " + name + "\ndescription: " + name + " desc\n---\n\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// TestRuntimeReloadSkills_RebuildsRegistry 刷新必须重建注册表：
// 已删除的技能不能残留，新技能要立刻可见，来源标签要保留。
func TestRuntimeReloadSkills_RebuildsRegistry(t *testing.T) {
	dir := t.TempDir()
	writeTestSkill(t, dir, "keep", "keep body")
	writeTestSkill(t, dir, "removed", "removed body")

	sources := []skills.SourceDir{{Path: dir, Source: skills.SourceUserAgents}}
	reg := skills.NewRegistry()
	scanSkillSources(reg, sources)
	if _, ok := reg.Get("removed"); !ok {
		t.Fatal("removed skill should exist before reload")
	}

	rt := &Runtime{SkillReg: reg, skillSources: sources}

	// 删除一个、新增一个，再刷新。
	if err := os.RemoveAll(filepath.Join(dir, "removed")); err != nil {
		t.Fatalf("remove skill: %v", err)
	}
	writeTestSkill(t, dir, "added", "added body")

	rt.ReloadSkills()

	if _, ok := rt.SkillReg.Get("removed"); ok {
		t.Fatal("deleted skill must not survive ReloadSkills")
	}
	added, ok := rt.SkillReg.Get("added")
	if !ok {
		t.Fatal("new skill must be visible after ReloadSkills")
	}
	if added.Source != skills.SourceUserAgents {
		t.Fatalf("source = %q, want %q", added.Source, skills.SourceUserAgents)
	}
	if keep, ok := rt.SkillReg.Get("keep"); !ok || keep.Source != skills.SourceUserAgents {
		t.Fatalf("keep skill lost its source: %+v", keep)
	}
}

// TestRuntimeReloadSkills_AppliesOverridesAndConfigChanges 技能开关必须反映到
// SkillReg.Enabled，且配置里的 override 变化会触发重扫。
func TestRuntimeReloadSkills_AppliesOverridesAndConfigChanges(t *testing.T) {
	dir := t.TempDir()
	writeTestSkill(t, dir, "alpha", "alpha body")
	writeTestSkill(t, dir, "beta", "beta body")
	skillPath := filepath.Join(dir, "alpha", "SKILL.md")

	disabled := false
	cfg := &config.AppConfig{SkillOverrides: map[string]config.SkillOverride{
		skillPath: {Enable: &disabled},
	}}
	sources := []skills.SourceDir{{Path: dir, Source: skills.SourceUserAgents}}
	reg := buildSkillRegistry(cfg.SkillOverrides, sources)
	rt := &Runtime{
		Config:         cfg,
		SkillReg:       reg,
		skillSources:   sources,
		skillOverrides: config.NormalizeSkillOverrides(cfg.SkillOverrides),
	}

	rt.ReloadSkills()
	alpha, ok := rt.SkillReg.Get("alpha")
	if !ok || alpha.Enabled {
		t.Fatalf("alpha enabled = %v, want disabled", alpha)
	}
	if prompt := rt.SkillReg.FormatSkillsPrompt(); strings.Contains(prompt, "alpha") {
		t.Fatalf("prompt leaked disabled skill: %s", prompt)
	}

	// 配置里开启 alpha：helper 必须触发重扫并让它回到提示词。
	next := &config.AppConfig{}
	rt.setSkillOverrides(next.SkillOverrides)
	rt.ReloadSkills()
	alpha, _ = rt.SkillReg.Get("alpha")
	if !alpha.Enabled {
		t.Fatal("clearing override must re-enable alpha")
	}
	if prompt := rt.SkillReg.FormatSkillsPrompt(); !strings.Contains(prompt, "alpha") {
		t.Fatalf("prompt missing re-enabled skill: %s", prompt)
	}
}

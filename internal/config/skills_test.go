package config

import (
	"path/filepath"
	"testing"
)

// TestNormalizeSkillOverrides_KeepsOnlyDisabledAbsolutePaths 只持久化关闭项：
// 开启态是默认值，{enable:true}、相对路径、空值都不应留在配置里。
func TestNormalizeSkillOverrides_KeepsOnlyDisabledAbsolutePaths(t *testing.T) {
	yes := true
	no := false
	abs := filepath.Join(t.TempDir(), "demo", "SKILL.md")

	in := map[string]SkillOverride{
		abs:                         {Enable: &no},
		filepath.Dir(abs) + "/x.md": {Enable: &yes},
		"relative/SKILL.md":         {Enable: &no},
		filepath.Dir(abs) + "/nil":  {},
	}
	got := NormalizeSkillOverrides(in)
	if len(got) != 1 {
		t.Fatalf("normalized = %+v, want only one disabled absolute path", got)
	}
	override, ok := got[filepath.Clean(abs)]
	if !ok || override.Enable == nil || *override.Enable {
		t.Fatalf("disabled entry not preserved: %+v", got)
	}

	if NormalizeSkillOverrides(map[string]SkillOverride{abs: {Enable: &yes}}) != nil {
		t.Fatal("only-enabled overrides must normalize to nil")
	}
}

// TestAppConfigSetSkillEnabled 开关写入/删除 override。
func TestAppConfigSetSkillEnabled(t *testing.T) {
	cfg := DefaultConfig()
	path := filepath.Join(t.TempDir(), "demo", "SKILL.md")

	if !cfg.SetSkillEnabled(path, false) {
		t.Fatal("disabling a new skill should report a change")
	}
	if cfg.SetSkillEnabled(path, false) {
		t.Fatal("disabling twice must be a no-op")
	}
	if paths := cfg.DisabledSkillPaths(); len(paths) != 1 || paths[0] != filepath.Clean(path) {
		t.Fatalf("DisabledSkillPaths = %+v", paths)
	}

	if !cfg.SetSkillEnabled(path, true) {
		t.Fatal("enabling a disabled skill should report a change")
	}
	if cfg.SkillOverrides != nil {
		t.Fatalf("enabling must delete the override, got %+v", cfg.SkillOverrides)
	}
	if cfg.SetSkillEnabled(path, true) {
		t.Fatal("enabling an already-enabled skill must be a no-op")
	}
}

// TestSkillOverridesPersistRoundTrip 保存/读盘保留关闭项，并在读盘时收敛。
func TestSkillOverridesPersistRoundTrip(t *testing.T) {
	useTempAppHome(t)
	cfg := DefaultConfig()
	path := filepath.Join(t.TempDir(), "demo", "SKILL.md")
	cfg.SetSkillEnabled(path, false)

	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	paths := loaded.DisabledSkillPaths()
	if len(paths) != 1 || paths[0] != filepath.Clean(path) {
		t.Fatalf("loaded DisabledSkillPaths = %+v", paths)
	}
}

// TestIntentSourceIncludesSkillOverrides 外部改写技能开关必须触发 ApplyConfig。
func TestIntentSourceIncludesSkillOverrides(t *testing.T) {
	cfg := DefaultConfig()
	base := intentHash(cfg)
	path := filepath.Join(t.TempDir(), "demo", "SKILL.md")
	cfg.SetSkillEnabled(path, false)
	if intentHash(cfg) == base {
		t.Fatal("skill override change must change the intent hash")
	}
}

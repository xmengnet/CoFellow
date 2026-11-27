package skills

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// TestRegistry_SetDisabledPaths 关闭项按 SKILL.md 路径生效：
// 技能仍保留在 List()（UI 要显示开关），但不进提示词、不被 Skill 工具加载。
func TestRegistry_SetDisabledPaths(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", "alpha", "alpha body")
	writeSkill(t, dir, "beta", "beta", "beta body")

	reg := NewRegistry()
	alphaPath := filepath.Join(dir, "alpha", "SKILL.md")
	reg.SetDisabledPaths([]string{alphaPath})
	if _, err := reg.ScanDirectoryWithSource(dir, SourceUserAgents); err != nil {
		t.Fatalf("scan: %v", err)
	}

	all := reg.List()
	if len(all) != 2 {
		t.Fatalf("List = %d skills, want 2 (disabled skills must stay visible)", len(all))
	}
	if enabled := reg.ListEnabled(); len(enabled) != 1 || enabled[0].Name != "beta" {
		t.Fatalf("ListEnabled = %+v, want only beta", enabled)
	}
	alpha, ok := reg.Get("alpha")
	if !ok || alpha.Enabled {
		t.Fatalf("alpha enabled = %v, want false", alpha)
	}
	prompt := reg.FormatSkillsPrompt()
	if strings.Contains(prompt, "alpha") || !strings.Contains(prompt, "beta") {
		t.Fatalf("prompt leaked disabled skill: %s", prompt)
	}

	tool := NewSkillTool(reg)
	input, _ := json.Marshal(SkillInput{Skill: "alpha"})
	if _, err := tool.Execute(context.Background(), input); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled skill should be rejected, got %v", err)
	}
	input, _ = json.Marshal(SkillInput{Skill: "beta"})
	if _, err := tool.Execute(context.Background(), input); err != nil {
		t.Fatalf("enabled skill should load: %v", err)
	}
}

// TestRegistry_SetDisabledPathsAfterScan 扫描后再应用关闭集合也要就地更新。
func TestRegistry_SetDisabledPathsAfterScan(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", "alpha", "alpha body")

	reg := NewRegistry()
	if _, err := reg.ScanDirectoryWithSource(dir, SourceProjectAgents); err != nil {
		t.Fatalf("scan: %v", err)
	}
	reg.SetDisabledPaths([]string{filepath.Join(dir, "alpha", "SKILL.md")})
	alpha, _ := reg.Get("alpha")
	if alpha.Enabled {
		t.Fatal("enabled state not updated after scan")
	}
	reg.SetDisabledPaths(nil)
	alpha, _ = reg.Get("alpha")
	if !alpha.Enabled {
		t.Fatal("clearing disabled paths must re-enable the skill")
	}
}

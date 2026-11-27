package skills

import (
	"os"
	"path/filepath"
	"testing"
)

// writeSkill 在 base/<dir>/SKILL.md 写一个带 frontmatter 的技能。
func writeSkill(t *testing.T, base, dir, name, body string) {
	t.Helper()
	skillDir := filepath.Join(base, dir)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", skillDir, err)
	}
	content := "---\nname: " + name + "\ndescription: " + name + " desc\n---\n\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write skill %s: %v", name, err)
	}
}

// TestRegistry_ScanSource_UserWinsRegardlessOfOrder 钉住「用户级 > 项目级」
// 与扫描顺序无关：先扫谁都不能改变胜出者（与原版 ZCode 对齐）。
func TestRegistry_ScanSource_UserWinsRegardlessOfOrder(t *testing.T) {
	projectDir := t.TempDir()
	userDir := t.TempDir()
	writeSkill(t, projectDir, "shared", "shared", "project body")
	writeSkill(t, userDir, "shared", "shared", "user body")

	orders := []struct {
		name  string
		first SourceDir
		last  SourceDir
	}{
		{
			name:  "user-then-project",
			first: SourceDir{Path: userDir, Source: SourceUserAgents},
			last:  SourceDir{Path: projectDir, Source: SourceProjectAgents},
		},
		{
			name:  "project-then-user",
			first: SourceDir{Path: projectDir, Source: SourceProjectAgents},
			last:  SourceDir{Path: userDir, Source: SourceUserAgents},
		},
	}

	for _, order := range orders {
		t.Run(order.name, func(t *testing.T) {
			reg := NewRegistry()
			if _, err := reg.ScanDirectoryWithSource(order.first.Path, order.first.Source); err != nil {
				t.Fatalf("scan first: %v", err)
			}
			if _, err := reg.ScanDirectoryWithSource(order.last.Path, order.last.Source); err != nil {
				t.Fatalf("scan last: %v", err)
			}

			got, ok := reg.Get("shared")
			if !ok {
				t.Fatal("shared skill not registered")
			}
			if got.Content != "user body" {
				t.Fatalf("winning content = %q, want user body", got.Content)
			}
			if got.Source != SourceUserAgents {
				t.Fatalf("winning source = %q, want %q", got.Source, SourceUserAgents)
			}

			shadowed := reg.Shadowed()
			if len(shadowed) != 1 {
				t.Fatalf("shadowed = %+v, want exactly one entry", shadowed)
			}
			if shadowed[0].Source != SourceProjectAgents || shadowed[0].KeptSource != SourceUserAgents {
				t.Fatalf("shadowed sources = %q -> %q, want project-agents -> user-agents",
					shadowed[0].Source, shadowed[0].KeptSource)
			}
		})
	}
}

// TestRegistry_ScanSource_PluginDoesNotOverrideUser 插件技能优先级低于用户级。
func TestRegistry_ScanSource_PluginDoesNotOverrideUser(t *testing.T) {
	userDir := t.TempDir()
	writeSkill(t, userDir, "shared", "shared", "user body")

	reg := NewRegistry()
	if _, err := reg.ScanDirectoryWithSource(userDir, SourceUserCofellow); err != nil {
		t.Fatalf("scan user: %v", err)
	}

	pluginSkill := &Skill{
		Name:       "shared",
		Path:       "/plugins/demo/skills/shared/SKILL.md",
		Content:    "plugin body",
		PluginName: "demo",
	}
	if err := reg.RegisterWithSource(pluginSkill, SourcePlugin); err != nil {
		t.Fatalf("register plugin skill: %v", err)
	}

	got, _ := reg.Get("shared")
	if got.Content != "user body" || got.PluginName != "" {
		t.Fatalf("plugin skill overrode user skill: %+v", got)
	}
	shadowed := reg.Shadowed()
	if len(shadowed) != 1 || shadowed[0].Source != SourcePlugin {
		t.Fatalf("plugin shadow not recorded: %+v", shadowed)
	}
}

// TestRegistry_ScanDirectoryWithSource_SetsSource 扫描结果必须带上来源。
func TestRegistry_ScanDirectoryWithSource_SetsSource(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", "alpha", "body")

	reg := NewRegistry()
	count, err := reg.ScanDirectoryWithSource(dir, SourceProjectCofellow)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
	got, ok := reg.Get("alpha")
	if !ok {
		t.Fatal("alpha not registered")
	}
	if got.Source != SourceProjectCofellow {
		t.Fatalf("source = %q, want %q", got.Source, SourceProjectCofellow)
	}
	if got.Source.Scope() != "project" {
		t.Fatalf("scope = %q, want project", got.Source.Scope())
	}
}

// TestRegistry_RegisterExplicitOverridesProject 显式注册（测试/预览）优先级最高。
func TestRegistry_RegisterExplicitOverridesProject(t *testing.T) {
	projectDir := t.TempDir()
	writeSkill(t, projectDir, "shared", "shared", "project body")

	reg := NewRegistry()
	if _, err := reg.ScanDirectoryWithSource(projectDir, SourceProjectCofellow); err != nil {
		t.Fatalf("scan project: %v", err)
	}
	if err := reg.Register(&Skill{
		Name:    "shared",
		Path:    "/explicit/SKILL.md",
		Content: "explicit body",
	}); err != nil {
		t.Fatalf("explicit register: %v", err)
	}

	got, _ := reg.Get("shared")
	if got.Content != "explicit body" {
		t.Fatalf("explicit registration lost: %+v", got)
	}

	// 反过来：先显式注册，再扫项目目录，显式仍然胜出。
	reg2 := NewRegistry()
	if err := reg2.Register(&Skill{Name: "shared", Path: "/explicit/SKILL.md", Content: "explicit body"}); err != nil {
		t.Fatalf("explicit register: %v", err)
	}
	if _, err := reg2.ScanDirectoryWithSource(projectDir, SourceProjectCofellow); err != nil {
		t.Fatalf("scan project: %v", err)
	}
	got2, _ := reg2.Get("shared")
	if got2.Content != "explicit body" {
		t.Fatalf("explicit registration was overwritten by scan: %+v", got2)
	}
}

// TestRegistry_ScanSource_SamePriorityFirstWins 同优先级（如同一来源的
// 执行目录与项目主目录）先扫到的胜出，保证工作树版本优先于源仓库版本。
func TestRegistry_ScanSource_SamePriorityFirstWins(t *testing.T) {
	worktree := t.TempDir()
	repo := t.TempDir()
	writeSkill(t, worktree, "shared", "shared", "worktree body")
	writeSkill(t, repo, "shared", "shared", "repo body")

	reg := NewRegistry()
	if _, err := reg.ScanDirectoryWithSource(worktree, SourceProjectCofellow); err != nil {
		t.Fatalf("scan worktree: %v", err)
	}
	if _, err := reg.ScanDirectoryWithSource(repo, SourceProjectCofellow); err != nil {
		t.Fatalf("scan repo: %v", err)
	}

	got, _ := reg.Get("shared")
	if got.Content != "worktree body" {
		t.Fatalf("same-priority winner = %+v, want worktree body", got)
	}
}

package agent

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestBuildSessionScopeIsPerProject 锁定 P1 的装配口径：
// 同一会话/项目的快照稳定；不同项目得到各自的 AGENTS、技能与 hooks。
func TestBuildSessionScopeIsPerProject(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	wsA, wsB := t.TempDir(), t.TempDir()
	writeAgents(t, wsA, "AGENTS-A-MARKER")
	writeAgents(t, wsB, "AGENTS-B-MARKER")
	writeSkill(t, wsA, "alpha", "alpha skill")
	writeSkill(t, wsB, "beta", "beta skill")

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: wsA})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()

	scopeA := rt.buildSessionScope("sess-a", absDir(t, wsA), absDir(t, wsA))
	scopeA2 := rt.buildSessionScope("sess-a", absDir(t, wsA), absDir(t, wsA))
	scopeB := rt.buildSessionScope("sess-b", absDir(t, wsB), absDir(t, wsB))

	if scopeA.ProjectRoot != scopeA2.ProjectRoot || scopeA.SkillsPrompt != scopeA2.SkillsPrompt ||
		scopeA.ProjectInstructions != scopeA2.ProjectInstructions {
		t.Error("the same session/workspace must assemble the same scope")
	}
	if scopeA.ProjectRoot != absDir(t, wsA) || scopeB.ProjectRoot != absDir(t, wsB) {
		t.Errorf("project roots = %q/%q, want each workspace", scopeA.ProjectRoot, scopeB.ProjectRoot)
	}
	if scopeA.ProjectInstructions != "AGENTS-A-MARKER" || scopeB.ProjectInstructions != "AGENTS-B-MARKER" {
		t.Errorf("AGENTS = %q/%q, want each project's", scopeA.ProjectInstructions, scopeB.ProjectInstructions)
	}
	if !strings.Contains(scopeA.SkillsPrompt, "alpha") || strings.Contains(scopeA.SkillsPrompt, "beta") {
		t.Errorf("scope A skills leaked B's: %s", scopeA.SkillsPrompt)
	}
	if !strings.Contains(scopeB.SkillsPrompt, "beta") || strings.Contains(scopeB.SkillsPrompt, "alpha") {
		t.Errorf("scope B skills leaked A's: %s", scopeB.SkillsPrompt)
	}
	if scopeA.Hooks == nil || scopeB.Hooks == nil || scopeA.Hooks == scopeB.Hooks {
		t.Error("each project scope must carry its own hooks runner")
	}
}

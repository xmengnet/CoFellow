package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/mcp"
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

// TestSessionScopeSkillToolIsPerProject: Skill 工具与 SkillsPrompt 同源，
// 不能用全局（最后一次切项目）的技能注册表。
func TestSessionScopeSkillToolIsPerProject(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	wsA, wsB := t.TempDir(), t.TempDir()
	writeSkill(t, wsA, "alpha", "alpha skill")
	writeSkill(t, wsB, "beta", "beta skill")

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: wsA})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()

	scopeA := rt.buildSessionScope("sess-a", absDir(t, wsA), absDir(t, wsA))
	scopeB := rt.buildSessionScope("sess-b", absDir(t, wsB), absDir(t, wsB))

	load := func(scope *sessionScope, name string) (string, error) {
		tool, ok := scope.Registry.Get("Skill")
		if !ok {
			t.Fatal("session scope has no Skill tool")
		}
		return tool.Execute(context.Background(), []byte(`{"skill":"`+name+`"}`))
	}
	if _, err := load(scopeA, "alpha"); err != nil {
		t.Errorf("scope A should load its own skill: %v", err)
	}
	if _, err := load(scopeA, "beta"); err == nil {
		t.Error("scope A must not load project B's skill")
	}
	if _, err := load(scopeB, "beta"); err != nil {
		t.Errorf("scope B should load its own skill: %v", err)
	}
}

// TestRuntimeToolsIncludesScopedTools: 设置页/Web 能力清单不能只看全局
// Registry，插件与 MCP 工具也要算进去（否则 P2/P3 之后会少一大块）。
func TestRuntimeToolsIncludesScopedTools(t *testing.T) {
	rt := newTestRuntime(t)
	if err := rt.Registry.Register(stubTool{name: "builtin_tool"}); err != nil {
		t.Fatalf("register: %v", err)
	}
	rt.pluginTargetsMu.Lock()
	rt.pluginTargets = map[string]*pluginTarget{
		pluginTargetKey("/ws", ""): {execDir: "/ws", tools: []tools.Tool{stubTool{name: "plugin_tool"}}},
	}
	rt.pluginTargetsMu.Unlock()
	rt.mcpMu.Lock()
	rt.mcpDiscovered = map[string][]mcp.DiscoveredTool{
		"srv": {{Name: "tool"}},
	}
	rt.mcpMu.Unlock()

	got := map[string]bool{}
	var names []string
	for _, meta := range rt.Tools() {
		got[meta.Name] = true
		names = append(names, meta.Name)
	}
	for _, want := range []string{"builtin_tool", "plugin_tool", "mcp__srv__tool"} {
		if !got[want] {
			t.Errorf("Tools() missing %q: %v", want, names)
		}
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] > names[i] {
			t.Errorf("Tools() should be sorted, got %v", names)
			break
		}
	}
}

// TestStalePluginTargetsArePruned: 没有会话在用、且超过保留期的投影要被回收，
// 避免后台/闲时轮创建的 target 永久常驻。
func TestStalePluginTargetsArePruned(t *testing.T) {
	rt := newTestRuntime(t)
	stale := &pluginTarget{execDir: "/stale", project: "/stale"}
	rt.pluginTargetsMu.Lock()
	rt.pluginTargets = map[string]*pluginTarget{pluginTargetKey("/stale", ""): stale}
	rt.pluginTargetsMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := rt.reprojectPluginTargets(ctx, false); err != nil {
		t.Fatalf("reproject: %v", err)
	}
	if got := rt.lookupPluginTarget("", "/stale"); got != nil {
		t.Errorf("stale plugin target was not pruned")
	}
}

// TestPluginTargetLastUsedConcurrent: touch 来自提交/推注册表，回收扫描在
// 插件变更路径；两者并发时不能有数据竞争（配合 -race 运行）。
func TestPluginTargetLastUsedConcurrent(t *testing.T) {
	target := &pluginTarget{}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 2000; j++ {
				target.touch()
				_ = target.idleFor()
				if target.idleFor() < 0 {
					t.Error("idleFor must never be negative")
					return
				}
			}
		}()
	}
	wg.Wait()
}

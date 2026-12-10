package agent

// workspace_isolation_test.go：工作区绑定按会话隔离。
//
// 修复的缺陷：SetWorkspaceFor 会把 WorkspacePath / 项目 AGENTS.md / 技能清单
// 广播给**所有**已创建的每会话 runner。于是「A 会话正在跑或只是停在侧栏，
// 用户切到 B 项目」之后，A 的下一轮会读到 B 的 AGENTS.md、按 B 的目录执行，
// 技能菜单也串项目。表现为会话上下文被悄悄换成了另一个仓库。
//
// 这里断言：切到 B 之后，A 的 runner 仍绑定 A；同时新会话按自己的工作区
// 装配 AGENTS.md 与技能，而不是读最近一次切换后的全局快照。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
)

func writeAgents(t *testing.T, dir, marker string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(marker), 0o644); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
}

func writeSkill(t *testing.T, dir, name, description string) {
	t.Helper()
	skillDir := filepath.Join(dir, ".cofellow", "skills", name)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	body := "---\nname: " + name + "\ndescription: " + description + "\n---\nbody\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
}

// captureOptions 读一次 runner 当前持有的 TurnLoopOptions 快照。
func captureOptions(t *testing.T, runner agentsession.TurnRunner) loop.TurnLoopOptions {
	t.Helper()
	var got loop.TurnLoopOptions
	runner.UpdateOptions(func(o *loop.TurnLoopOptions) { got = *o })
	return got
}

func absDir(t *testing.T, dir string) string {
	t.Helper()
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatalf("abs %q: %v", dir, err)
	}
	return abs
}

func TestSetWorkspaceForKeepsOtherSessionsBindings(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	wsA, wsB := t.TempDir(), t.TempDir()
	writeAgents(t, wsA, "AGENTS-A-MARKER")
	writeAgents(t, wsB, "AGENTS-B-MARKER")
	writeSkill(t, wsA, "alpha", "alpha skill")
	writeSkill(t, wsB, "beta", "beta skill")

	ctx := context.Background()
	rt, err := NewRuntime(ctx, RuntimeConfig{WorkspacePath: wsA})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()
	if rt.SessStore == nil {
		t.Fatal("session store is nil")
	}

	sessA, err := rt.SessStore.CreateSessionWithProject(wsA, "task A", "", "")
	if err != nil {
		t.Fatalf("create session A: %v", err)
	}
	sessB, err := rt.SessStore.CreateSessionWithProject(wsB, "task B", "", "")
	if err != nil {
		t.Fatalf("create session B: %v", err)
	}

	runnerA := rt.NewSessionRunner(sessA.ID, wsA)
	if runnerA == nil {
		t.Fatal("NewSessionRunner(A) returned nil")
	}
	before := captureOptions(t, runnerA)
	if want := absDir(t, wsA); before.WorkspacePath != want {
		t.Errorf("session A workspace = %q, want %q", before.WorkspacePath, want)
	}
	if before.ProjectInstructions != "AGENTS-A-MARKER" {
		t.Errorf("session A AGENTS.md = %q, want its own", before.ProjectInstructions)
	}
	if !strings.Contains(before.SkillsPrompt, "alpha") || strings.Contains(before.SkillsPrompt, "beta") {
		t.Errorf("session A skills prompt should list alpha only: %s", before.SkillsPrompt)
	}

	// 用户切到 B 项目：全局工作区重绑。
	if err := rt.SetWorkspaceFor(wsB, wsB); err != nil {
		t.Fatalf("SetWorkspaceFor: %v", err)
	}

	// A 的 runner 不许被改成 B。
	after := captureOptions(t, runnerA)
	if want := absDir(t, wsA); after.WorkspacePath != want {
		t.Errorf("after switching to B, session A workspace = %q, want %q", after.WorkspacePath, want)
	}
	if after.ProjectInstructions != "AGENTS-A-MARKER" {
		t.Errorf("after switching to B, session A AGENTS.md = %q, want its own", after.ProjectInstructions)
	}
	if !strings.Contains(after.SkillsPrompt, "alpha") || strings.Contains(after.SkillsPrompt, "beta") {
		t.Errorf("after switching to B, session A skills prompt leaked B's: %s", after.SkillsPrompt)
	}

	// B 自己的 runner 按 B 的工作区装配。
	runnerB := rt.NewSessionRunner(sessB.ID, wsB)
	optsB := captureOptions(t, runnerB)
	if want := absDir(t, wsB); optsB.WorkspacePath != want {
		t.Errorf("session B workspace = %q, want %q", optsB.WorkspacePath, want)
	}
	if optsB.ProjectInstructions != "AGENTS-B-MARKER" {
		t.Errorf("session B AGENTS.md = %q, want its own", optsB.ProjectInstructions)
	}
	if !strings.Contains(optsB.SkillsPrompt, "beta") || strings.Contains(optsB.SkillsPrompt, "alpha") {
		t.Errorf("session B skills prompt should list beta only: %s", optsB.SkillsPrompt)
	}
}

// TestNewSessionRunnerUsesItsOwnWorkspaceNotTheActiveOne：全局绑在 B 时，
// 为 A 项目的新会话构造 runner，仍要拿到 A 的 AGENTS.md 与技能。
func TestNewSessionRunnerUsesItsOwnWorkspaceNotTheActiveOne(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	wsA, wsB := t.TempDir(), t.TempDir()
	writeAgents(t, wsA, "AGENTS-A-MARKER")
	writeAgents(t, wsB, "AGENTS-B-MARKER")
	writeSkill(t, wsA, "alpha", "alpha skill")
	writeSkill(t, wsB, "beta", "beta skill")

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: wsB})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()

	sessA, err := rt.SessStore.CreateSessionWithProject(wsA, "task A", "", "")
	if err != nil {
		t.Fatalf("create session A: %v", err)
	}

	runner := rt.NewSessionRunner(sessA.ID, wsA)
	opts := captureOptions(t, runner)
	if opts.ProjectInstructions != "AGENTS-A-MARKER" {
		t.Errorf("a new session for A got %q, want A's AGENTS.md even with the runtime bound to B",
			opts.ProjectInstructions)
	}
	if !strings.Contains(opts.SkillsPrompt, "alpha") || strings.Contains(opts.SkillsPrompt, "beta") {
		t.Errorf("a new session for A got B's skills: %s", opts.SkillsPrompt)
	}
}

// TestSessionRunnersUseTheirOwnHookRunners: 每个会话 runner 持有按自己项目
// 构建的 hooks 执行器，不能共用同一份全局实例（插件 hooks 带项目级启停）。
func TestSessionRunnersUseTheirOwnHookRunners(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	wsA, wsB := t.TempDir(), t.TempDir()
	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: wsA})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()

	sessA, err := rt.SessStore.CreateSessionWithProject(wsA, "task A", "", "")
	if err != nil {
		t.Fatalf("create session A: %v", err)
	}
	sessB, err := rt.SessStore.CreateSessionWithProject(wsB, "task B", "", "")
	if err != nil {
		t.Fatalf("create session B: %v", err)
	}
	runnerA := rt.NewSessionRunner(sessA.ID, wsA)
	runnerB := rt.NewSessionRunner(sessB.ID, wsB)

	hooksA := captureOptions(t, runnerA).Hooks
	hooksB := captureOptions(t, runnerB).Hooks
	if hooksA == nil || hooksB == nil {
		t.Fatal("session runners should carry a hooks runner")
	}
	if hooksA == hooksB {
		t.Error("two projects share one hooks runner: project-scoped plugin hooks would leak across")
	}
	if hooksA == rt.HooksRunner {
		t.Error("the session runner shares the global hooks runner")
	}

	// 重载用户 hooks 后仍是各自独立的执行器。
	rt.ReloadHooks()
	hooksA, hooksB = captureOptions(t, runnerA).Hooks, captureOptions(t, runnerB).Hooks
	if hooksA == nil || hooksB == nil || hooksA == hooksB {
		t.Error("ReloadHooks collapsed the per-project hooks runners into one")
	}
}

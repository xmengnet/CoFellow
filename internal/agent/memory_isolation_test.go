package agent

// memory_isolation_test.go：记忆按会话自己的项目根隔离。
//
// 修复的缺陷：Runtime 只持有一个全局 Retriever，切换项目时把它推给所有
// 每会话 runner。于是「项目 A 的会话正在跑 → 用户切到项目 B 的会话」这条
// 路径上，B 的会话会召回 A 项目的记忆（用户侧表现为答非所问）。
// 这里断言两个项目的会话各自绑到自己的记忆库目录。

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/memory/store"
)

// TestSessionRunnerBindsMemoryToItsOwnProjectRoot 不同会话 runner 的记忆库按各自项目根隔离。
func TestSessionRunnerBindsMemoryToItsOwnProjectRoot(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	wsA := t.TempDir()
	wsB := t.TempDir()

	ctx := context.Background()
	rt, err := NewRuntime(ctx, RuntimeConfig{WorkspacePath: wsA})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()

	if rt.SessStore == nil {
		t.Fatal("session store is nil")
	}

	// 两个项目各建一个会话，工作区与项目根都指向各自目录。
	sessA, err := rt.SessStore.CreateSessionWithProject(wsA, "task A", "", "")
	if err != nil {
		t.Fatalf("create session A: %v", err)
	}
	sessB, err := rt.SessStore.CreateSessionWithProject(wsB, "task B", "", "")
	if err != nil {
		t.Fatalf("create session B: %v", err)
	}

	retrieverA, _ := rt.memoryClientsFor(wsA)
	retrieverB, _ := rt.memoryClientsFor(wsB)
	if retrieverA == nil || retrieverB == nil {
		t.Fatal("memory clients should be available when memory is enabled")
	}
	// 不同项目必须是不同实例：共用实例就是串味的来源。
	if retrieverA == retrieverB {
		t.Fatal("retriever for project A and B must not be the same instance")
	}

	// 每个会话 runner 应该绑到自己项目那一份。
	runnerFor := func(sessionID, ws string) interface{ HasMemory() bool } {
		runner := rt.NewSessionRunner(sessionID, ws)
		if runner == nil {
			t.Fatalf("NewSessionRunner(%q) returned nil", sessionID)
		}
		m, ok := runner.(interface{ HasMemory() bool })
		if !ok {
			t.Fatalf("runner does not implement HasMemory")
		}
		return m
	}
	if !runnerFor(sessA.ID, wsA).HasMemory() {
		t.Error("runner for session A should have memory attached")
	}
	if !runnerFor(sessB.ID, wsB).HasMemory() {
		t.Error("runner for session B should have memory attached")
	}

	// 记忆目录应分别落在各自项目哈希下。
	memDirA := config.ProjectMemoryDir(store.ComputeProjectHash(wsA))
	memDirB := config.ProjectMemoryDir(store.ComputeProjectHash(wsB))
	if memDirA == memDirB {
		t.Fatal("memory dirs for two different projects must differ")
	}
	for _, dir := range []string{memDirA, memDirB} {
		if _, statErr := os.Stat(filepath.Dir(dir)); statErr != nil {
			t.Errorf("memory bucket dir %q should exist after memoryClientsFor: %v", dir, statErr)
		}
	}
}

// TestSessionRunnerMemoryFollowsProjectRootNotWorktree 落到 worktree cwd 的会话仍用源仓库记忆。
func TestSessionRunnerMemoryFollowsProjectRootNotWorktree(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	repoRoot := t.TempDir()
	worktreeDir := t.TempDir()

	ctx := context.Background()
	rt, err := NewRuntime(ctx, RuntimeConfig{WorkspacePath: repoRoot})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()

	sess, err := rt.SessStore.CreateSessionWithProject(worktreeDir, "worktree task", "", "")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	// 模拟 worktree 会话：执行目录是 worktree，项目主目录是源仓库。
	sess.ProjectRoot = repoRoot
	sess.WorktreeRoot = worktreeDir
	if err := rt.SessStore.SaveSession(sess); err != nil {
		t.Fatalf("save session: %v", err)
	}

	if got := rt.projectRootForSession(sess.ID, worktreeDir); got != repoRoot {
		t.Fatalf("projectRootForSession = %q, want source repo %q", got, repoRoot)
	}
	// 关键：不能按 worktree 路径分桶，否则每个 worktree 都是一份空白记忆。
	if got := rt.projectRootForSession(sess.ID, worktreeDir); got == worktreeDir {
		t.Fatal("memory must not be bucketed by worktree cwd")
	}
}

// TestRebindMemoryKeepsPerProjectRetrievers 热更新不应把当前项目记忆推给其它项目会话。
func TestRebindMemoryKeepsPerProjectRetrievers(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	wsA := t.TempDir()
	wsB := t.TempDir()

	ctx := context.Background()
	rt, err := NewRuntime(ctx, RuntimeConfig{WorkspacePath: wsA})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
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

	// 两个会话各自的 runner 都建出来（此时激活项目是 A）。
	runnerA := rt.NewSessionRunner(sessA.ID, wsA)
	runnerB := rt.NewSessionRunner(sessB.ID, wsB)
	if runnerA == nil || runnerB == nil {
		t.Fatal("runners should be created")
	}

	// 切到项目 B（模拟用户在侧栏点 B 的会话）。
	if err := rt.SetWorkspace(wsB); err != nil {
		t.Fatalf("SetWorkspace: %v", err)
	}
	rt.rebindMemoryClients()

	// 两个会话都应仍有记忆（不能因为热更新把某个会话的记忆摘掉）。
	for name, runner := range map[string]interface{ HasMemory() bool }{"A": runnerA, "B": runnerB} {
		if !runner.HasMemory() {
			t.Errorf("session %s lost memory after rebinding to another project", name)
		}
	}
}

// TestMemoryClientsFollowModelFingerprint 模型热更后记忆客户端必须重建。
func TestMemoryClientsFollowModelFingerprint(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	ws := t.TempDir()
	ctx := context.Background()
	rt, err := NewRuntime(ctx, RuntimeConfig{WorkspacePath: ws})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()

	before, _ := rt.memoryClientsFor(ws)
	if before == nil {
		t.Fatal("memory client should be available")
	}

	// 模拟模型指纹变化（真实路径由 ApplyConfig 写入）。
	rt.memoryMu.Lock()
	rt.modelFingerprint = rt.modelFingerprint + "-changed"
	rt.memoryMu.Unlock()

	after, _ := rt.memoryClientsFor(ws)
	if after == before {
		t.Fatal("memory client must be rebuilt when the model fingerprint changes")
	}
}

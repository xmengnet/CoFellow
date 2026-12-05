package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/memory/store"
)

// TestRuntimeSetWorkspaceRebindsToolsAndMemory 验证切换工作区后：
//  1. bash 的 cwd 跟着变；
//  2. read/write/edit 的相对路径落在新工作区，而不是启动目录；
//  3. 记忆库换成新项目的隔离目录（否则会把上一个项目的记忆注入新项目）。
//
// 背景：此前项目/会话切换只改界面标签，Runtime 始终绑定启动目录。
func TestRuntimeSetWorkspaceRebindsToolsAndMemory(t *testing.T) {
	// 隔离 ~/.cofellow，避免测试写入真实会话/记忆目录。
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

	memBefore := rt.MemStore.BaseDir()

	if err := rt.SetWorkspace(wsB); err != nil {
		t.Fatalf("SetWorkspace failed: %v", err)
	}

	// 1. bash cwd 必须切到新工作区。
	bashTool, ok := rt.Registry.Get("bash")
	if !ok {
		t.Fatal("bash tool not registered")
	}
	out, err := bashTool.Execute(ctx, json.RawMessage(`{"command":"pwd"}`))
	if err != nil {
		t.Fatalf("bash pwd failed: %v", err)
	}
	if !strings.Contains(out, wsB) {
		t.Errorf("bash cwd = %q, want it to contain %q", strings.TrimSpace(out), wsB)
	}

	// 2. 相对路径写入必须落到新工作区。
	writeTool, ok := rt.Registry.Get("write")
	if !ok {
		t.Fatal("write tool not registered")
	}
	payload, _ := json.Marshal(map[string]string{"file_path": "rebind-check.txt", "content": "ok"})
	if _, err := writeTool.Execute(ctx, payload); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wsB, "rebind-check.txt")); err != nil {
		t.Errorf("relative write did not land in new workspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wsA, "rebind-check.txt")); err == nil {
		t.Error("relative write leaked into old workspace")
	}

	// 3. 记忆库按新项目哈希隔离。
	wantHash := store.ComputeProjectHash(wsB)
	if memBefore == rt.MemStore.BaseDir() {
		t.Errorf("memory store base dir unchanged after workspace switch: %s", memBefore)
	}
	if !strings.Contains(rt.MemStore.BaseDir(), wantHash) {
		t.Errorf("memory store base dir = %q, want it to contain project hash %q", rt.MemStore.BaseDir(), wantHash)
	}
}

// TestRuntimeSetWorkspaceRejectsEmpty 空路径必须报错，不能静默把工具根绑到空串
// （空 root 会退回进程 cwd，等于悄悄改变了执行目录）。
func TestRuntimeSetWorkspaceRejectsEmpty(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()

	if err := rt.SetWorkspace("  "); err == nil {
		t.Error("expected error for blank workspace path, got nil")
	}
}

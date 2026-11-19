package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 测试进程没有显式隔离 AppHome 时，GuardedWrite 必须拒绝执行写操作。
//
// 这条防护的由来：ui 包的 AddProject → SaveProjects 曾在测试里直接写到用户真实
// 的 ~/.cofellow，覆盖了 projects.json，表现为「所有项目消失但会话还在」。
func TestGuardedWriteRejectsUnisolatedAppHome(t *testing.T) {
	prev := AppHome() // 记录并还原，避免影响同包其他用例
	defer SetCustomAppHome(prev)

	// 模拟「AppHome 指向用户真实目录」：这是最危险的场景，
	// 也是曾经覆盖真实 projects.json 的那种情形。
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no user home")
	}
	SetCustomAppHome(filepath.Join(home, ".cofellow"))

	called := false
	writeErr := GuardedWrite("probe.json", func() error {
		called = true
		return nil
	})
	if writeErr == nil {
		t.Fatal("expected guard to reject the write")
	}
	if called {
		t.Fatal("write function must not run when the guard rejects")
	}
	if !strings.Contains(writeErr.Error(), "temp directory") {
		t.Errorf("error should name the fix: %v", writeErr)
	}
}

// 显式隔离后必须放行，不能把正常测试也拦住。
func TestGuardedWriteAllowsIsolatedAppHome(t *testing.T) {
	SetCustomAppHome(t.TempDir())
	defer ResetAppHome()

	called := false
	if err := GuardedWrite("probe.json", func() error {
		called = true
		return nil
	}); err != nil {
		t.Fatalf("isolated write should pass: %v", err)
	}
	if !called {
		t.Error("write function should have run")
	}
}

// AppHomeIsIsolated 的语义：只有显式 SetCustomAppHome 过才为真。
func TestAppHomeIsIsolated(t *testing.T) {
	prev := AppHome()
	defer SetCustomAppHome(prev)

	ResetAppHome()
	if AppHomeIsIsolated() {
		t.Error("ResetAppHome should clear the isolated flag")
	}
	SetCustomAppHome(t.TempDir())
	if !AppHomeIsIsolated() {
		t.Error("SetCustomAppHome should mark the AppHome isolated")
	}
}

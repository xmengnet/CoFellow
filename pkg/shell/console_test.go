package shell

import (
	"runtime"
	"testing"
)

// TestNewCommand_NoConsoleFlagsOutsideWindows 保证非 Windows 上
// NewCommand 不改动 SysProcAttr：后台命令依赖它设置 Setpgid，
// 被覆盖会让子进程无法按进程组整树终止。
// Windows 上的正向断言见 console_windows_test.go。
func TestNewCommand_NoConsoleFlagsOutsideWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("see console_windows_test.go")
	}
	if cmd := NewCommand("true"); cmd.SysProcAttr != nil {
		t.Fatalf("SysProcAttr = %+v, want nil on non-Windows", cmd.SysProcAttr)
	}
}

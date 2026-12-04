//go:build !windows

package sysproc

import (
	"os/exec"
	"testing"
)

// TestHideConsole_NoOpOutsideWindows 钉住非 Windows 平台的行为：
// 子进程没有「控制台窗口」概念，HideConsole 不得改动任何启动参数，
// 否则调用方已有的 SysProcAttr（如后台命令的 Setpgid）会被悄悄破坏。
func TestHideConsole_NoOpOutsideWindows(t *testing.T) {
	cmd := exec.Command("true")
	HideConsole(cmd)
	if cmd.SysProcAttr != nil {
		t.Fatalf("SysProcAttr = %+v, want nil on non-Windows", cmd.SysProcAttr)
	}
}

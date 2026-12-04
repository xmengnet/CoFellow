//go:build windows

package sysproc

import (
	"os/exec"
	"syscall"
	"testing"
)

// TestHideConsole_SetsNoWindow 钉住 Windows 上的核心契约：
// 必须给子进程加 CREATE_NO_WINDOW，否则 -H=windowsgui 的宿主每启动一次
// 控制台程序（node/git/npx）就会弹出一个黑色窗口。
func TestHideConsole_SetsNoWindow(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	HideConsole(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr = nil, want CREATE_NO_WINDOW")
	}
	if cmd.SysProcAttr.CreationFlags&createNoWindow == 0 {
		t.Errorf("CreationFlags = %#x, missing CREATE_NO_WINDOW", cmd.SysProcAttr.CreationFlags)
	}
}

// TestHideConsole_PreservesExistingFlags 保证不覆盖调用方已设置的标志位，
// 例如后台 bash 在 Windows 上将来可能加入独立的进程组标志。
func TestHideConsole_PreservesExistingFlags(t *testing.T) {
	const callerFlag = syscall.CREATE_NEW_PROCESS_GROUP
	cmd := &exec.Cmd{SysProcAttr: &syscall.SysProcAttr{CreationFlags: callerFlag}}
	HideConsole(cmd)
	if got := cmd.SysProcAttr.CreationFlags; got&callerFlag == 0 || got&createNoWindow == 0 {
		t.Errorf("CreationFlags = %#x, want both caller flag and CREATE_NO_WINDOW", got)
	}
}

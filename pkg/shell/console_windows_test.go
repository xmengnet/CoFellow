//go:build windows

package shell

import "testing"

// windowsCreateNoWindow 是 Win32 的 CREATE_NO_WINDOW（与 pkg/sysproc 一致）。
const windowsCreateNoWindow = 0x08000000

// TestNewCommand_SetsNoWindow 钉住 Windows 上的核心契约：bash 工具与 hooks
// 都经 shell.NewCommand* 起子进程，必须带 CREATE_NO_WINDOW，否则
// -H=windowsgui 的桌面端每跑一条命令就闪出一个黑色控制台窗口。
func TestNewCommand_SetsNoWindow(t *testing.T) {
	cmd := NewCommand("echo hi")
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr = nil, want CREATE_NO_WINDOW")
	}
	if cmd.SysProcAttr.CreationFlags&windowsCreateNoWindow == 0 {
		t.Errorf("CreationFlags = %#x, missing CREATE_NO_WINDOW", cmd.SysProcAttr.CreationFlags)
	}
}

// TestSpecCmd_SetsNoWindow 保证 hooks 走的 Spec.CmdContext 同样带标志。
func TestSpecCmd_SetsNoWindow(t *testing.T) {
	spec := Spec{Path: "cmd.exe", Args: []string{"/c"}}
	cmd := spec.Cmd("echo hi")
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windowsCreateNoWindow == 0 {
		t.Errorf("Spec.Cmd must set CREATE_NO_WINDOW, got %+v", cmd.SysProcAttr)
	}
}

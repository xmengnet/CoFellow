//go:build windows

package sysproc

import (
	"os/exec"
	"syscall"
)

// createNoWindow 是 CREATE_NO_WINDOW：让新进程不分配控制台，也不继承宿主的
// 控制台。Windows 只在「父进程没有控制台」时才给控制台程序新建可见窗口，
// 而桌面端以 -H=windowsgui 构建、恰好没有控制台，所以这里是必需的。
// 数值与 Win32 头文件一致；standard library 未导出该常量。
const createNoWindow = 0x08000000

func hideConsole(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// 位或而不是赋值：调用方可能已经设置了自己的 CreationFlags。
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}

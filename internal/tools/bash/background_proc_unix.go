//go:build !windows

package bash

import (
	"os/exec"
	"syscall"
)

// configureBackgroundProcess 把命令放进独立进程组。
//
// 后台命令结束时只杀「根 shell」不够：它可能拉起 npm dev、vite 等
// 长跑子进程。独立进程组允许用 -pid 一次性终止整棵树。
func configureBackgroundProcess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func killBackgroundProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		_ = cmd.Process.Kill()
	}
}

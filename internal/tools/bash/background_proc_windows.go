//go:build windows

package bash

import "os/exec"

// Windows 没有 POSIX 进程组；先终止外壳进程，后代由系统作业对象/控制台
// 负责。完整作业对象清理留给后续窗口，不在这里假装做到。
func configureBackgroundProcess(cmd *exec.Cmd) {}

func killBackgroundProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

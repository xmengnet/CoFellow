//go:build windows

package bash

import (
	"os/exec"
	"strconv"

	"liyp.cc/cofellow/pkg/sysproc"
)

// Windows 没有 POSIX 进程组：用 taskkill /T 按进程树终止，
// 再对根进程补一次 Kill 兜底（taskkill 不可用时至少收掉直接子进程）。
func configureBackgroundProcess(cmd *exec.Cmd) {}

func killBackgroundProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	// /T：连同子进程一起终止；/F：强制。忽略错误：进程可能已经退出。
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	// 桌面端无控制台，taskkill 同样会弹窗。
	sysproc.HideConsole(kill)
	_ = kill.Run()
	_ = cmd.Process.Kill()
}

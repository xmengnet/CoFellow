//go:build !windows

package browser

import (
	"os"
	"os/exec"
	"syscall"
)

// detachProcess 让浏览器进程脱离 CLI 命令的进程组，命令退出后继续存活。
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcess 向进程发 SIGTERM；失败时退回 SIGKILL。
func killProcess(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		return proc.Kill()
	}
	return nil
}

// processAlive 用 signal 0 探测进程是否存活。
func processAlive(proc *os.Process) bool {
	return proc.Signal(syscall.Signal(0)) == nil
}

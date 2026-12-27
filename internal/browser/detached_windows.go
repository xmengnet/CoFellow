//go:build windows

package browser

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// createNewProcessGroup 是 Windows 的 CREATE_NEW_PROCESS_GROUP 标志。
const createNewProcessGroup = 0x00000008

// detachProcess 让浏览器进程脱离 CLI 命令的进程组，命令退出后继续存活。
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
}

// killProcess 用 taskkill 结束进程树。
func killProcess(pid int) error {
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	return cmd.Run()
}

// processAlive 用 OpenProcess 探测进程是否存活。
func processAlive(proc *os.Process) bool {
	const processQueryLimitedInformation = 0x1000
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(proc.Pid))
	if err != nil {
		return false
	}
	_ = syscall.CloseHandle(h)
	return true
}

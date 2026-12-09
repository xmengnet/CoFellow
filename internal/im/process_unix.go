//go:build !windows

package im

import (
	"errors"
	"syscall"
)

// processAlive 报告 pid 对应的进程是否存在。
//
// # 为什么用 signal 0 而不是 /proc
//
// `syscall.Kill(pid, 0)` 不发任何信号，只做存在性与权限检查，是 POSIX 的
// 标准判活手法（Linux / Darwin / BSD 都支持），且不需要解析 /proc 这种
// 「只存在于 Linux」的路径。与 internal/tools/bash 的 processGroupAlive 同一手法。
//
// 三种返回的解释：
//   - nil：进程存在（且我们有权限给它发信号）。
//   - EPERM：进程存在但属于别人——**算活着**。锁文件里的 pid 只可能是我们自己
//     启动过的实例，但容器/切换用户后残留的锁仍可能指向别人的 pid，那时夺锁
//     会破坏对方（虽然概率极低），保守判活更安全。
//   - ESRCH：进程不存在——真正的陈旧锁。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.EPERM)
}

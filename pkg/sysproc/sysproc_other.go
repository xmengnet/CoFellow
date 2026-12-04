//go:build !windows

package sysproc

import "os/exec"

// hideConsole 在 Unix 上是空操作：子进程没有「控制台窗口」这一概念，
// 终端由 tty 或调用方显式分配。
func hideConsole(cmd *exec.Cmd) {}

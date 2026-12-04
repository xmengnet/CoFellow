//go:build !windows

package mcp

import (
	"os/exec"
)

// buildSubprocessCmd 构造 stdio MCP 子进程。
//
// 非 Windows 平台没有「控制台窗口」概念，也不需要把 .cmd 交给 cmd.exe
// （shebang 由内核处理），因此直接按配置执行。
func buildSubprocessCmd(command string, args []string) *exec.Cmd {
	return exec.Command(command, args...)
}

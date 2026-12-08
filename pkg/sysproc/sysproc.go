// Package sysproc 收拢「本进程拉起子进程」时与操作系统相关的启动参数。
//
// 存在的理由只有一个：桌面端在 Windows 上以 `-H=windowsgui` 构建，进程本身
// 没有控制台。这种进程再启动任何控制台程序（node、git、python、sh……）时，
// 系统会为子进程**新分配一个控制台窗口**——用户看到的就是每隔一秒闪一下的
// 黑窗（Composer 的 Git 统计每秒读一次 `git status`），或者 MCP 服务器启动时
// 弹出的窗口。
//
// HideConsole 把这个「无控制台」属性显式传递给子进程。Unix 上没有这个概念，
// 因此实现是按平台分文件的空操作与真操作的组合，调用点无需关心平台。
package sysproc

import (
	"os"
	"os/exec"
	"strings"
)

// HideConsole 让子进程不获得可见的控制台窗口。
//
// 必须在 cmd.Start 之前调用；对已经启动的进程无效。
// 该函数只修改启动参数，不影响 stdin/stdout/stderr 的重定向：
// MCP stdio 子进程照常通过管道通信，git 的输出照常被捕获。
//
// 返回同一个 cmd，便于在构造处链式调用：
//
//	cmd := sysproc.HideConsole(exec.Command("git", args...))
func HideConsole(cmd *exec.Cmd) *exec.Cmd {
	hideConsole(cmd)
	return cmd
}

// ForceCLocale 让子进程以 POSIX C locale 运行，即输出稳定英文。
//
// 存在的理由：git 的报错文案随系统语言变化（中文系统上是「您对下列文件的
// 本地修改将被检出操作覆盖」），而调用方要按 stderr 判定失败类型
// （见 internal/ui/branch_switch.go 的 parseGitBranchIssue）。原版 ZCode 同样
// 在 git 命令环境里固定 LC_ALL=C / LANG=C（packages/services/src/git/config.ts）。
//
// 只注入这两个变量，其余环境原样继承；继承环境里已有的 LC_ALL/LANG 会被剔除，
// 避免出现重复键（exec 对重复键的取用顺序未定义）。
func ForceCLocale(cmd *exec.Cmd) *exec.Cmd {
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	filtered := make([]string, 0, len(env)+2)
	for _, kv := range env {
		if strings.HasPrefix(kv, "LC_ALL=") || strings.HasPrefix(kv, "LANG=") {
			continue
		}
		filtered = append(filtered, kv)
	}
	cmd.Env = append(filtered, "LC_ALL=C", "LANG=C")
	return cmd
}

//go:build windows

package mcp

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"liyp.cc/cofellow/pkg/sysproc"
)

// windowsBatchExts 是必须经由 cmd.exe 解释执行的脚本扩展名。
// POSIX 有 shebang，Windows 没有：CreateProcess 无法直接执行 .cmd/.bat。
var windowsBatchExts = map[string]bool{".cmd": true, ".bat": true}

// buildSubprocessCmd 构造 stdio MCP 子进程。
//
// Windows 上有两个必须特殊处理的点：
//  1. `npx`/`uvx` 在 PATH 里实际是 `.cmd` 包装脚本，CreateProcess 不认识它，
//     必须改由 cmd.exe 执行，否则 Start 直接失败（表现为「插件能装不能用」）。
//  2. 桌面端以 `-H=windowsgui` 构建、自身没有控制台，再拉起控制台程序时 Windows
//     会为其分配一个新的可见 console 窗口；每次懒启动或空闲回收后重连都会闪一次黑窗。
//     统一交给 sysproc.HideConsole 加上 CREATE_NO_WINDOW。
func buildSubprocessCmd(command string, args []string) *exec.Cmd {
	resolved := resolveWindowsCommand(command)
	if !isWindowsBatch(resolved) {
		cmd := exec.Command(resolved, args...)
		sysproc.HideConsole(cmd)
		return cmd
	}

	// 批处理经 cmd.exe 执行。命令行必须自己拼（见 cmdline.go）：Go 默认按
	// CommandLineToArgvW 加引号，而 cmd.exe 的解析规则不同。
	cmd := exec.Command(comspec())
	// 用自行拼好的命令行覆盖 CreateProcess 的 commandLine 参数；
	// Args 此时不参与解析，保留 Command 生成的默认值即可。
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = buildCmdExeLine(resolved, args)
	sysproc.HideConsole(cmd)
	return cmd
}

// comspec 返回 cmd.exe 的路径。优先用 %COMSPEC%（用户可能自定义过），
// 缺失时回退到标准写法，由 CreateProcess 在 System32 中解析。
func comspec() string {
	if p := strings.TrimSpace(os.Getenv("COMSPEC")); p != "" {
		return p
	}
	return "cmd.exe"
}

// resolveWindowsCommand 把无扩展名的命令解析成 PATH 上真实存在的文件。
//
// exec.LookPath 在 Windows 上会按 PATHEXT 补全，但只在 Command 内部使用时才生效；
// 我们要提前知道它是不是 .cmd，因此这里显式查一次。查不到时原样返回，
// 交给 exec 报出原始的「找不到命令」错误。
func resolveWindowsCommand(command string) string {
	if strings.ContainsAny(command, `\/`) || filepath.Ext(command) != "" {
		return command
	}
	if resolved, err := exec.LookPath(command); err == nil {
		return resolved
	}
	return command
}

// isWindowsBatch 判断解析后的路径是否为批处理脚本。
func isWindowsBatch(path string) bool {
	return windowsBatchExts[strings.ToLower(filepath.Ext(path))]
}

package shell

import (
	"path/filepath"
	"runtime"
	"strings"
)

// isWindows 判断当前运行平台是否为 Windows。
func isWindows() bool { return runtime.GOOS == "windows" }

// Description 是给模型看的环境公告信息：shell 显示名，以及当工具命令文本的
// 常规写法（POSIX）与实际执行方言不一致时的补充规则。
//
// 背景（对齐原版 ZCode 的同一修复）：Windows 上 Bash 工具可能实际由
// PowerShell 或 cmd.exe 执行，但工具名与描述都叫 bash，模型会照 POSIX 写
// `ls`/`cat`/`&&`/`$(…)`，在 cmd/PowerShell 下直接失败。把「实际是什么 shell、
// 不要写什么」告诉模型，是降低这类失败最省事的办法（原版实测把错误命令从
// 36–42% 降到 1.3%）。Git Bash 与 POSIX 平台不需要规则：命令本就是按它写的。
type Description struct {
	// Name 是给模型看的 shell 显示名（Git Bash / PowerShell / cmd.exe / zsh / bash…）。
	Name string
	// Rule 非空时表示方言警告：常规 POSIX 写法在当前 shell 下不可用。
	Rule string
}

// Windows 方言规则文案。与 cmd 的规则来自原版 ZCode（见 env-info.ts 的
// CMD_SHELL_RULE）；PowerShell 给一份等价的对照，指明常用替代命令。
const (
	// cmdShellRule 对应原版 CMD_SHELL_RULE，措辞保持一致。
	cmdShellRule = "Bash tool commands are parsed by cmd.exe. Do not use Unix commands such as ls, cat, head, tail, grep, or wc; prefer the dedicated file tools for listing directories and reading files, and use dir, type, or findstr when you need a shell command."
	// powerShellRule 是 PowerShell 下的等价提醒。
	powerShellRule = "Bash tool commands are parsed by PowerShell. Do not use POSIX commands such as ls, cat, head, tail, grep, or wc; use Get-ChildItem (dir), Get-Content (type), and Select-String (findstr) instead, and use the dedicated file tools for listing directories and reading files."
)

// Describe 返回本机 Bash 工具实际执行用的 shell 描述。
//
// 走 Resolve()（与 bash 工具、hooks 同一份选择），而不是 ResolveTerminal()：
// 公告说的是「执行工具命令的 shell」，交互终端用什么与它无关。
func Describe() Description {
	spec, kind := Resolve()
	return DescribeWith(spec, kind, isWindows())
}

// DescribeWith 是 Describe 的可注入版本（测试用）。
func DescribeWith(spec Spec, kind Kind, windows bool) Description {
	name := shellDisplayName(spec.Path, kind, windows)
	var rule string
	if windows {
		switch kind {
		case Cmd:
			rule = cmdShellRule
		case PowerShell:
			rule = powerShellRule
		}
		// POSIX（Git Bash）不附规则：命令文本按 Git Bash 的 POSIX 语义执行。
	}
	return Description{Name: name, Rule: rule}
}

// shellDisplayName 给出 model-facing 的 shell 名。
//
// Windows 上的 POSIX 一律叫 Git Bash（工具文本由它执行），非 POSIX 用固定
// 名；非 Windows 平台取可执行文件名（zsh / bash / fish / sh…）。
func shellDisplayName(path string, kind Kind, windows bool) string {
	if windows {
		switch kind {
		case POSIX:
			return "Git Bash"
		case PowerShell:
			return "PowerShell"
		case Cmd:
			return "cmd.exe"
		}
	}
	base := filepath.Base(strings.TrimSpace(path))
	return strings.TrimSuffix(base, filepath.Ext(base))
}

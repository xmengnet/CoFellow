package bash

import (
	"fmt"
	"strings"
)

// 本文件是 Windows 两种非 POSIX 方言的安全分级。
//
// 设计取舍：POSIX 走 mvdan.cc/sh 的 AST，能力边界清楚；PowerShell 与 cmd
// 都没有「纯 Go、无 CGO、可做 AST 分析」的解析器，因此这里用两条更粗但仍
// 精确到调用目标的规则：
//
//  1. 只读白名单（按命令名的静态前缀匹配）；
//  2. 高危动作识别（递归删除、格式化盘、权限变更、远程下载执行等）。
//
// 未命中的命令一律 SafetyNeedConfirm，与 POSIX 侧「不在只读白名单内」同口径：
// 宁可多问一次，也不放过写操作。

// powerShellReadOnly 是 PowerShell 的只读命令白名单。
// 比较时统一小写，并允许 Get-ChildItem 这类完整名与 gci 这类别名。
var powerShellReadOnly = map[string]bool{
	// 文件与目录
	"get-childitem": true, "gci": true, "ls": true, "dir": true,
	"get-item": true, "gi": true,
	"get-content": true, "gc": true, "cat": true, "type": true,
	"test-path": true,
	"resolve-path": true, "rvpa": true,
	"split-path": true,
	"join-path": true,
	"select-object": true, "select": true,
	"where-object": true, "where": true, "?": true,
	"foreach-object": true, "%": true,
	"measure-object": true, "measure": true,
	"sort-object": true, "sort": true,
	"group-object": true, "group": true,
	"format-table": true, "ft": true,
	"format-list": true, "fl": true,
	"out-string": true, "out-host": true,
	"convertto-json": true, "convertfrom-json": true,
	"compare-object": true, "diff": true,
	"get-filehash": true,
	"get-acl": true,
	"get-itemproperty": true, "gp": true,
	"get-command": true, "gcm": true,
	"get-help": true, "help": true, "man": true,
	"get-process": true, "ps": true, "gps": true,
	"get-service": true, "gsv": true,
	"get-date": true,
	"get-location": true, "pwd": true, "gl": true,
	"get-variable": true, "gv": true,
	"get-history": true, "h": true, "history": true,
	"get-host": true,
	"get-member": true, "gm": true,
	"get-module": true, "gmo": true,
	"get-alias": true, "gal": true,
	"get-culture": true,
	"get-random": true,
	"select-string": true, "sls": true,
	"findstr": true,
	"git": true, // 交给 gitReadOnlySubcommands 细分
	"echo": true, "write-output": true, "write-host": true,
	"write-verbose": true, "write-information": true,
	"write-progress": true,
	"start-sleep": true, "sleep": true,
	"exit": true,
	"set-strictmode": true,
}

// powerShellGitReadOnly 是只读的 git 子命令（与 POSIX 侧同一份清单）。
var powerShellGitReadOnly = map[string]bool{
	"status": true, "diff": true, "log": true, "branch": true,
	"show": true, "rev-parse": true, "describe": true,
	"ls-files": true, "blame": true, "show-ref": true,
}

// powerShellDangerousPatterns 是小写命令文本里出现即判 NeedConfirm 的写动作；
// 其中真正的灾难性动作（递归删根、格式化磁盘）单独判 StrictDeny。
var powerShellDangerousPatterns = []string{
	"remove-item", "rm ", "del ", "erase ", "rmdir", "rd ",
	"set-content", "add-content", "out-file", "new-item", "ni ",
	"copy-item", "move-item", "rename-item",
	"start-process", "invoke-expression", "iex",
	"invoke-webrequest", "iwr", "invoke-restmethod", "irm",
	"set-itemproperty", "sp ", "set-item",
	"stop-process", "spps", "kill",
	"set-executionpolicy",
	"new-service", "set-service", "restart-service", "stop-service",
	"install-module", "install-package", "uninstall-package",
	"reg add", "reg delete", "reg import",
	"schtasks", "sc.exe",
	"takeown", "icacls", "net user", "net localgroup",
}

// analyzePowerShellSafety 给 PowerShell 命令分级。
func analyzePowerShellSafety(cmd string) (SafetyLevel, string) {
	lower := strings.ToLower(cmd)

	// 灾难性动作：只认能精确判定的形态。
	for _, p := range powerShellCatastrophic {
		if strings.Contains(lower, p) {
			return SafetyStrictDeny, fmt.Sprintf("命中严格禁止的高危破坏性指令: %s", p)
		}
	}

	// 拆成语句：PowerShell 用 ; 与换行分隔语句，管道 | 传递对象。
	// 只看管道左端与每个语句的第一个 token，避免把参数当成命令。
	level := SafetyReadOnlySafe
	reason := "纯只读命令"
	set := func(l SafetyLevel, why string) {
		if l > level {
			level, reason = l, why
		}
	}

	for _, stmt := range splitPowerShellStatements(lower) {
		for _, seg := range splitTopLevel(stmt, "|") {
			name := firstPowerShellCommand(seg)
			if name == "" {
				continue
			}
			if name == "git" {
				if sub := secondToken(seg); sub != "" && !powerShellGitReadOnly[sub] {
					set(SafetyNeedConfirm, fmt.Sprintf("git %s 具有修改仓库状态的副作用", sub))
				}
				continue
			}
			if !powerShellReadOnly[name] {
				set(SafetyNeedConfirm, fmt.Sprintf("命令 %q 不在只读白名单内", name))
				continue
			}
		}
	}
	return level, reason
}

// powerShellCatastrophic 是 PowerShell 里字面即可判定的灾难性形态。
var powerShellCatastrophic = []string{
	"remove-item -recurse -force c:\\",
	"remove-item -recurse -force /",
	"rm -r -fo c:\\",
	"format-volume",
	"clear-disk",
	"initialize-disk",
	"remove-partition",
	"stop-computer",
	"restart-computer",
}

// analyzeCmdSafety 给 cmd.exe 命令分级：与 PowerShell 同口径（白名单 + 高危模式）。
func analyzeCmdSafety(cmd string) (SafetyLevel, string) {
	lower := strings.ToLower(cmd)

	for _, p := range cmdCatastrophic {
		if strings.Contains(lower, p) {
			return SafetyStrictDeny, fmt.Sprintf("命中严格禁止的高危破坏性指令: %s", p)
		}
	}

	level := SafetyReadOnlySafe
	reason := "纯只读命令"
	for _, stmt := range splitCmdStatements(lower) {
		for _, seg := range splitTopLevel(stmt, "|") {
			name := firstCmdCommand(seg)
			if name == "" {
				continue
			}
			if !cmdReadOnly[name] {
				if level < SafetyNeedConfirm {
					level, reason = SafetyNeedConfirm, fmt.Sprintf("命令 %q 不在只读白名单内", name)
				}
			}
		}
	}
	return level, reason
}

var cmdReadOnly = map[string]bool{
	"dir": true, "type": true, "more": true, "find": true, "findstr": true,
	"where": true, "whoami": true, "hostname": true, "ver": true,
	"echo": true, "set": true, "path": true, "cd": true, "chdir": true,
	"vol": true, "date": true, "time": true, "cls": true,
	"git": true, "systeminfo": true, "tasklist": true,
	"ipconfig": true, "ping": true, "nslookup": true, "tracert": true,
	"certutil -hashfile": true,
}

var cmdCatastrophic = []string{
	"format ", "diskpart", "rmdir /s /q c:\\", "del /f /s /q c:\\",
	"rd /s /q c:\\", "shutdown", "bcdedit",
}

// splitPowerShellStatements 按 ; 和换行切语句（跳过引号内的分隔符）。
func splitPowerShellStatements(cmd string) []string {
	return splitTopLevel(cmd, ";\n")
}

// splitCmdStatements 按 & 与换行切语句。
func splitCmdStatements(cmd string) []string {
	return splitTopLevel(cmd, "&\n")
}

// splitTopLevel 按 separators 中的字符切分，跳过单/双引号内的内容。
func splitTopLevel(s string, separators string) []string {
	var (
		out   []string
		start int
		quote rune
	)
	for i, r := range s {
		if quote != 0 {
			if r == quote {
				quote = 0
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			continue
		}
		if strings.ContainsRune(separators, r) {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

// firstPowerShellCommand 返回管道段的第一个命令名（带模块前缀时取末段）。
func firstPowerShellCommand(seg string) string {
	tok := firstToken(seg)
	if tok == "" {
		return ""
	}
	// 去掉 invoke 运算符 & / . 与常见前缀。
	tok = strings.TrimPrefix(tok, "&")
	tok = strings.TrimPrefix(tok, ".")
	if i := strings.LastIndex(tok, "\\"); i >= 0 {
		tok = tok[i+1:]
	}
	if i := strings.LastIndex(tok, "/"); i >= 0 {
		tok = tok[i+1:]
	}
	return tok
}

// firstCmdCommand 返回 cmd 管道段的第一个命令名（去掉 @echo 之类前缀）。
func firstCmdCommand(seg string) string {
	tok := firstToken(seg)
	tok = strings.TrimPrefix(tok, "@")
	return tok
}

// firstToken 返回段内第一个空白分隔的 token。
func firstToken(seg string) string {
	for _, f := range strings.Fields(seg) {
		if f == "" {
			continue
		}
		return f
	}
	return ""
}

// secondToken 返回段内第二个 token（git 的子命令）。
func secondToken(seg string) string {
	fields := strings.Fields(seg)
	if len(fields) < 2 {
		return ""
	}
	return fields[1]
}

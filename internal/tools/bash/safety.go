package bash

import (
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// SafetyLevel 命令安全等级枚举
type SafetyLevel int

const (
	SafetyReadOnlySafe SafetyLevel = iota // 确认纯只读，可并发且无需授权
	SafetyNeedConfirm                     // 涉及写入、编译、网络或环境变更，需串行执行并授权
	SafetyStrictDeny                      // 包含高危破坏性指令，绝对拒绝
)

// 只读基础命令白名单
var readOnlyCommands = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true,
	"grep": true, "rg": true, "find": true, "file": true,
	"stat": true, "wc": true, "which": true, "pwd": true,
	"echo": true, "printf": true, "diff": true, "jq": true,
}

// 严格拒绝的高危黑名单模式
var strictDenyPatterns = []string{
	"rm -rf /",
	"rm -rf /*",
	"mkfs",
	":(){ :|:& };:", // fork 炸弹
	"> /dev/sda",
	"dd if=",
}

// AnalyzeCommandSafety 基于 POSIX Shell 抽象语法树（AST）静态分析命令安全性
func AnalyzeCommandSafety(cmdStr string) (SafetyLevel, string) {
	trimmed := strings.TrimSpace(cmdStr)
	if trimmed == "" {
		return SafetyReadOnlySafe, "空命令"
	}

	for _, pattern := range strictDenyPatterns {
		if strings.Contains(trimmed, pattern) {
			return SafetyStrictDeny, fmt.Sprintf("命中严格禁止的高危破坏性指令: %s", pattern)
		}
	}

	parser := syntax.NewParser()
	file, err := parser.Parse(strings.NewReader(cmdStr), "")
	if err != nil {
		return SafetyNeedConfirm, fmt.Sprintf("无法静态解析命令抽象语法树: %v", err)
	}

	isSafe := true
	reason := "纯只读命令"

	syntax.Walk(file, func(node syntax.Node) bool {
		switch x := node.(type) {
		case *syntax.Redirect:
			// 存在 > 或 >> 重定向，判定为写操作
			if x.Op == syntax.RdrOut || x.Op == syntax.AppOut {
				isSafe = false
				reason = "命令包含写入重定向 (> 或 >>)"
				return false
			}

		case *syntax.CallExpr:
			if len(x.Args) > 0 {
				cmdName := extractLiteral(x.Args[0])
				// 针对 git 子命令进行深层细粒度审计
				if cmdName == "git" && len(x.Args) > 1 {
					subCmd := extractLiteral(x.Args[1])
					switch subCmd {
					case "status", "diff", "log", "branch", "show", "rev-parse":
						// 只读 git 子命令放行
					default:
						isSafe = false
						reason = fmt.Sprintf("git %s 具有修改仓库状态的副作用", subCmd)
						return false
					}
				} else if !readOnlyCommands[cmdName] {
					isSafe = false
					reason = fmt.Sprintf("命令 %q 不在只读白名单内", cmdName)
					return false
				}
			}
		}
		return true
	})

	if !isSafe {
		return SafetyNeedConfirm, reason
	}
	return SafetyReadOnlySafe, "纯只读命令"
}

func extractLiteral(word *syntax.Word) string {
	if word == nil {
		return ""
	}
	var sb strings.Builder
	for _, part := range word.Parts {
		if lit, ok := part.(*syntax.Lit); ok {
			sb.WriteString(lit.Value)
		}
	}
	return sb.String()
}

package bash

import (
	"fmt"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"liyp.cc/cofellow/pkg/shell"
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

// strictDenyLiterals 无歧义灾难性指令的字面特征，只保留无法靠参数精确判定的形态
// （fork 炸弹是函数定义 + 调用，参数化分析无从下手）。
//
// 历史教训：这里曾放着 "rm -rf /"、"mkfs"、"dd if=" 等宽松子串，命中过
// rm -rf /var/tmp/cache、dd if=/dev/zero of=./test.bin、mkfs.ext4 ./disk.img
// 这类日常命令——它们被硬拒，用户连审批弹窗都看不到。rm/mkfs/dd 现在一律
// 由 catastrophicCall 按参数目标精确判定。
var strictDenyLiterals = []string{
	":(){ :|:& };:", // fork 炸弹
}

// rawDiskPrefixes 裸块设备路径前缀：写入/格式化这些节点等于毁盘。
// /dev/null、/dev/tty 等伪设备与 /dev/loop*（文件镜像回环，测试常用）不在其中。
var rawDiskPrefixes = []string{
	"/dev/sd", "/dev/vd", "/dev/xvd", "/dev/nvme", "/dev/mmcblk",
	"/dev/md", "/dev/dm-", "/dev/mapper/",
}

// AnalyzeCommandSafety 静态分析命令安全性。
//
// 分级规则按 shell 方言分开：POSIX 走 mvdan.cc/sh 的 AST（精确到参数）；
// PowerShell 没有等价的纯 Go 解析器，用词法白名单 + 高危模式识别。
//
// 为什么必须分方言：PowerShell 命令（Get-ChildItem、Remove-Item -Recurse）
// 交给 sh 解析器必然 SyntaxError，原实现会一律落到「需用户确认」——
// 在 Windows 上等于每条只读命令都弹审批，Agent 无法自主工作。
func AnalyzeCommandSafety(cmdStr string) (SafetyLevel, string) {
	return analyzeCommandSafety(cmdStr, shellDialect())
}

// shellDialect 返回当前平台执行命令文本的方言。
func shellDialect() shell.Kind {
	_, kind := shell.Resolve()
	return kind
}

func analyzeCommandSafety(cmdStr string, dialect shell.Kind) (SafetyLevel, string) {
	trimmed := strings.TrimSpace(cmdStr)
	if trimmed == "" {
		return SafetyReadOnlySafe, "空命令"
	}

	for _, pattern := range strictDenyLiterals {
		if strings.Contains(trimmed, pattern) {
			return SafetyStrictDeny, fmt.Sprintf("命中严格禁止的高危破坏性指令: %s", pattern)
		}
	}

	if dialect == shell.PowerShell {
		return analyzePowerShellSafety(trimmed)
	}
	if dialect == shell.Cmd {
		return analyzeCmdSafety(trimmed)
	}

	parser := syntax.NewParser()
	file, err := parser.Parse(strings.NewReader(cmdStr), "")
	if err != nil {
		return SafetyNeedConfirm, fmt.Sprintf("无法静态解析命令抽象语法树: %v", err)
	}

	level := SafetyReadOnlySafe
	reason := "纯只读命令"
	set := func(l SafetyLevel, why string) {
		// 只升不降：一条命令里可能同时出现「写重定向」与「毁盘调用」，
		// 结论必须取最坏等级，后到的低等级不得覆盖 StrictDeny。
		if l > level {
			level, reason = l, why
		}
	}

	syntax.Walk(file, func(node syntax.Node) bool {
		if level == SafetyStrictDeny {
			return false
		}
		switch x := node.(type) {
		case *syntax.Redirect:
			// 存在 > 或 >> 重定向，判定为写操作；写穿裸块设备属于灾难性。
			if x.Op == syntax.RdrOut || x.Op == syntax.AppOut {
				if isRawDiskPath(extractLiteral(x.Word)) {
					set(SafetyStrictDeny, "命中严格禁止的高危破坏性指令: 重定向写入裸块设备")
					return false
				}
				set(SafetyNeedConfirm, "命令包含写入重定向 (> 或 >>)")
				return false
			}

		case *syntax.CallExpr:
			if len(x.Args) > 0 {
				cmdName := extractLiteral(x.Args[0])
				// 灾难性调用按参数目标精确判定：rm 的目标是根、mkfs/dd 的目标是
				// 裸块设备。目标不在此列的一律不命中，退回常规分级（通常是「询问用户」）。
				if why, boom := catastrophicCall(cmdName, x.Args[1:]); boom {
					set(SafetyStrictDeny, why)
					return false
				}
				// 针对 git 子命令进行深层细粒度审计
				if cmdName == "git" && len(x.Args) > 1 {
					subCmd := extractLiteral(x.Args[1])
					switch subCmd {
					case "status", "diff", "log", "branch", "show", "rev-parse":
						// 只读 git 子命令放行
					default:
						set(SafetyNeedConfirm, fmt.Sprintf("git %s 具有修改仓库状态的副作用", subCmd))
						return false
					}
				} else if !readOnlyCommands[cmdName] {
					set(SafetyNeedConfirm, fmt.Sprintf("命令 %q 不在只读白名单内", cmdName))
					return false
				}
			}
		}
		return true
	})

	return level, reason
}

// catastrophicCall 识别字面无歧义的灾难性调用，返回理由与是否命中。
// 三个判定都精确到参数目标：
//   - rm 的删除目标是根目录（清洗后为 / 或 /*，拦住 rm -rf /./ 之类的等价写法）；
//   - mkfs 的格式化目标是裸块设备（mkfs.ext4 ./disk.img 这类文件镜像不命中）；
//   - dd 的写入目标是裸块设备（dd if=/dev/zero of=./test 这类压测不命中，
//     dd if=/dev/sda of=./backup.img 这类整盘备份也不命中）。
func catastrophicCall(cmdName string, args []*syntax.Word) (string, bool) {
	switch {
	case cmdName == "rm" && rmTargetsRoot(args):
		return "命中严格禁止的高危破坏性指令: rm -rf / (递归删除根目录)", true
	case strings.HasPrefix(cmdName, "mkfs") && anyArgMatches(args, isRawDiskPath):
		return "命中严格禁止的高危破坏性指令: mkfs (格式化裸块设备)", true
	case cmdName == "dd" && anyArgMatches(args, func(v string) bool {
		return strings.HasPrefix(v, "of=") && isRawDiskPath(strings.TrimPrefix(v, "of="))
	}):
		return "命中严格禁止的高危破坏性指令: dd (写入裸块设备)", true
	}
	return "", false
}

// rmTargetsRoot 判断 rm 的删除目标是否根目录。
// 目标可能是 /、//、/./ 等等价写法，统一清洗后比较；通配形态 /* 单独识别
// （清洗不会把 /* 归一到 /）。
func rmTargetsRoot(args []*syntax.Word) bool {
	for _, w := range args {
		v := extractLiteral(w)
		if v == "" {
			continue
		}
		if cleaned := filepath.Clean(v); cleaned == "/" || cleaned == "/*" {
			return true
		}
	}
	return false
}

// anyArgMatches 判断是否存在字面参数命中 pred。
// 含动态部分（变量/命令替换）的参数字面值为空、不命中——无法静态判定的命令
// 最终走「询问用户」通道，既不误杀也不放行。
func anyArgMatches(args []*syntax.Word, pred func(string) bool) bool {
	for _, w := range args {
		if v := extractLiteral(w); v != "" && pred(v) {
			return true
		}
	}
	return false
}

// isRawDiskPath 判断路径是否裸块设备节点。
func isRawDiskPath(path string) bool {
	for _, prefix := range rawDiskPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// extractLiteral 提取单词的静态字面值，引号内的纯文本同样算字面
// （rm -rf "/" 与 rm -rf / 等价，必须一起拦）。含参数展开/命令替换等动态部分时
// 返回空串——无法静态判定的内容既不能当作命中依据，也不能当作放行依据。
func extractLiteral(word *syntax.Word) string {
	if word == nil {
		return ""
	}
	var sb strings.Builder
	for _, part := range word.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			sb.WriteString(p.Value)
		case *syntax.SglQuoted:
			sb.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, inner := range p.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok {
					return ""
				}
				sb.WriteString(lit.Value)
			}
		default:
			return ""
		}
	}
	return sb.String()
}

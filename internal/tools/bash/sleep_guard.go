package bash

import (
	"fmt"
	"strconv"
	"strings"
)

// minBlockedForegroundSleepSeconds 是前台 sleep 被拦截的秒数阈值。
// 与原版 ZCode「前台 sleep 拦截」一致：等条件该用后台 until 循环，
// 等已启动的命令该用 run_in_background，而不是占住整个 turn。
const minBlockedForegroundSleepSeconds = 25

// maxSleepGuardCommandChars 超过后不做结构解析，按整条命令判断。
const maxSleepGuardCommandChars = 10_000

// checkForegroundSleep 拒绝以长 sleep 开头的前台命令。
//
// 判定只针对第一个顶层元素（按 ; 换行 & && || | 切分，跳过引号内），
// 去掉简单命令的重定向后再匹配 `sleep <秒数>`。前置赋值（FOO=1 sleep 30）
// 与子 shell、控制结构按原文判断，都不会命中——与原版行为一致。
func checkForegroundSleep(command string) error {
	first, rest := splitFirstTopLevelElement(command)

	// 去掉简单命令末尾的重定向（sleep 30 > /dev/null 按 sleep 30 判断）。
	first = stripRedirections(first)
	trimmed := strings.TrimSpace(first)
	if trimmed == "" {
		return nil
	}
	fields := strings.Fields(trimmed)
	if len(fields) != 2 || fields[0] != "sleep" {
		return nil
	}
	seconds, err := strconv.ParseFloat(fields[1], 64)
	if err != nil || seconds < minBlockedForegroundSleepSeconds {
		return nil
	}

	reason := fmt.Sprintf("standalone sleep %s", formatSleepSeconds(seconds))
	if rest != "" {
		reason = fmt.Sprintf("sleep %s followed by: %s", formatSleepSeconds(seconds), rest)
	}
	return fmt.Errorf(
		"Blocked: %s. To wait for a condition, run an until-loop with run_in_background: true "+
			"(e.g. `until <check>; do sleep 2; done`); you are notified when it exits. "+
			"To wait for a command you started, use run_in_background: true. "+
			"Do not chain shorter sleeps to work around this block.",
		reason,
	)
}

// splitFirstTopLevelElement 返回第一个顶层元素与其余元素（去掉运算符、
// 各自 trim 后用一个空格连接）。超过长度上限或引号未闭合时按整条命令判断。
func splitFirstTopLevelElement(command string) (first, rest string) {
	if len(command) > maxSleepGuardCommandChars {
		return command, ""
	}
	var (
		quote   rune
		escaped bool
		split   = -1
	)
	for i, r := range command {
		if escaped {
			escaped = false
			continue
		}
		if quote != 0 {
			if r == '\\' && quote == '"' {
				escaped = true
			} else if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
		case '\\':
			escaped = true
		case ';', '\n', '&', '|':
			split = i
		}
		if split >= 0 {
			break
		}
	}
	if split < 0 {
		return command, ""
	}
	first = command[:split]
	rest = command[split:]
	// 去掉开头的运算符（&& || |& ; 换行 &），再裁掉空白。
	rest = strings.TrimLeft(rest, "&|; \t\n")
	rest = strings.TrimSpace(rest)
	return first, rest
}

// stripRedirections 截掉第一个未加引号的重定向符之后的全部内容。
// 只处理简单命令的尾部重定向，足够覆盖 sleep 的真实写法。
func stripRedirections(element string) string {
	var quote rune
	escaped := false
	for i, r := range element {
		if escaped {
			escaped = false
			continue
		}
		if quote != 0 {
			if r == '\\' && quote == '"' {
				escaped = true
			} else if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
		case '\\':
			escaped = true
		case '<', '>':
			return element[:i]
		}
	}
	return element
}

// formatSleepSeconds 按 parseInt 的视觉习惯输出秒数：25.0 → 25。
func formatSleepSeconds(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

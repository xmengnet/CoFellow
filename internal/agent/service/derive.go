package service

// derive.go：会话标题派生（kernel-ui-decoupling-spec.md §10.1 A 表 #4）。
//
// 原实现长在 ui/chat.go 的 deriveTaskTitle，只服务桌面新建任务；
// Bot / CLI / 手机的会话命名必须一致，因此下沉为内核公共件。

import (
	"strings"
	"time"
)

// DeriveTitle 从用户输入派生会话标题：
// 去 Markdown 行首符号、压缩空白、截断 40 rune；空输入给时间戳兜底。
func DeriveTitle(prompt string) string {
	clean := strings.ReplaceAll(prompt, "\r", " ")
	clean = strings.ReplaceAll(clean, "\n", " ")
	clean = strings.TrimSpace(clean)

	// 去掉行首 Markdown 标题/引用/列表符号，避免标题以 "###" 开头。
	for {
		trimmed := strings.TrimLeft(clean, "#>*-— \t0123456789.")
		if trimmed == clean {
			break
		}
		clean = strings.TrimSpace(trimmed)
	}

	// 压缩连续空白。
	clean = strings.Join(strings.Fields(clean), " ")
	if clean == "" {
		return "新任务 " + time.Now().Format("01-02 15:04")
	}

	runes := []rune(clean)
	if len(runes) > 40 {
		clean = string(runes[:38]) + "…"
	}
	return clean
}

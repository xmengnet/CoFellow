package session

import (
	"strconv"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// BackfillDisplayText 给旧版技能展开消息补回展示原文。
//
// 2026-11 之前的历史没有 ModelMessage.DisplayText：用户敲 `/skill args` 时，
// 展开后的整段技能正文被直接写进 Content，气泡、标题与恢复快照只能显示这篇长文。
// 模板是固定的（见 internal/ui/composer_context.go 的 resolveSlashPrompt）：
//
//	Load and execute skill "<name>" (path: <path>).
//	Arguments: <args>
//
//	Instructions:
//	...
//
// 能精确识别这个模板时补上 `/name args`；识别不了就保持原样
// （普通提问、插件命令模板都不长这样）。加载时执行一次，下一次 SaveSession
// 会把补好的值落盘，之后各端读到的都是同一份展示原文。
func BackfillDisplayText(messages []types.ModelMessage) {
	for i := range messages {
		if messages[i].Role != types.RoleUser || strings.TrimSpace(messages[i].DisplayText) != "" {
			continue
		}
		text := firstTextBlock(messages[i].Content)
		if text == "" {
			continue
		}
		if display, ok := legacySkillDisplay(text); ok {
			messages[i].DisplayText = display
		}
	}
}

// firstTextBlock 取消息的第一段文本。技能展开后的提示词总是第一个文本块
// （附件在它后面），不需要为前缀判定把整份内容拼成一个字符串。
func firstTextBlock(content types.ModelMessageContent) string {
	if content.IsText {
		return content.Text
	}
	for _, b := range content.Blocks {
		if b.Type == types.BlockText && b.Text != "" {
			return b.Text
		}
	}
	return ""
}

// legacySkillDisplay 从旧版技能展开模板还原 `/name args`。
func legacySkillDisplay(text string) (string, bool) {
	const prefix = "Load and execute skill "
	if !strings.HasPrefix(text, prefix) {
		return "", false
	}
	rest := text[len(prefix):]
	// 技能名是 Go %q 的结果：带引号，内部引号/反斜杠会被转义。
	if !strings.HasPrefix(rest, `"`) {
		return "", false
	}
	end := 1
	for end < len(rest) && rest[end] != '"' {
		if rest[end] == '\\' {
			end++
		}
		end++
	}
	if end >= len(rest) {
		return "", false
	}
	name, err := strconv.Unquote(rest[:end+1])
	if err != nil || name == "" {
		return "", false
	}
	rest = rest[end+1:]

	// 模板固定接 ` (path: ...).`，随后才是 Arguments；path 里可能出现 `)`，
	// 所以以 Arguments 标记为准而不是找第一个 `)`。
	const argsPrefix = ").\nArguments: "
	if !strings.HasPrefix(rest, " (path: ") {
		return "", false
	}
	at := strings.Index(rest, argsPrefix)
	if at < 0 {
		return "", false
	}
	args := rest[at+len(argsPrefix):]
	const instructions = "\n\nInstructions:\n"
	endInstructions := strings.Index(args, instructions)
	if endInstructions < 0 {
		return "", false
	}
	args = args[:endInstructions]
	if strings.TrimSpace(args) == "" {
		return "/" + name, true
	}
	return "/" + name + " " + args, true
}

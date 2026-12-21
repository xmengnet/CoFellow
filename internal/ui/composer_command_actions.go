package ui

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"liyp.cc/cofellow/internal/command"
	"liyp.cc/cofellow/locales"
)

// 本文件承载「命令目录 → 桌面端执行」之间的胶水。
//
// 目录（internal/command）负责声明命令与文案，resolveSlashPrompt 负责分发；
// 这里只放那些需要 ChatApp 状态的辅助动作。原则：**目录里声明了，
// 就必须给出明确结果**——要么真的执行，要么告诉用户本端不支持，
// 绝不能让它静默退化成一条发给模型的消息。

// showCommandHelp 处理 /help 与 /help <command>：把目录渲染成提示信息。
//
// 帮助只在本机输出，不创建轮次、不消耗 token。与 /help 的输出体积相比，
// 状态栏 + toast 是当前界面已有的反馈通道；后续若加「本地消息气泡」，
// 只需改这一处。
func (app *ChatApp) showCommandHelp(args string) {
	gate := command.Gate{BuddyCanonical: app.currentSessionIsBuddyCanonical()}
	text := command.Help(args, gate)
	// toast 只显示首行作为标题，完整内容交给调用方决定落点。
	lines := strings.SplitN(text, "\n", 2)
	app.StatusMessage = text
	desc := ""
	if len(lines) > 1 {
		desc = lines[1]
	}
	app.toast(feedback.ToastSuccess, lines[0], desc)
}

// commandUnsupported 统一报告「该命令在当前端不支持」。
//
// 不静默失败：用户敲了 /model 却看到模型莫名其妙回一句无关的话，
// 比看到「本端暂不支持」更难排查。
func (app *ChatApp) commandUnsupported(name, hint string) {
	msg := locales.ComposerCommandUnsupported(name)
	if hint != "" {
		msg += "：" + hint
	}
	app.StatusMessage = msg
	app.toast(feedback.ToastWarning, locales.ComposerCommandUnsupportedTitle(name), hint)
}

// initWorkspacePrompt 是 /init 展开的提示词：检查工作区并创建或更新 AGENTS.md。
//
// 对齐原版 ZCode 的语义：目标是**工作区根目录**的 AGENTS.md，
// 不是用户级 ~/.cofellow/AGENTS.md；已存在时必须编辑而不是覆盖。
func initWorkspacePrompt() string {
	return strings.Join([]string{
		"检查当前工作区，并创建或更新工作区根目录的 AGENTS.md（不要改动用户级 AGENTS.md）。",
		"",
		"要求：",
		"1. 先读现有的 AGENTS.md（如果有），保留其中仍然正确的内容，只做必要的修改或补充；",
		"2. 如果不存在，则根据仓库的实际结构、构建命令、测试命令与代码约定新建；",
		"3. 内容应简洁、可执行，重点写清「怎么构建、怎么测试、有哪些必须遵守的约定」；",
		"4. 不要凭空编造命令——每条命令都要能在仓库里找到依据。",
	}, "\n")
}

// splitSkillCommandArgs 按 `/skill <name> [task]` 的约定切出技能名与任务正文。
//
// 名称之后的全部文本都是任务描述（可以含空格），与原版 parseSkillCommandArgs 一致。
func splitSkillCommandArgs(args string) (name, task string) {
	trimmed := strings.TrimSpace(args)
	if trimmed == "" {
		return "", ""
	}
	if i := strings.IndexFunc(trimmed, unicode.IsSpace); i >= 0 {
		return trimmed[:i], strings.TrimSpace(trimmed[i:])
	}
	return trimmed, ""
}

// skillPrompt 查找技能并展开成「先调用 Skill 工具加载，再按内容执行」的提示词。
//
// 桌面端与 CLI 共用同一模板，保证两端行为一致。
func (app *ChatApp) skillPrompt(name, task string) (string, bool) {
	if app.SkillCatalog == nil {
		return "", false
	}
	for _, s := range app.SkillCatalog() {
		if !strings.EqualFold(s.Name, name) {
			continue
		}
		if s.Disabled {
			app.StatusMessage = locales.ComposerCommandSkillDisabled(s.Name)
			return "", false
		}
		return skillExpansionPrompt(s, task), true
	}
	return "", false
}

// skillExpansionPrompt 是技能展开的统一模板。
func skillExpansionPrompt(s SkillItem, task string) string {
	return "Load and execute skill " + strconv.Quote(s.Name) +
		" (path: " + s.Path + ").\nArguments: " + strings.TrimSpace(task) +
		"\n\nInstructions:\n" + s.Content
}

// listSkills 把已加载技能汇总进状态栏与提示。
func (app *ChatApp) listSkills() {
	if app.SkillCatalog == nil {
		app.StatusMessage = locales.ComposerCommandNoSkillDir()
		return
	}
	skills := app.SkillCatalog()
	if len(skills) == 0 {
		app.StatusMessage = locales.ComposerCommandNoSkills()
		app.toast(feedback.ToastWarning, locales.ComposerCommandNoSkillsTitle(), locales.ComposerCommandNoSkillsHint())
		return
	}
	names := make([]string, 0, len(skills))
	for _, s := range skills {
		name := s.Name
		if s.Disabled {
			name += locales.ComposerCommandDisabledSuffix()
		}
		names = append(names, name)
	}
	app.StatusMessage = locales.ComposerCommandSkillsLoaded(strings.Join(names, locales.ComposerCommandListSeparator()))
	app.toast(feedback.ToastSuccess, locales.ComposerCommandSkillsLoadedCount(len(skills)), "")
}

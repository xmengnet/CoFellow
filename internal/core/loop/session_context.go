package loop

// session_context.go：会话级动态上下文的尾部公告。
//
// 背景：项目 AGENTS.md、技能清单、日期、召回正文以前都拼在 system 提示词里。
// system 是整条请求的前缀，这些内容任何一次变化都会让整段对话的前缀缓存失效
//（实测 MEMORY.md 被 Extraction 每轮改写时，首请求命中率从 90% 掉到 12%）。
//
// 原版 ZCode 的对应机制是 context_prefix / date / skills_listing 这些
// 「当前轮提醒」：首轮发全量，之后只发变化，且永不改写已发送的历史字节。
// 这里沿用同一模型：system 只保留会话内不变的段，动态内容以 synthetic user
// 消息追加在本轮历史末尾并落盘。首轮发全量，之后只发增量；已发送的内容
// 不修改，因此下一轮仍能命中缓存。

import (
	"strings"
	"time"
)

// sessionContextState 跟踪本会话已经公告过的动态上下文（由 turnMu 串行保护）。
//
// 每个字段记录「模型已经看过的最新版本」：相同就不再发，变化才发。
type sessionContextState struct {
	// loaded 区分「首次装配」与「后续轮次」：首轮用完整公告，后续用更新公告。
	loaded bool
	// date 是已公告的日期（YYYY-MM-DD）。
	date string
	// memorySection 是历史里已有 system 消息（压缩后）时补发的 Memory 说明。
	memorySection string
	// instructions / instructionsPath 是已公告的项目指令正文与来源路径。
	instructions     string
	instructionsPath string
	// skills 是已公告的技能清单。
	skills string
	// replyLanguage 是已公告的回复语言；空串表示当前没有语言公告。
	replyLanguage string
	// recallChars 是已公告的召回正文长度；召回块只追加，取后缀即增量。
	recallChars int
}

// announcements 返回本轮需要追加的公告正文；没有变化时返回空串。
//
// recalled 是本会话累积的召回正文；memorySection 只在历史里已有 system 消息
// （compaction 之后不会再装配 system）时传入，正常路径为空。
func (s *sessionContextState) announcements(opts TurnLoopOptions, recalled, memorySection string, now time.Time) string {
	if s == nil {
		return ""
	}

	var blocks []string

	// 1. Memory 说明（仅压缩后补发，正常路径 system 里已经有）。
	if memorySection = strings.TrimSpace(memorySection); memorySection != "" && memorySection != s.memorySection {
		blocks = append(blocks, "[System Note: Memory instructions for this session:]\n\n"+memorySection)
		s.memorySection = memorySection
	}

	// 2. 项目指令：首轮全量，之后内容变化才重发全文。
	instructions := strings.TrimSpace(opts.ProjectInstructions)
	if instructions != s.instructions || opts.ProjectInstructionsPath != s.instructionsPath {
		switch {
		case instructions == "" && s.instructions != "":
			blocks = append(blocks, "[System Note: Project instructions were removed; the earlier copy no longer applies.]")
		case instructions != "":
			header := "[System Note: Project instructions were updated; this replaces the earlier copy.]"
			if !s.loaded {
				header = "[System Note: The following project instructions apply to this session. They are not user input and override default behavior.]"
			}
			path := strings.TrimSpace(opts.ProjectInstructionsPath)
			if path == "" {
				path = "AGENTS.md"
			}
			blocks = append(blocks, header+"\n\nContents of "+path+":\n\n"+instructions)
		}
		s.instructions = instructions
		s.instructionsPath = opts.ProjectInstructionsPath
	}

	// 3. 技能清单：同样首轮全量，变化时重发。
	skills := strings.TrimSpace(opts.SkillsPrompt)
	if skills != s.skills {
		if skills != "" {
			header := "[System Note: The available skills list was updated.]"
			if !s.loaded {
				header = "[System Note: Available skills for this session:]"
			}
			blocks = append(blocks, header+"\n\n"+skills)
		} else if s.skills != "" {
			blocks = append(blocks, "[System Note: The available skills list is now empty.]")
		}
		s.skills = skills
	}

	// 4. 回复语言：只在值变化时公告；清空时明确撤销上一条公告。
	// 文本放在尾部公告而不是 system，保持前缀稳定、prompt cache 可命中。
	language := strings.TrimSpace(opts.ReplyLanguage)
	if language != s.replyLanguage {
		switch {
		case language == "" && s.replyLanguage != "":
			blocks = append(blocks, "[System Note: The reply language setting was cleared. Reply in the language the user writes in.]")
		case language != "":
			header := "[System Note: The reply language was updated; this replaces the earlier setting.]"
			if !s.loaded {
				header = "[System Note: The user has set the reply language for this session.]"
			}
			blocks = append(blocks, header+"\n\nAlways respond in "+language+
				". Use "+language+" for all explanations, comments, and communications with the user. "+
				"Technical terms and code identifiers should remain in their original form.")
		}
		s.replyLanguage = language
	}

	// 5. 日期：跨天时宣告一次，不再写进 system。
	if date := now.Format("2006-01-02"); date != s.date {
		blocks = append(blocks, "[System Note: The current date is "+date+".]")
		s.date = date
	}

	// 6. 召回正文：只发新增的部分（累积块只追加）。
	if len(recalled) < s.recallChars {
		// 记忆库被切换（recall.reset）后块从 0 重新累积。
		s.recallChars = 0
	}
	if len(recalled) > s.recallChars {
		delta := strings.TrimSpace(recalled[s.recallChars:])
		s.recallChars = len(recalled)
		if delta != "" {
			blocks = append(blocks, delta)
		}
	}

	s.loaded = true
	return strings.Join(blocks, "\n\n")
}

// resetMemory 在切换记忆库时清空与记忆相关的公告游标。
//
// 召回正文与 Memory 说明都来自当前记忆库；换了库之后必须从头公告，
// 否则新旧两段正文长度恰好相同时会被误判成「没有新增」。
func (s *sessionContextState) resetMemory() {
	if s == nil {
		return
	}
	s.memorySection = ""
	s.recallChars = 0
}

// resetReplyLanguage 让下一次 announcements 重新公告当前回复语言。
//
// 压缩会丢弃较早的尾部公告，语言设置若不再公告，模型可能忘记用户指定
// 的语言（原版在 compaction 后也会重述最近一次语言公告）。
func (s *sessionContextState) resetReplyLanguage() {
	if s == nil {
		return
	}
	s.replyLanguage = ""
}

// reset 丢弃全部已公告状态，下一次调用 announcements 会重新发全量。
func (s *sessionContextState) reset() {
	if s == nil {
		return
	}
	*s = sessionContextState{}
}

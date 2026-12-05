package loop

// session_context_test.go：动态上下文尾部公告的行为契约。
//
// 覆盖三条用户可观测的语义：
//  1. 项目指令/技能/日期不进 system，首轮以尾部公告全量下发；
//  2. 内容变化时只追加更新公告，system 提示词逐字不变（前缀缓存可命中）；
//  3. 没有任何变化时不产生新公告。

import (
	"context"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// TestSessionContextAnnouncements 覆盖首轮全量、无变化不发、变化发增量。
func TestSessionContextAnnouncements(t *testing.T) {
	var st sessionContextState
	opts := TurnLoopOptions{
		ProjectInstructions:     "rules v1",
		ProjectInstructionsPath: "/repo/AGENTS.md",
		SkillsPrompt:            "- skill: alpha",
	}
	day1 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)

	got := st.announcements(opts, "recall one", "", day1)
	for _, want := range []string{
		"project instructions",
		"rules v1",
		"/repo/AGENTS.md",
		"Available skills",
		"- skill: alpha",
		"2026-11-30",
		"recall one",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("first announcement missing %q:\n%s", want, got)
		}
	}

	// 什么都没变：不发任何公告。
	if again := st.announcements(opts, "recall one", "", day1); again != "" {
		t.Fatalf("unchanged context must not announce again, got %q", again)
	}

	// 跨天 + 新增召回：只发日期和召回增量，不重复旧内容。
	day2 := day1.Add(24 * time.Hour)
	got = st.announcements(opts, "recall one\n\nrecall two", "", day2)
	if !strings.Contains(got, "2026-12-01") {
		t.Fatalf("date change missing: %s", got)
	}
	if !strings.Contains(got, "recall two") {
		t.Fatalf("recall delta missing: %s", got)
	}
	if strings.Contains(got, "recall one") {
		t.Fatalf("already announced recall must not repeat: %s", got)
	}

	// 指令与技能变化：重发新的全文，并标注是更新。
	next := opts
	next.ProjectInstructions = "rules v2"
	next.SkillsPrompt = ""
	got = st.announcements(next, "recall one\n\nrecall two", "", day2)
	if !strings.Contains(got, "were updated") || !strings.Contains(got, "rules v2") {
		t.Fatalf("instruction update missing: %s", got)
	}
	if !strings.Contains(got, "skills list is now empty") {
		t.Fatalf("skills removal missing: %s", got)
	}
}

// TestSessionContextResetMemory 换记忆库后召回正文必须从头公告。
func TestSessionContextResetMemory(t *testing.T) {
	var st sessionContextState
	opts := TurnLoopOptions{}
	day := time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	if got := st.announcements(opts, "project a body", "", day); !strings.Contains(got, "project a body") {
		t.Fatalf("first recall missing: %s", got)
	}

	// 新记忆库的正文长度与旧的恰好相同：没有显式重置就会被误判成没变化。
	st.resetMemory()
	got := st.announcements(opts, "project b body", "", day)
	if !strings.Contains(got, "project b body") {
		t.Fatalf("recall after memory switch missing: %s", got)
	}
}

// TestTurnLoop_DynamicContextAnnouncedAtTail system 不承载动态上下文。
func TestTurnLoop_DynamicContextAnnouncedAtTail(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:                1,
		SystemPrompt:            "You are CoFellow.",
		ProjectInstructions:     "rules v1",
		ProjectInstructionsPath: "/repo/AGENTS.md",
		SkillsPrompt:            "- skill: alpha",
	})

	history, err := l.ExecuteTurn(context.Background(), "question one", nil)
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	sys := systemPromptOf(history)
	for _, forbidden := range []string{"rules v1", "- skill: alpha", "Current Date"} {
		if strings.Contains(sys, forbidden) {
			t.Fatalf("system prompt must not carry dynamic context %q:\n%s", forbidden, sys)
		}
	}
	first := historyText(history)
	for _, want := range []string{"rules v1", "- skill: alpha", "The current date is"} {
		if !strings.Contains(first, want) {
			t.Fatalf("turn 1 announcement missing %q:\n%s", want, first)
		}
	}

	// 第二轮：指令与技能更新。system 必须逐字不变，变化只出现在尾部公告里。
	l.UpdateOptions(func(o *TurnLoopOptions) {
		o.ProjectInstructions = "rules v2"
		o.SkillsPrompt = "- skill: beta"
	})
	history, err = l.ExecuteTurn(context.Background(), "question two", history[1:])
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if second := systemPromptOf(history); second != sys {
		t.Fatalf("system prompt changed after instruction/skills update\n turn1:\n%s\n turn2:\n%s", sys, second)
	}
	all := historyText(history)
	if !strings.Contains(all, "were updated") || !strings.Contains(all, "rules v2") || !strings.Contains(all, "- skill: beta") {
		t.Fatalf("updated context missing from announcements:\n%s", all)
	}
}

// TestTurnLoop_NoAnnouncementWithoutChange 没有变化时不追加公告。
func TestTurnLoop_NoAnnouncementWithoutChange(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:            1,
		SystemPrompt:        "You are CoFellow.",
		ProjectInstructions: "rules v1",
		SkillsPrompt:        "- skill: alpha",
	})

	history, err := l.ExecuteTurn(context.Background(), "question one", nil)
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	history, err = l.ExecuteTurn(context.Background(), "question two", history[1:])
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}

	var announcements int
	for _, m := range history {
		if m.Role == types.RoleUser && m.Synthetic {
			announcements++
		}
	}
	if announcements != 1 {
		t.Fatalf("expected exactly one context announcement, got %d", announcements)
	}
}

// TestSessionContextReplyLanguage 回复语言只在变化时公告；清空要撤销，压缩后要重述。
func TestSessionContextReplyLanguage(t *testing.T) {
	var st sessionContextState
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)

	opts := TurnLoopOptions{ReplyLanguage: "简体中文"}
	got := st.announcements(opts, "", "", day)
	for _, want := range []string{"reply language", "Always respond in 简体中文", "Technical terms"} {
		if !strings.Contains(got, want) {
			t.Fatalf("first announcement missing %q:\n%s", want, got)
		}
	}
	if again := st.announcements(opts, "", "", day); again != "" {
		t.Fatalf("unchanged language must not be re-announced, got:\n%s", again)
	}

	opts.ReplyLanguage = "English"
	got = st.announcements(opts, "", "", day)
	if !strings.Contains(got, "Always respond in English") {
		t.Fatalf("language change missing from announcement:\n%s", got)
	}

	opts.ReplyLanguage = ""
	got = st.announcements(opts, "", "", day)
	if !strings.Contains(got, "reply language setting was cleared") {
		t.Fatalf("clearing language must produce a removal announcement:\n%s", got)
	}

	// 模拟压缩：游标清零后，即使值没变也要重述一次。
	opts.ReplyLanguage = "日本語"
	if got := st.announcements(opts, "", "", day); !strings.Contains(got, "Always respond in 日本語") {
		t.Fatalf("re-set language missing:\n%s", got)
	}
	st.resetReplyLanguage()
	got = st.announcements(opts, "", "", day)
	if !strings.Contains(got, "Always respond in 日本語") {
		t.Fatalf("compaction must re-announce the language:\n%s", got)
	}
}

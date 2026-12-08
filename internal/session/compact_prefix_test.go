package session

// compact_prefix_test.go：压缩后的模型投影必须保留 transcript 的 system 前缀。
//
// 为什么这是必须的：TurnLoop 只在 history[0] 不是 system 时才装配系统提示词
//（loop.ExecuteTurn 的 hasSystem 判定）。压缩后的投影第一位是摘要；
// 若重建时只输出「摘要 + 保留段」，基础提示词、AGENTS.md、Memory 说明与
// MEMORY.md 索引、技能清单就从模型上下文里永久消失——而且不会自愈：
// history[0] 已是摘要，hasSystem 恒为真，系统提示词再也不会被装配。
//
// 原版 ZCode 的对应语义：context prefix（system + <system-reminder> user）
// 恒留在投影最前面，只有正文进入摘要（compact/manual.ts getMessagesToSummarize、
// runtime/helpers/compact-selection.ts splitRuntimeEntriesForCompactSelection）。

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

func compactedSession(t *testing.T, messages []types.ModelMessage, boundary *types.CompactBoundary) *Session {
	t.Helper()
	sess := &Session{ID: "s1", Messages: messages, CompactBoundary: boundary}
	RebuildActiveContext(sess)
	return sess
}

func TestRebuildActiveContextKeepsSystemPrefix(t *testing.T) {
	messages := []types.ModelMessage{
		{ID: "m0", Role: types.RoleSystem, Content: types.NewTextContent("BASE SYSTEM PROMPT")},
		{ID: "m1", Role: types.RoleUser, Content: types.NewTextContent("q0")},
		{ID: "m2", Role: types.RoleAssistant, Content: types.NewTextContent("a0")},
		{ID: "m3", Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
		{ID: "m4", Role: types.RoleUser, Content: types.NewTextContent("q1")},
	}
	sess := compactedSession(t, messages, &types.CompactBoundary{
		ID: "b1", Summary: "SUMMARY", Trigger: "auto",
		CoverFromID: "m1", CoverToID: "m3", PreservedFromID: "m4",
	})

	if len(sess.ActiveContext) < 3 {
		t.Fatalf("projection too short: %+v", sess.ActiveContext)
	}
	if sess.ActiveContext[0].Role != types.RoleSystem ||
		!strings.Contains(sess.ActiveContext[0].Content.Text, "BASE SYSTEM PROMPT") {
		t.Fatalf("system prefix lost from projection: %+v", sess.ActiveContext[0])
	}
	if !strings.Contains(sess.ActiveContext[1].Content.Text, "SUMMARY") {
		t.Fatalf("summary must follow the prefix: %+v", sess.ActiveContext[1])
	}
	if sess.ActiveContext[2].Content.Text != "q1" {
		t.Fatalf("preserved tail missing: %+v", sess.ActiveContext[2:])
	}
}

// 有多条 system（主提示词之外还有宿主覆盖层）时，全部按原顺序保留。
func TestRebuildActiveContextKeepsAllSystemMessages(t *testing.T) {
	messages := []types.ModelMessage{
		{ID: "m0", Role: types.RoleSystem, Content: types.NewTextContent("BASE")},
		{ID: "m1", Role: types.RoleSystem, Content: types.NewTextContent("OVERLAY")},
		{ID: "m2", Role: types.RoleUser, Content: types.NewTextContent("q0")},
		{ID: "m3", Role: types.RoleAssistant, Content: types.NewTextContent("a0")},
		{ID: "m4", Role: types.RoleUser, Content: types.NewTextContent("q1")},
	}
	sess := compactedSession(t, messages, &types.CompactBoundary{
		ID: "b1", Summary: "SUMMARY", Trigger: "auto",
		CoverFromID: "m2", CoverToID: "m3", PreservedFromID: "m4",
	})
	if len(sess.ActiveContext) != 4 {
		t.Fatalf("projection len = %d, want 4: %+v", len(sess.ActiveContext), sess.ActiveContext)
	}
	if sess.ActiveContext[0].Content.Text != "BASE" || sess.ActiveContext[1].Content.Text != "OVERLAY" {
		t.Fatalf("system messages not preserved in order: %+v", sess.ActiveContext[:2])
	}
	if !strings.Contains(sess.ActiveContext[2].Content.Text, "SUMMARY") {
		t.Fatalf("summary must follow all system messages: %+v", sess.ActiveContext[2])
	}
}

// 覆盖区间跨过 system 时也不能把前缀吞掉：前缀属于保留上下文，
// 不是「已被摘要取代」的历史。
func TestRebuildActiveContextPrefixOutlivesCoverRange(t *testing.T) {
	messages := []types.ModelMessage{
		{ID: "m0", Role: types.RoleSystem, Content: types.NewTextContent("BASE")},
		{ID: "m1", Role: types.RoleUser, Content: types.NewTextContent("q0")},
		{ID: "m2", Role: types.RoleAssistant, Content: types.NewTextContent("a0")},
		{ID: "m3", Role: types.RoleUser, Content: types.NewTextContent("q1")},
	}
	sess := compactedSession(t, messages, &types.CompactBoundary{
		ID: "b1", Summary: "SUMMARY", Trigger: "manual",
		CoverFromID: "m0", CoverToID: "m2", PreservedFromID: "m3",
	})
	if len(sess.ActiveContext) == 0 || sess.ActiveContext[0].Content.Text != "BASE" {
		t.Fatalf("prefix must survive even when cover range starts at m0: %+v", sess.ActiveContext)
	}
}

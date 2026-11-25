package ui

import (
	"strings"
	"testing"

	"zcode-go/internal/core/types"
	sessionstore "zcode-go/internal/session"
)

// 用户报障：上下文容量面板只剩「消息 100%」，各来源比例丢失。
// 根因：LastBreakdown 只存在 ChatApp 内存，切会话时被重算成「全部归入消息」。
// 这里验证「落盘 → 切走 → 切回」的往返能恢复完整分类。
func TestBreakdownSurvivesSessionSwitch(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "breakdown")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("You are CoFellow.")},
		{Role: types.RoleUser, Content: types.NewTextContent("你好")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("你好，有什么可以帮你")},
	}
	// 模拟一轮真实请求的分类结果。
	sess.LastBreakdown = &types.ContextBreakdown{
		Messages:     8000,
		SystemPrompt: 1200,
		Skills:       400,
		SystemTools:  3000,
		MCPTools:     0,
		Other:        400,
		Total:        13000,
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	// 再建一个会话，用于「切走」。
	other, err := store.CreateSession(".", "other")
	if err != nil {
		t.Fatalf("CreateSession other: %v", err)
	}

	app.SelectSession(other.ID) // 先切到别的会话
	app.SelectSession(sess.ID)  // 再切回来

	b := app.LastBreakdown
	t.Logf("after round trip: %+v (Sum=%d Total=%d)", b, b.Sum(), b.Total)
	if b.SystemPrompt == 0 || b.SystemTools == 0 || b.Skills == 0 {
		t.Errorf("切回会话后分类丢失，只剩 %+v", b)
	}
	if b.Messages != 8000 || b.SystemPrompt != 1200 || b.SystemTools != 3000 {
		t.Errorf("落盘的分类数值没有被恢复: %+v", b)
	}
}

// 旧会话（没有落盘分类）仍应退化到字符估算，而不是显示空白。
func TestBreakdownFallsBackForLegacySession(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "legacy")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello world")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	app.SelectSession(sess.ID)
	b := app.LastBreakdown
	t.Logf("legacy fallback: %+v", b)
	if b.Sum() == 0 {
		t.Errorf("旧会话应退化到字符估算，而不是空白: %+v", b)
	}
}

// 压缩后的会话必须用模型可见投影估算，而不是完整 transcript。
func TestContextEstimateFollowsActiveProjection(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "compacted")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	long := strings.Repeat("this is old history that was compacted away\n", 2000)
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{Role: types.RoleUser, Content: types.NewTextContent(long)},
		{Role: types.RoleAssistant, Content: types.NewTextContent("old answer")},
		{Role: types.RoleUser, Content: types.NewTextContent("latest")},
	}
	sess.CompactBoundary = &types.CompactBoundary{
		Summary:         "summary",
		CoverFromID:     sess.Messages[1].ID,
		CoverToID:       sess.Messages[2].ID,
		PreservedFromID: sess.Messages[3].ID,
	}
	sessionstore.RebuildActiveContext(sess)
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	app.SelectSession(sess.ID)
	full := estimateContextTokens(sess.Messages)
	projected := estimateContextTokens(sess.ActiveContext)
	if projected >= full {
		t.Fatalf("test fixture should compact: projected=%d full=%d", projected, full)
	}
	if app.LastPromptTokens >= full {
		t.Fatalf("context estimate used transcript, want projection: got %d full=%d", app.LastPromptTokens, full)
	}
}

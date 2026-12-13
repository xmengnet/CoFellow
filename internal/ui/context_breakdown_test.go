package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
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
	// 模拟一轮真实请求的分类结果（各类之和等于真实 Total，读取时不会被等比缩放）。
	sess.LastBreakdown = &types.ContextBreakdown{
		Messages:        8000,
		SystemPrompt:    1200,
		Skills:          400,
		SystemTools:     3000,
		MCPTools:        0,
		MetaUserContext: 400,
		Total:           13000,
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

// TestContextUsagePanelRenderDoesNotMutateBreakdown 守卫「View 无副作用」。
//
// 旧会话的分类之和可能超过真实 Total，展示前必须归一；但归一结果只能在本帧
// 局部持有。旧实现把 Normalize() 写回 app.LastBreakdown，于是渲染线程会与
// 后台收尾协程（onSubmissionFinished）并发写同一字段（-race 实测），
// 也会把展示口径污染成下一次请求的事实来源。
func TestContextUsagePanelRenderDoesNotMutateBreakdown(t *testing.T) {
	app := newQueuePanelTestApp(t)
	// 分类之和 30000 > Total 12000：触发 Normalize 的等比缩放分支。
	app.LastBreakdown = loop.ContextBreakdown{
		Messages:     20000,
		SystemPrompt: 4000,
		SystemTools:  4000,
		Skills:       2000,
		Total:        12000,
	}
	app.CurrentContextWindow = 200000
	before := app.LastBreakdown

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	app.ContextMenuOpen = true // 展开弹层，让分段条与分类行也参与渲染
	tt.Frame()
	tt.Frame()

	if !tt.HasText("上下文容量") {
		t.Fatalf("上下文容量面板未渲染，守卫失去意义; texts=%v", tt.Texts())
	}
	if app.LastBreakdown != before {
		t.Fatalf("渲染上下文容量面板改写了应用状态: before=%+v after=%+v", before, app.LastBreakdown)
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

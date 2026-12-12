package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// TestSubagentDetailRendersConversationNotFallback 是「子智能体详情退化成
// 摘要块」的渲染层回归：只要有可渲染的子会话消息（哪怕子代理仍在运行），
// 主路径就必须是只读对话，不能再画「实例 ID / 任务 / 最近工具」兜底块，
// 也不画「第 N 步」摘要头（对齐原版 SubagentSessionSidePane）。
func TestSubagentDetailRendersConversationNotFallback(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ActiveTab = 0
	app.SidebarOpen = false

	data := &SubagentTabData{
		AgentID:      "agent_conv",
		SubagentType: "explore",
		Description:  "深挖团队功能",
		Status:       "Running",
		Steps:        17,
		RecentTools:  []string{"bash"},
		Prompt:       "只读调研团队能力",
		Streaming:    true,
	}
	data.Messages = hydrateMessages([]types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("spec")},
		{Role: types.RoleUser, Content: types.NewTextContent("只读调研团队能力")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("SUBAGENT-REPLY 已经查完了。")},
	}, hydrateOptions{})
	app.OpenSidePaneTab(&SidePaneTab{
		ID: "subagent:agent_conv", Kind: SidePaneTabSubagent, Title: "深挖团队功能", Data: data,
	})

	tt := ui.NewTesterWith(app.View, 900, 760, ui.TesterOptions{Dark: true})
	tt.Frame()

	if tt.HasText("实例 ID") {
		t.Fatal("conversation detail must not render the fallback summary block")
	}
	if tt.HasText("第 17 步") {
		t.Fatal("conversation detail must not render the steps header (original has none)")
	}
	if !tt.HasText("SUBAGENT-REPLY") {
		t.Fatalf("conversation detail did not render the subagent reply; texts=%v", tt.Texts())
	}
}

// TestEnsureActiveSubagentAssist 锁定「运行中打开详情、错过 turn.started 后
// 增量该写到哪」的规则：续写当前 assistant、或在新一轮开新行，绝不丢增量。
func TestEnsureActiveSubagentAssist(t *testing.T) {
	t.Run("continue running assistant", func(t *testing.T) {
		data := &SubagentTabData{Streaming: true}
		data.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleAssistant, Done: true}}
		got := ensureActiveSubagentAssist(data)
		if got == nil || got.ID != 1 || got.Done {
			t.Fatalf("want the trailing running assistant flipped to not-done, got %+v", got)
		}
	})
	t.Run("new turn after user", func(t *testing.T) {
		data := &SubagentTabData{Streaming: true}
		data.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleUser}}
		got := ensureActiveSubagentAssist(data)
		if got == nil || got.Role != types.RoleAssistant || len(data.Messages) != 2 {
			t.Fatalf("want a fresh assistant row after the user message, got %+v rows=%d", got, len(data.Messages))
		}
	})
	t.Run("finished not streaming", func(t *testing.T) {
		data := &SubagentTabData{Streaming: false}
		data.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleAssistant, Done: true}}
		if got := ensureActiveSubagentAssist(data); got != nil {
			t.Fatalf("done turn must not be reopened, got %+v", got)
		}
	})
}

// TestSubagentTabRefreshesOnTurnFinished 验证终态事件会用落盘的全量 transcript
// 重建 tab：运行中打开的快照之后产生的正文，在结束时要补齐（而不是停在快照）。
func TestSubagentTabRefreshesOnTurnFinished(t *testing.T) {
	app, store, parent := newSubagentLookupApp(t)
	child := seedSubagentSession(t, store, parent, "agent_fin", "call_fin")

	data := &SubagentTabData{ChildSessionID: child.ID}
	data.Messages = hydrateMessages([]types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("调研一下")},
	}, hydrateOptions{})
	app.OpenSidePaneTab(&SidePaneTab{ID: "subagent:agent_fin", Kind: SidePaneTabSubagent, Data: data})

	app.applySubagentSessionEvent(app.SidePaneTabs[0], types.TurnEvent{Kind: types.EventTurnFinished})

	if !messageTextContains(data.Messages, "已经查完了。") {
		t.Fatalf("turn.finished must refresh from the persisted transcript; got %d messages", len(data.Messages))
	}
}

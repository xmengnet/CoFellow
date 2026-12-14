package ui

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件锁定「运行中的子智能体详情从第一帧就是展开态」。
//
// 背景：子会话落盘只写稳定前缀（未闭合的工具调用一律不写），hydrateMessages
// 会把正在跑的末尾轮算成 Done。旧实现第一帧画成收起的「已工作 不到 1 秒」，
// 等下一个流式增量才被 ensureActiveSubagentAssist 翻回「工作中」并强制展开，
// 用户看到的就是「先折叠、过一会儿自己展开」。原版（ConversationTurnGroup:
// open = turnRunning || …）没有这个跳变。

// runningTailHistory 是一段「工具调用全部闭合、但子智能体仍在跑」的快照。
// 真实落盘就长这样（见 subagent/persist.go 的稳定前缀裁剪）。
func runningTailHistory(start time.Time) []types.ModelMessage {
	call := types.ModelToolCall{ID: "call_1", Name: "bash", Input: json.RawMessage(`{"command":"go test ./pkg/mermaid/"}`)}
	return []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("spec")},
		// 记录器建会话时没写 CreatedAt：起点只能退到第一条带时间的消息。
		{Role: types.RoleUser, Content: types.NewTextContent("跑通 mermaid 测试")},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{call}, CreatedAt: start},
		{Role: types.RoleTool, ToolCallID: call.ID, Content: types.NewTextContent("ok"), CreatedAt: start.Add(2 * time.Second)},
	}
}

func newSubagentTabDataForHydrate() *SubagentTabData {
	app := NewChatApp(nil, nil, nil, nil)
	data := &SubagentTabData{AgentID: "agent_tail"}
	app.hydrateSubagentTab(data, runningTailHistory(time.Now().Add(-90*time.Second)))
	return data
}

// TestHydrateSubagentTabMarksRunningTail 锁定：运行态先于水合确定时，末尾轮
// 必须被标回未完成，且工时改用 transcript 起点推算的实时计时。
func TestHydrateSubagentTabMarksRunningTail(t *testing.T) {
	start := time.Now().Add(-90 * time.Second)
	app := NewChatApp(nil, nil, nil, nil)
	data := &SubagentTabData{AgentID: "agent_tail", Streaming: true}
	app.hydrateSubagentTab(data, runningTailHistory(start))

	tail := data.Messages[len(data.Messages)-1]
	if tail.Role != types.RoleAssistant {
		t.Fatalf("want trailing assistant row, got %s", tail.Role)
	}
	if tail.Done {
		t.Fatal("running tail must be hydrated as not-done (otherwise the fold opens only after the next delta)")
	}
	if tail.TurnDurationMs != 0 {
		t.Fatalf("hydrated running tail must not keep a single-step duration, got %v", tail.TurnDurationMs)
	}
	if !tail.TurnStartedAt.Equal(start) {
		t.Fatalf("turn start must come from the transcript, want %v got %v", start, tail.TurnStartedAt)
	}
}

// TestHydrateSubagentTabKeepsFinishedTailClosed 锁定：子智能体已结束时，
// 末尾轮必须保持完成态，详情页照常收成「已工作 N 秒」。
func TestHydrateSubagentTabKeepsFinishedTailClosed(t *testing.T) {
	data := newSubagentTabDataForHydrate()
	tail := data.Messages[len(data.Messages)-1]
	if !tail.Done {
		t.Fatal("a finished subagent must not be hydrated as running")
	}
}

// TestHydrateSubagentTabDoesNotReopenAfterSteer 锁定：最后一条消息是用户
// 插话（新一轮还没起跑）时，末尾那条已完成的轮次不能被误翻成运行中。
func TestHydrateSubagentTabDoesNotReopenAfterSteer(t *testing.T) {
	start := time.Now().Add(-3 * time.Minute)
	history := append(runningTailHistory(start),
		types.ModelMessage{Role: types.RoleUser, Content: types.NewTextContent("顺便跑一下 go vet"), CreatedAt: time.Now()},
	)
	app := NewChatApp(nil, nil, nil, nil)
	data := &SubagentTabData{AgentID: "agent_tail", Streaming: true}
	app.hydrateSubagentTab(data, history)

	for _, m := range data.Messages {
		if m.Role == types.RoleAssistant && !m.Done {
			t.Fatalf("completed turn must stay folded while the steer has not produced an assistant row: %+v", m)
		}
	}
}

// TestOpenRunningSubagentTabStartsExpandedAndCollapsesOnFinish 走真实入口：
// 打开运行中的详情时末尾轮已经是运行态（第一帧就显示「工作中」），
// turn.finished 到达后重新水合回落为已完成（收成「已工作」）。
func TestOpenRunningSubagentTabStartsExpandedAndCollapsesOnFinish(t *testing.T) {
	app, store, parent := newSubagentLookupApp(t)
	seedSubagentSession(t, store, parent, "agent_run", "call_run")

	tool := &ToolDisplayItem{
		ToolCallID: "call_run",
		ToolName:   "Agent",
		State:      types.ToolStateRunning,
		Input:      `{"description":"查一下布局","subagent_type":"explore"}`,
		Subagent:   &SubagentProgress{AgentID: "agent_run", Status: "running", Description: "查一下布局"},
	}
	app.OpenSubagentTab(tool)
	if len(app.SidePaneTabs) != 1 {
		t.Fatalf("want one subagent tab, got %d", len(app.SidePaneTabs))
	}
	tab := app.SidePaneTabs[0]
	data, _ := tab.Data.(*SubagentTabData)
	if data == nil || !data.Streaming {
		t.Fatalf("running subagent tab must be streaming from the first frame: %+v", data)
	}
	tail := data.Messages[len(data.Messages)-1]
	if tail.Done {
		t.Fatal("opened running tab must not hydrate the trailing turn as finished")
	}

	app.applySubagentSessionEvent(tab, types.TurnEvent{Kind: types.EventTurnFinished})
	if data.Streaming {
		t.Fatal("turn.finished must stop the live state")
	}
	tail = data.Messages[len(data.Messages)-1]
	if !tail.Done {
		t.Fatal("after turn.finished the trailing turn must fall back to the finished fold")
	}
}

// TestHydrateMessagesDerivesTurnDuration 锁定：历史不落盘 DurationMs 时，
// 「已工作 N」不能退化成「不到 1 秒」——用消息时间两端推导本轮工时。
func TestHydrateMessagesDerivesTurnDuration(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	call := types.ModelToolCall{ID: "call_1", Name: "bash", Input: json.RawMessage(`{}`)}
	msgs := hydrateMessages([]types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("跑一下"), CreatedAt: t0},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{call}, CreatedAt: t0.Add(5 * time.Second)},
		{Role: types.RoleTool, ToolCallID: call.ID, Content: types.NewTextContent("ok"), CreatedAt: t0.Add(40 * time.Second)},
	}, hydrateOptions{})

	assist := msgs[len(msgs)-1]
	if assist.Role != types.RoleAssistant {
		t.Fatalf("want assistant turn, got %s", assist.Role)
	}
	if got, want := assist.TurnDurationMs, 40*time.Second; got != want {
		t.Fatalf("derived turn duration = %v, want %v", got, want)
	}
}

// TestSubagentPaneRendersRunningTurnExpanded 是用户视角的回归：打开运行中的
// 子智能体详情，第一帧必须是「工作中」（过程展开），不能出现收起的「已工作」。
func TestSubagentPaneRendersRunningTurnExpanded(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ActiveTab = 0
	app.SidebarOpen = false

	start := time.Now().Add(-90 * time.Second)
	data := &SubagentTabData{
		AgentID:      "agent_live",
		SubagentType: "general-purpose",
		Description:  "跑通 mermaid 测试",
		Status:       "Running",
		Streaming:    true,
	}
	app.hydrateSubagentTab(data, runningTailHistory(start))
	app.OpenSidePaneTab(&SidePaneTab{
		ID: "subagent:agent_live", Kind: SidePaneTabSubagent, Title: "跑通 mermaid 测试", Data: data,
	})

	tt := ui.NewTesterWith(app.View, 900, 760, ui.TesterOptions{Dark: true})
	tt.Frame()

	if tt.HasText("已工作 不到 1 秒") {
		t.Fatalf("running subagent detail must not start folded as finished; texts=%v", tt.Texts())
	}
	if !tt.HasText("工作中") {
		t.Fatalf("running subagent detail must render the live working label; texts=%v", tt.Texts())
	}
}

// TestSubagentTabStopsStreamingOnManagerFinished 锁定运行态收口不依赖
// 子会话的 turn.finished：打开页签时卡片进度可能还没吃到 Finished（事件闭包
// 排在点击之后），只等 turn.finished 会让页签永久停在「工作中」。
func TestSubagentTabStopsStreamingOnManagerFinished(t *testing.T) {
	app, store, parent := newSubagentLookupApp(t)
	seedSubagentSession(t, store, parent, "agent_mgr", "call_mgr")

	// 父会话里必须有这张 Agent 卡：applySubagentEvent 按 ParentCallID 定位到卡
	// 才继续同步侧栏 tab（找不到卡会整体早退）。
	card := &ChatMessageItem{ID: 1, Role: types.RoleAssistant, Done: true}
	upsertToolStart(card, "call_mgr", "Agent", `{"description":"查一下","subagent_type":"explore"}`)
	rebuildDerived(card)
	if len(card.Tools) != 1 {
		t.Fatalf("precondition: want one Agent tool row, got %d", len(card.Tools))
	}
	card.Tools[0].State = types.ToolStateCompleted
	app.Messages = []*ChatMessageItem{card}

	start := time.Now().Add(-2 * time.Minute)
	data := &SubagentTabData{AgentID: "agent_mgr", Status: "Running", Streaming: true}
	app.hydrateSubagentTab(data, []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("查一下"), CreatedAt: start},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{
			{ID: "c1", Name: "Read", Input: []byte(`{}`)},
		}, CreatedAt: start.Add(time.Second)},
		{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok"), CreatedAt: start.Add(2 * time.Second)},
	})
	app.OpenSidePaneTab(&SidePaneTab{
		ID: sidePaneSubagentTabID("agent_mgr"), Kind: SidePaneTabSubagent, Data: data,
	})
	if tail := data.Messages[len(data.Messages)-1]; tail.Done {
		t.Fatal("precondition: running tail must be live after hydrate")
	}

	app.ApplySubagentEvent(subagent.SubagentEvent{
		Kind:         subagent.EventFinished,
		AgentID:      "agent_mgr",
		ParentCallID: "call_mgr",
		Status:       subagent.StatusCompleted,
		Output:       "done",
	})

	if data.Streaming {
		t.Fatal("manager finished must stop the tab's live state even without turn.finished")
	}
	tail := data.Messages[len(data.Messages)-1]
	if !tail.Done {
		t.Fatal("manager finished must close the live assistant row")
	}
	if tail.TurnDurationMs <= 0 {
		t.Fatalf("finished turn must freeze its duration, got %v", tail.TurnDurationMs)
	}
}

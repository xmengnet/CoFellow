package ui

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/core/types"
)

// TestBuildTraceCallsFromSession 验证调用轨迹能从会话历史还原：
// 两次模型调用、首条输入含 system+user、第二条输入是工具结果，
// 输出分别带思考/正文/工具调用，并带上逐步用量。
func TestBuildTraceCallsFromSession(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "调用轨迹测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	base := time.Date(2026, 11, 29, 15, 16, 0, 0, time.Local)
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("系统提示词"), CreatedAt: base},
		{Role: types.RoleUser, Content: types.NewTextContent("看看这个文件"), CreatedAt: base.Add(time.Second)},
		{
			Role: types.RoleAssistant, Reasoning: "先读文件",
			Content:   types.NewTextContent("我读一下"),
			CreatedAt: base.Add(3 * time.Second),
			ToolCalls: []types.ModelToolCall{{
				ID: "call_read_01", Name: "Read", Input: []byte(`{"file_path":"a.go"}`),
			}},
		},
		{
			Role: types.RoleTool, ToolCallID: "call_read_01",
			Content: types.NewTextContent("package main"), CreatedAt: base.Add(4 * time.Second),
		},
		{
			Role: types.RoleAssistant, Reasoning: "读完了",
			Content: types.NewTextContent("文件没问题"), CreatedAt: base.Add(6 * time.Second),
		},
	}
	sess.TurnUsages = []types.TurnUsageRecord{{
		TurnID: "turn-1", StartedAt: base.Add(time.Second), CompletedAt: base.Add(7 * time.Second),
		Status: types.TurnUsageCompleted, DurationMs: 6000,
		Steps: []types.StepUsage{
			{
				StartedAt: base.Add(2 * time.Second), DurationMs: 1200,
				ProviderID: "mistral", ModelID: "deepseek-v4", InputTokens: 300, OutputTokens: 20, TotalTokens: 320,
			},
			{
				StartedAt: base.Add(4 * time.Second), DurationMs: 900,
				ProviderID: "mistral", ModelID: "deepseek-v4", InputTokens: 340, OutputTokens: 30, TotalTokens: 370,
			},
		},
	}}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	// 用量匹配结果要回填到消息上，轨迹才能拿到逐步数据。
	var assist *ChatMessageItem
	for _, m := range app.Messages {
		if m.Role == types.RoleAssistant {
			assist = m
		}
	}
	if assist == nil || len(assist.UsageSteps) != 2 {
		t.Fatalf("assistant UsageSteps = %+v, want 2 steps", assist)
	}

	calls := app.buildTraceCalls()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	if len(calls[0].Inputs) != 2 || calls[0].Inputs[0].Role != types.RoleSystem ||
		calls[0].Inputs[1].Role != types.RoleUser {
		t.Fatalf("call 1 inputs = %+v, want system + user", calls[0].Inputs)
	}
	if calls[0].Reasoning != "先读文件" || calls[0].Text != "我读一下" || len(calls[0].Tools) != 1 {
		t.Fatalf("call 1 output = %+v", calls[0])
	}
	if calls[0].InputTokens != 300 || calls[0].OutputTokens != 20 || calls[0].DurationMs != 1200 {
		t.Fatalf("call 1 usage = %+v", calls[0])
	}
	if calls[0].Model != "mistral/deepseek-v4" {
		t.Fatalf("call 1 model = %q", calls[0].Model)
	}
	if len(calls[1].Inputs) != 1 || calls[1].Inputs[0].Role != types.RoleTool ||
		calls[1].Inputs[0].ToolCallID != "call_read_01" {
		t.Fatalf("call 2 inputs = %+v, want one tool result", calls[1].Inputs)
	}
	if calls[1].Reasoning != "读完了" || calls[1].Text != "文件没问题" {
		t.Fatalf("call 2 output = %+v", calls[1])
	}
}

// TestBuildTraceCallsLiveFromParts 运行中的轮次没有落盘消息，要能从 Parts 实时生成调用：
// 工具调用前的思考/正文一次调用；工具结果之后的正文是下一次调用。
func TestBuildTraceCallsLiveFromParts(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentModel = "deepseek-v4"
	app.CurrentProviderID = "mistral"
	app.Messages = []*ChatMessageItem{
		{Role: types.RoleUser, Text: "帮我读文件", Done: true, SourceIndex: -1},
		{
			Role: types.RoleAssistant, Done: false, SourceIndex: -1,
			TurnStartedAt: time.Now().Add(-2 * time.Second),
			Parts: []MessagePart{
				{Kind: PartReasoning, Text: "先思考"},
				{Kind: PartText, Text: "我去读一下"},
				{Kind: PartTool, Tool: &ToolDisplayItem{
					ToolCallID: "call_1", ToolName: "Read", Input: `{"path":"a.go"}`, Output: "package main",
				}},
				{Kind: PartText, Text: "读完了"},
			},
		},
	}

	calls := app.buildTraceCalls()
	if len(calls) != 2 {
		t.Fatalf("live calls = %d, want 2", len(calls))
	}
	if !calls[0].Live || !calls[1].Live {
		t.Fatal("live calls must be marked Live")
	}
	if calls[0].Reasoning != "先思考" || calls[0].Text != "我去读一下" || len(calls[0].Tools) != 1 {
		t.Fatalf("live call 1 = %+v", calls[0])
	}
	if len(calls[1].Inputs) != 1 || calls[1].Inputs[0].Role != types.RoleTool ||
		calls[1].Inputs[0].Text != "package main" {
		t.Fatalf("live call 2 inputs = %+v, want tool result", calls[1].Inputs)
	}
	if calls[1].Text != "读完了" {
		t.Fatalf("live call 2 text = %q", calls[1].Text)
	}
	if calls[0].Model != "mistral/deepseek-v4" {
		t.Fatalf("live call model = %q", calls[0].Model)
	}

	// 内核逐次结算事件到达后：前一条调用立即拿到真实耗时/用量，最后一条仍在进行。
	liveMsg := app.Messages[1]
	liveMsg.UsageSteps = []types.StepUsage{{
		StartedAt: time.Now().Add(-3 * time.Second), DurationMs: 4320,
		ProviderID: "mistral", ModelID: "deepseek-v4",
		InputTokens: 100, OutputTokens: 20, TotalTokens: 120,
	}}
	calls = app.buildTraceCalls()
	if calls[0].Live {
		t.Fatal("settled live call should stop being Live once its step usage arrives")
	}
	if calls[0].DurationMs != 4320 || calls[0].InputTokens != 100 || calls[0].OutputTokens != 20 {
		t.Fatalf("settled live call usage = %+v, want step usage", calls[0])
	}
	if !calls[1].Live {
		t.Fatal("the call still waiting for its response must stay Live")
	}
}

// TestModelStepEventFeedsLiveMessage 内核 model.step 事件要落到运行中 assistant 消息，
// 轨迹才能在轮次结束前读到逐次用量。
func TestModelStepEventFeedsLiveMessage(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	live := &ChatMessageItem{ID: 2, Role: types.RoleAssistant, Done: false}
	app.activeAssist = map[string]*ChatMessageItem{"sess": live}

	step := types.StepUsage{
		StartedAt: time.Now(), DurationMs: 1234,
		ProviderID: "mistral", ModelID: "deepseek-v4", InputTokens: 50, OutputTokens: 5, TotalTokens: 55,
	}
	payload, err := json.Marshal(step)
	if err != nil {
		t.Fatalf("marshal step: %v", err)
	}
	app.applyTurnEvent(types.TurnEvent{
		SessionID: "sess", Kind: types.EventModelStep, Payload: payload,
	})

	if len(live.UsageSteps) != 1 {
		t.Fatalf("live UsageSteps = %d, want 1", len(live.UsageSteps))
	}
	if got := live.UsageSteps[0]; got.DurationMs != 1234 || got.InputTokens != 50 {
		t.Fatalf("live step = %+v, want event payload", got)
	}
}

// TestTaskContextMenuOpensTracePane 任务右键菜单要有「查看调用轨迹」，// 点击后在右侧面板打开对应会话的轨迹 tab。
func TestTaskContextMenuOpensTracePane(t *testing.T) {
	app, store, target := newGroupMenuTestApp(t)
	target.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("你好")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("你好，有什么可以帮你？")},
	}
	if err := store.SaveSession(target); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1280, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("任务乙"); err != nil {
		t.Fatalf("right click task: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("查看调用轨迹") {
		t.Fatalf("trace entry missing; texts: %v", tt.Texts())
	}
	if err := tt.Click("查看调用轨迹"); err != nil {
		t.Fatalf("click trace entry: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !app.SidePaneOpen {
		t.Fatal("side pane should open for the trace")
	}
	if app.CurrentSession == nil || app.CurrentSession.ID != target.ID {
		t.Fatalf("current session = %+v, want target", app.CurrentSession)
	}
	if app.ActiveSidePaneTabID != "trace:"+target.ID {
		t.Fatalf("active tab = %q, want trace tab", app.ActiveSidePaneTabID)
	}
	if !tt.HasText("1 次调用") {
		t.Fatalf("trace summary missing; texts: %v", tt.Texts())
	}
}

// TestTracePaneRefreshesLiveParts 轨迹侧栏不缓存快照：运行中的 Parts 增长后，
// 同一帧渲染要能读到新的正文（侧栏每帧重建）。
func TestTracePaneRefreshesLiveParts(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "实时轨迹测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	live := &ChatMessageItem{
		ID: 2, Role: types.RoleAssistant, Done: false, SourceIndex: -1,
		Parts: []MessagePart{{Kind: PartText, Text: "第一段"}},
	}
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "继续", Done: true, SourceIndex: -1},
		live,
	}
	app.nextMsgID = 2
	app.OpenTraceTab(sess.ID, sess.Title)

	tt := ui.NewTesterWith(app.View, 1280, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("第一段") {
		t.Fatalf("first live text missing; texts: %v", tt.Texts())
	}

	live.Parts = append(live.Parts, MessagePart{Kind: PartText, Text: "第二段"})
	tt.Frame()
	if !tt.HasText("第二段") {
		t.Fatalf("trace pane did not refresh live parts; texts: %v", tt.Texts())
	}
}

// TestApplyLiveTraceTimingsPerCall 运行中的调用必须各自计时：
// 新调用出现时冻结上一条；只有最后一条是「进行中」，其余不随整轮累加。
func TestApplyLiveTraceTimingsPerCall(t *testing.T) {
	base := time.Date(2026, 11, 29, 18, 0, 0, 0, time.Local)
	data := &TraceTabData{}
	calls := []traceCall{{Key: "1", Live: true}}
	applyLiveTraceTimings(data, calls, base)
	if !calls[0].Active || calls[0].DurationMs != 0 {
		t.Fatalf("first live call = %+v, want active at 0s", calls[0])
	}

	calls = []traceCall{{Key: "1", Live: true}, {Key: "2", Live: true}}
	applyLiveTraceTimings(data, calls, base.Add(2*time.Second))
	if calls[0].Active {
		t.Fatal("only the latest live call should be active")
	}
	if calls[0].DurationMs != 2000 {
		t.Fatalf("call 1 duration = %dms, want 2000", calls[0].DurationMs)
	}
	if calls[1].DurationMs != 0 || !calls[1].Active {
		t.Fatalf("call 2 = %+v, want active at 0s", calls[1])
	}

	calls = []traceCall{
		{Key: "1", Live: true}, {Key: "2", Live: true}, {Key: "3", Live: true},
	}
	applyLiveTraceTimings(data, calls, base.Add(5*time.Second))
	if calls[0].DurationMs != 2000 {
		t.Fatalf("call 1 duration drifted to %dms, want frozen 2000", calls[0].DurationMs)
	}
	if calls[1].DurationMs != 3000 {
		t.Fatalf("call 2 duration = %dms, want 3000", calls[1].DurationMs)
	}
	if !calls[2].Active || calls[2].DurationMs != 0 {
		t.Fatalf("call 3 = %+v, want active at 0s", calls[2])
	}

	// 已结算调用不参与 live 计时。
	completed := []traceCall{{Key: "1"}, {Key: "2", Live: true}}
	applyLiveTraceTimings(data, completed, base.Add(9*time.Second))
	if completed[0].DurationMs != 0 || completed[0].Active {
		t.Fatalf("completed call must not get live timing: %+v", completed[0])
	}
}

package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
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

// TestTracePaneVirtualizesCalls 确认轨迹列表只构建可见的调用行。
//
// 回归背景：旧实现用 ScrollArea + Column + for range calls，141 条消息的
// 会话单帧会建出上万个元素（pprof 实测 context.alloc + lookState 约 13.8MB）。
func TestTracePaneVirtualizesCalls(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "轨迹虚拟化测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	const calls = 80
	msgs := make([]*ChatMessageItem, 0, calls*2)
	for i := 0; i < calls; i++ {
		msgs = append(msgs,
			&ChatMessageItem{ID: i*2 + 1, Role: types.RoleUser, Text: "问题", Done: true, SourceIndex: -1},
			&ChatMessageItem{
				ID: i*2 + 2, Role: types.RoleAssistant, Done: true, SourceIndex: -1,
				Parts: []MessagePart{{Kind: PartText, Text: "回答"}},
			},
		)
	}
	app.Messages = msgs
	app.nextMsgID = len(msgs) + 1
	app.OpenTraceTab(sess.ID, sess.Title)

	tt := ui.NewTesterWith(app.View, 1280, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	built := 0
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "Toggle call ") {
			built++
		}
	}
	if built == 0 {
		t.Fatalf("no trace rows built; texts: %v", tt.Texts())
	}
	if built >= calls {
		t.Fatalf("trace pane built %d/%d rows: virtualization is gone", built, calls)
	}
}

// TestTraceTextForDisplay_BoundsLargeText 确认大工具输出只转换前缀，
// 展示长度仍被限制在预览/12k 上限内。
func TestTraceTextForDisplay_BoundsLargeText(t *testing.T) {
	huge := strings.Repeat("汉", 200000) // 600KB，远超 4×limit

	preview := traceTextForDisplay(huge, false)
	if got := utf8.RuneCountInString(preview); got != tracePreviewRunes+1 {
		t.Fatalf("preview runes = %d, want %d (600 + ellipsis)", got, tracePreviewRunes+1)
	}
	if !strings.HasSuffix(preview, "…") {
		t.Fatal("preview must end with an ellipsis")
	}

	full := traceTextForDisplay(huge, true)
	const suffix = "\n…（已截断）"
	if !strings.Contains(full, "已截断") {
		t.Fatal("full view must mark truncation")
	}
	if got, limit := utf8.RuneCountInString(full), 12000+utf8.RuneCountInString(suffix); got > limit {
		t.Fatalf("full runes = %d, want <= %d", got, limit)
	}

	if !traceNeedsFull(huge) {
		t.Fatal("huge text must report needs-full")
	}
}

// TestTraceNeedsFull_MultiByteBoundary 确认 CJK 文本按 rune 判断而不是按字节。
func TestTraceNeedsFull_MultiByteBoundary(t *testing.T) {
	exact := strings.Repeat("汉", tracePreviewRunes)
	if traceNeedsFull(exact) {
		t.Fatalf("%d CJK runes must fit the preview", tracePreviewRunes)
	}
	over := strings.Repeat("汉", tracePreviewRunes+1)
	if !traceNeedsFull(over) {
		t.Fatalf("%d CJK runes must need full view", tracePreviewRunes+1)
	}
}

// TestTraceSingleLine_BoundsLargeText 确认单行摘要把大输出先按字节截前缀。
func TestTraceSingleLine_BoundsLargeText(t *testing.T) {
	got := traceSingleLine(strings.Repeat("word ", 100000))
	if n := utf8.RuneCountInString(got); n > 121 {
		t.Fatalf("single line runes = %d, want <= 121", n)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatal("truncated single line must end with an ellipsis")
	}
}

// TestTruncateTraceText_BoundsLargeText 确认全文模式仍受 12k rune 上限保护。
func TestTruncateTraceText_BoundsLargeText(t *testing.T) {
	got := truncateTraceText(strings.Repeat("a", 50000))
	const suffix = "\n…（已截断）"
	if n, limit := utf8.RuneCountInString(got), 12000+utf8.RuneCountInString(suffix); n > limit {
		t.Fatalf("truncated runes = %d, want <= %d", n, limit)
	}
}

// TestTraceCallsForAssistant_StepsExceedAssistants 回归 Windows 用户崩溃：
// 「index out of range [16] with length 16」来自 trace_view.go 的
// `from = assistants[i-1] + 1`。
//
// 成因：count 取 max(len(steps), len(assistants))，但轮中插话（steer）等会让
// 整轮 UsageSteps 多于本轮切片里能看到的 assistant 消息（UI 把一轮切成两段，
// 整轮用量只挂在末段）。i-1 一旦 >= len(assistants) 就必越界。
//
// 断言：任何 steps/assistants 数量组合下都不得 panic，且调用条数取两者较大值。
func TestTraceCallsForAssistant_StepsExceedAssistants(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)

	// 16 条 assistant 可见，却带着 18 条 step（长会话里 steer/重试累积的典型形态）。
	const assistants = 16
	const steps = 18
	msgs := make([]types.ModelMessage, 0, assistants+2)
	msgs = append(msgs, types.ModelMessage{
		Role: types.RoleSystem, Content: types.NewTextContent("sys"), CreatedAt: base,
	})
	msgs = append(msgs, types.ModelMessage{
		Role: types.RoleUser, Content: types.NewTextContent("长会话"), CreatedAt: base,
	})
	for i := 0; i < assistants; i++ {
		msgs = append(msgs, types.ModelMessage{
			Role: types.RoleAssistant, Content: types.NewTextContent("答"),
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		})
	}
	app.CurrentSession = &session.Session{ID: "s1", Messages: msgs}

	m := &ChatMessageItem{
		Role: types.RoleAssistant, Done: true, SourceIndex: len(msgs) - 1,
		UsageSteps: make([]types.StepUsage, steps),
	}
	user := &ChatMessageItem{Role: types.RoleUser, Done: true, SourceIndex: 1}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("traceCallsForAssistant panicked on steps>assistants: %v", r)
		}
	}()
	calls := app.traceCallsForAssistant(m, user)
	if len(calls) != steps {
		t.Fatalf("calls = %d, want %d (max of steps/assistants)", len(calls), steps)
	}
}

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tui"
)

// fakeTerm 是只记录输出的假终端。
type fakeTerm struct {
	width, height int
	written       strings.Builder
}

func (f *fakeTerm) Size() (int, int) { return f.width, f.height }
func (f *fakeTerm) IsTerminal() bool { return true }
func (f *fakeTerm) Write(s string)   { f.written.WriteString(s) }

// event 构造一条带负载的事件。
func event(t *testing.T, kind types.EventKind, payload any) types.TurnEvent {
	t.Helper()
	var raw json.RawMessage
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		raw = data
	}
	return types.TurnEvent{Kind: kind, Payload: raw}
}

func newBridgeForTest(t *testing.T) (*turnBridge, *tui.App) {
	t.Helper()
	term := &fakeTerm{width: 60, height: 20}
	app := tui.NewApp(tui.NewScreen(term))
	return newTurnBridge(app), app
}

// TestTurnBridge_TextDelta 正文增量进入对话流。
func TestTurnBridge_TextDelta(t *testing.T) {
	b, app := newBridgeForTest(t)
	b.Handle(event(t, types.EventText, types.DeltaPayload{Text: "你好"}))
	b.Handle(event(t, types.EventText, types.DeltaPayload{Text: "，世界"}))

	joined := strings.Join(app.TranscriptLines(60), "\n")
	if !strings.Contains(joined, "你好，世界") {
		t.Fatalf("正文未累积：%q", joined)
	}
}

// TestTurnBridge_ReasoningDelta 思考增量进入思考块。
func TestTurnBridge_ReasoningDelta(t *testing.T) {
	b, app := newBridgeForTest(t)
	b.Handle(event(t, types.EventReasoning, types.DeltaPayload{Text: "先看看目录"}))

	joined := strings.Join(app.TranscriptLines(60), "\n")
	if !strings.Contains(joined, "思考中") {
		t.Fatalf("应出现思考块：%q", joined)
	}
}

// TestTurnBridge_ToolLifecycle 工具开始与结算配对。
//
// 这是桥接层最关键的不变量：tool.start 与 tool.end 是两条独立事件，
// 中间可能穿插其它工具，必须按 CallID 配对。
func TestTurnBridge_ToolLifecycle(t *testing.T) {
	b, app := newBridgeForTest(t)
	b.Handle(event(t, types.EventToolStart, types.ToolStartPayload{
		CallID: "c1", Name: "bash", Input: "go build ./...",
	}))
	joined := strings.Join(app.TranscriptLines(60), "\n")
	if !strings.Contains(joined, "bash") || !strings.Contains(joined, "⏳") {
		t.Fatalf("运行中的工具卡应可见：%q", joined)
	}

	b.Handle(event(t, types.EventToolEnd, types.ToolEndPayload{
		CallID: "c1", Name: "bash", Output: "ok", DurationMs: 1500,
	}))
	joined = strings.Join(app.TranscriptLines(60), "\n")
	if !strings.Contains(joined, "✓") {
		t.Fatalf("结算后应显示成功图标：%q", joined)
	}
	if !strings.Contains(joined, "1.5s") {
		t.Errorf("应显示耗时：%q", joined)
	}
}

// TestTurnBridge_InterleavedTools 两个工具交错时按 CallID 正确配对。
func TestTurnBridge_InterleavedTools(t *testing.T) {
	b, app := newBridgeForTest(t)
	b.Handle(event(t, types.EventToolStart, types.ToolStartPayload{CallID: "a", Name: "read"}))
	b.Handle(event(t, types.EventToolStart, types.ToolStartPayload{CallID: "b", Name: "bash"}))
	// 先结算 b（后开始的先结束），a 仍在跑。
	b.Handle(event(t, types.EventToolEnd, types.ToolEndPayload{CallID: "b", Name: "bash", Output: "ok"}))

	joined := strings.Join(app.TranscriptLines(60), "\n")
	// 应有一个 ✓（bash）与一个 ⏳（read）。
	if !strings.Contains(joined, "⏳") {
		t.Errorf("read 应仍在运行：%q", joined)
	}
	if !strings.Contains(joined, "✓") {
		t.Errorf("bash 应已结算：%q", joined)
	}
}

// TestTurnBridge_OrphanToolEndIgnored 对不上的结算不建卡。
func TestTurnBridge_OrphanToolEndIgnored(t *testing.T) {
	b, app := newBridgeForTest(t)
	b.Handle(event(t, types.EventToolEnd, types.ToolEndPayload{CallID: "ghost", Name: "bash"}))
	if joined := strings.Join(app.TranscriptLines(60), "\n"); strings.Contains(joined, "bash") {
		t.Fatalf("未知结算不应凭空建卡：%q", joined)
	}
}

// TestTurnBridge_TurnFinishedSettlesDanglingTools 轮次结束时未结算的工具卡
// 必须被标记为失败，而不是永远转圈。
func TestTurnBridge_TurnFinishedSettlesDanglingTools(t *testing.T) {
	b, app := newBridgeForTest(t)
	b.Handle(event(t, types.EventToolStart, types.ToolStartPayload{CallID: "x", Name: "bash"}))
	b.Handle(event(t, types.EventTurnFinished, &types.TurnFinishedPayload{}))

	joined := strings.Join(app.TranscriptLines(60), "\n")
	if strings.Contains(joined, "⏳") {
		t.Fatalf("轮次结束后不应还有运行中的卡：%q", joined)
	}
	if !strings.Contains(joined, "✗") {
		t.Errorf("应标记为失败：%q", joined)
	}
}

// TestTurnBridge_TurnFinishedRestoresIdle 轮次结束回到空闲态。
func TestTurnBridge_TurnFinishedRestoresIdle(t *testing.T) {
	b, app := newBridgeForTest(t)
	app.SetState(tui.StateStreaming)
	b.Handle(event(t, types.EventTurnFinished, &types.TurnFinishedPayload{}))
	if app.State() != tui.StateIdle {
		t.Fatalf("应回到空闲态，实际 %v", app.State())
	}
}

// TestTurnBridge_ErrorShown 轮次错误要显示出来。
func TestTurnBridge_ErrorShown(t *testing.T) {
	b, app := newBridgeForTest(t)
	b.Handle(event(t, types.EventTurnFinished, &types.TurnFinishedPayload{
		ErrMessage: "rate limit", ErrTitle: "请求被限流", ErrDetail: "稍后重试",
	}))
	joined := strings.Join(app.TranscriptLines(60), "\n")
	if !strings.Contains(joined, "请求被限流") {
		t.Fatalf("应显示错误标题：%q", joined)
	}
}

// TestTurnBridge_UnknownEventIgnored 未知事件不影响状态。
//
// 内核会不断新增事件类型（重试、引用、子代理），UI 不该因为不认识就崩。
func TestTurnBridge_UnknownEventIgnored(t *testing.T) {
	b, app := newBridgeForTest(t)
	before := len(app.TranscriptLines(60))
	b.Handle(types.TurnEvent{Kind: types.EventKind("future.unknown")})
	after := len(app.TranscriptLines(60))
	if before != after {
		t.Fatalf("未知事件不应改变对话流：%d → %d", before, after)
	}
}

// TestTurnBridge_ResetClearsToolMap 新一轮要清掉上一轮的工具映射。
func TestTurnBridge_ResetClearsToolMap(t *testing.T) {
	b, app := newBridgeForTest(t)
	b.Handle(event(t, types.EventToolStart, types.ToolStartPayload{CallID: "old", Name: "bash"}))
	b.Reset()
	// 旧 CallID 的结算应被忽略，不能改到上一轮的卡。
	b.Handle(event(t, types.EventToolEnd, types.ToolEndPayload{CallID: "old", Name: "bash", Output: "ok"}))
	joined := strings.Join(app.TranscriptLines(60), "\n")
	if !strings.Contains(joined, "⏳") {
		t.Error("Reset 后旧 CallID 不应影响新轮")
	}
}

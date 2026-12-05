package ui

import (
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件回归 UI adapter 的事件分派（kernel-ui-decoupling-spec.md §3 的 O4）。
//
// adapter 的职责只有「事件 → 渲染动作」，因此这里断言：
//  1. text.delta / reasoning.delta 分别落到正文与思考通道；
//  2. 未知 Kind 与畸形 payload 被忽略而不是 panic 或污染消息；
//  3. turn.finished 不改 IsStreaming——轮次收尾的唯一写者是 submitContent 的 defer。

func TestApplyTurnEventRoutesDeltas(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	msg := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	app.Messages = []*ChatMessageItem{msg}
	app.activeAssistMsg = msg

	app.applyTurnEvent(turnEventWith(t, types.EventText, types.DeltaPayload{Text: "hello"}))
	app.applyTurnEvent(turnEventWith(t, types.EventReasoning, types.DeltaPayload{Text: "thinking"}))

	if msg.Text != "hello" {
		t.Fatalf("text delta not applied: %q", msg.Text)
	}
	if msg.Reasoning != "thinking" {
		t.Fatalf("reasoning delta not applied: %q", msg.Reasoning)
	}
}

func TestApplyTurnEventIgnoresUnknownAndMalformed(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	msg := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	app.Messages = []*ChatMessageItem{msg}
	app.activeAssistMsg = msg

	// 契约先于实现：未来事件类型与坏 payload 都必须被安全忽略。
	app.applyTurnEvent(types.TurnEvent{Kind: types.EventKind("future.unknown")})
	app.applyTurnEvent(types.TurnEvent{Kind: types.EventText, Payload: json.RawMessage(`"not an object"`)})
	app.applyTurnEvent(types.TurnEvent{Kind: types.EventText})

	if msg.Text != "" {
		t.Fatalf("malformed event polluted message: %q", msg.Text)
	}
}

// turn.finished 不能替 submitContent 关掉流式状态，否则排队消息会在
// 上一轮收尾（冻结工时、清 activeAssistMsg、续发队首）之前就开跑。
func TestApplyTurnEventLeavesStreamingStateAlone(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	markSessionRunning(app, nil)

	app.applyTurnEvent(turnEventWith(t, types.EventTurnFinished, types.TurnFinishedPayload{Status: "completed"}))

	if !app.IsStreamingSnapshot() {
		t.Fatal("adapter must not clear IsStreaming; submitContent owns turn teardown")
	}
}

// turnEventWith 构造一个带 JSON payload 的事件，与 SeqSink 产出的形态一致。
func turnEventWith(t *testing.T, kind types.EventKind, payload any) types.TurnEvent {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload failed: %v", err)
	}
	return types.TurnEvent{Kind: kind, Payload: raw}
}

func TestApplyTurnEventRoutesMemoryRecall(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	msgA := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	msgB := &ChatMessageItem{ID: 2, Role: types.RoleAssistant}
	app.setActiveAssistLocked("sess_a", msgA)
	app.setActiveAssistLocked("sess_b", msgB)

	ev := turnEventWith(t, types.EventMemoryRecalled, types.MemoryRecalledPayload{
		Items: []types.RecalledMemoryItem{
			{Filename: "niri.md", Title: "niri 配置", Description: "窗口规则", Type: "project"},
		},
	})
	ev.SessionID = "sess_a"
	app.applyTurnEvent(ev)

	if len(msgA.Parts) != 1 || msgA.Parts[0].Kind != PartMemoryRecall || msgA.Parts[0].MemoryRecall == nil {
		t.Fatalf("expected PartMemoryRecall on sess_a, got %+v", msgA.Parts)
	}
	if msgA.Parts[0].MemoryRecall.Open {
		t.Fatal("memory recall must be collapsed by default")
	}
	if msgA.Text != "" || msgA.Reasoning != "" || len(msgA.Tools) != 0 {
		t.Fatalf("memory recall must not pollute derived buckets: text=%q reasoning=%q tools=%d", msgA.Text, msgA.Reasoning, len(msgA.Tools))
	}
	if len(msgB.Parts) != 0 {
		t.Fatalf("sess_b must not receive sess_a memory recall: %+v", msgB.Parts)
	}

	emptyEv := turnEventWith(t, types.EventMemoryRecalled, types.MemoryRecalledPayload{})
	emptyEv.SessionID = "sess_b"
	app.applyTurnEvent(emptyEv)
	if len(msgB.Parts) != 0 {
		t.Fatalf("empty memory recall should be ignored, got %+v", msgB.Parts)
	}
}

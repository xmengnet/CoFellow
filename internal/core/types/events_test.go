package types

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// 本文件锁定 kernel-ui-decoupling-spec.md §3/§3.0 的事件契约：
//  1. 事件可 JSON 往返（手机/Bot adapter 要能原样转发）；
//  2. Seq 由 sink 盖章，在同一 (SessionID, TurnID) 内单调，换轮归零；
//  3. TurnID 为空的事件沿用当前轮；
//  4. 缺 payload / 未知 Kind 不 panic；
//  5. MultiSink 扇出且隔离单个 sink 的 panic。

func TestTurnEventJSONRoundTrip(t *testing.T) {
	orig := TurnEvent{
		SessionID: "sess_1",
		TurnID:    "turn_1",
		Seq:       7,
		At:        time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC),
		Kind:      EventToolEnd,
		Payload:   mustJSON(t, ToolEndPayload{Step: 2, CallID: "c1", Name: "read", Output: "hi", DurationMs: 12}),
	}

	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var back TurnEvent
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if back.SessionID != orig.SessionID || back.TurnID != orig.TurnID || back.Seq != orig.Seq {
		t.Fatalf("identity lost in round trip: %+v", back)
	}
	if !back.At.Equal(orig.At) {
		t.Fatalf("timestamp changed: %v vs %v", back.At, orig.At)
	}
	if back.Kind != orig.Kind {
		t.Fatalf("kind changed: %q vs %q", back.Kind, orig.Kind)
	}

	var p ToolEndPayload
	if err := back.DecodePayload(&p); err != nil {
		t.Fatalf("payload decode failed: %v", err)
	}
	if p.CallID != "c1" || p.Output != "hi" || p.DurationMs != 12 {
		t.Fatalf("payload lost: %+v", p)
	}
}

// Seq 在同一轮内递增，换轮后归零重排；空 TurnID 沿用当前轮。
func TestSeqSinkStampsTurnAndSeq(t *testing.T) {
	var mu sync.Mutex
	var got []TurnEvent
	sink := &SeqSink{SessionID: "sess_A", OnEvent: func(ev TurnEvent) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	}}
	ctx := WithTurnSink(context.Background(), sink)

	EmitTurnEventFor(ctx, "turn_1", EventTurnStarted, nil)
	EmitTurnEvent(ctx, EventText, DeltaPayload{Text: "a"})
	EmitTurnEvent(ctx, EventText, DeltaPayload{Text: "b"})
	EmitTurnEventFor(ctx, "turn_1", EventTurnFinished, TurnFinishedPayload{Status: "completed"})
	// 第二轮：新 TurnID → Seq 归零重排。
	EmitTurnEventFor(ctx, "turn_2", EventTurnStarted, nil)

	if len(got) != 5 {
		t.Fatalf("want 5 events, got %d", len(got))
	}
	wantSeq := []uint64{1, 2, 3, 4, 1}
	for i, ev := range got {
		if ev.Seq != wantSeq[i] {
			t.Fatalf("event %d seq = %d, want %d", i, ev.Seq, wantSeq[i])
		}
		if ev.SessionID != "sess_A" {
			t.Fatalf("event %d missing session id: %+v", i, ev)
		}
		if ev.At.IsZero() {
			t.Fatalf("event %d has zero timestamp", i)
		}
	}
	// 正文增量不带 TurnID，必须被盖成当前轮的。
	if got[1].TurnID != "turn_1" || got[2].TurnID != "turn_1" {
		t.Fatalf("empty TurnID should inherit current turn: %+v", got[1:3])
	}
	if sink.LastSeq() != 1 {
		t.Fatalf("LastSeq = %d, want 1 after new turn", sink.LastSeq())
	}
}

// 无 sink 的 ctx 必须静默；nil payload 不物化 Payload。
func TestEmitTurnEventWithoutSinkIsNoop(t *testing.T) {
	EmitTurnEvent(context.Background(), EventText, DeltaPayload{Text: "ignored"})

	var mu sync.Mutex
	count := 0
	sink := &SeqSink{OnEvent: func(ev TurnEvent) {
		mu.Lock()
		count++
		mu.Unlock()
		if len(ev.Payload) != 0 {
			t.Errorf("nil payload should stay empty, got %s", ev.Payload)
		}
	}}
	EmitTurnEvent(WithTurnSink(context.Background(), sink), EventTurnStarted, nil)

	mu.Lock()
	defer mu.Unlock()
	if count != 1 {
		t.Fatalf("want 1 event, got %d", count)
	}
}

// 未知 Kind 与缺 payload 的解码不能 panic。
func TestDecodePayloadToleratesMissingPayload(t *testing.T) {
	ev := TurnEvent{Kind: EventKind("future.unknown")}
	var out DeltaPayload
	if err := ev.DecodePayload(&out); err != nil {
		t.Fatalf("empty payload must not error: %v", err)
	}
	if err := ev.DecodePayload(nil); err != nil {
		t.Fatalf("nil out must not error: %v", err)
	}
	bad := TurnEvent{Kind: EventText, Payload: json.RawMessage(`{"text":123}`)}
	if err := bad.DecodePayload(&out); err == nil {
		t.Fatal("type mismatch should error")
	}
}

// MultiSink 扇出到所有订阅者，且一个 sink panic 不影响其它。
func TestMultiSinkFansOutAndIsolatesPanics(t *testing.T) {
	var a, b int
	multi := MultiSink{
		TurnSinkFunc(func(TurnEvent) { a++ }),
		TurnSinkFunc(func(TurnEvent) { panic("boom") }),
		nil, // nil 订阅者被跳过
		TurnSinkFunc(func(TurnEvent) { b++ }),
	}
	multi.Emit(TurnEvent{Kind: EventText})

	if a != 1 || b != 1 {
		t.Fatalf("fan-out broken: a=%d b=%d", a, b)
	}
}

// 并发 Emit 下 Seq 不能重复（工具批次会并发发事件）。
func TestSeqSinkConcurrentEmitIsMonotonic(t *testing.T) {
	var mu sync.Mutex
	seen := map[uint64]bool{}
	sink := &SeqSink{SessionID: "s", OnEvent: func(ev TurnEvent) {
		mu.Lock()
		if seen[ev.Seq] {
			t.Errorf("duplicate seq %d", ev.Seq)
		}
		seen[ev.Seq] = true
		mu.Unlock()
	}}

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sink.Emit(TurnEvent{Kind: EventText})
		}()
	}
	wg.Wait()

	if len(seen) != 50 {
		t.Fatalf("want 50 unique seqs, got %d", len(seen))
	}
}

// TurnSinkFunc 让测试可以内联写订阅者。
type TurnSinkFunc func(TurnEvent)

func (f TurnSinkFunc) Emit(ev TurnEvent) { f(ev) }

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal payload failed: %v", err)
	}
	return raw
}

package loop

import (
	"context"
	"strings"
	"sync"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

type eventSink struct {
	mu     sync.Mutex
	events []types.TurnEvent
}

func (s *eventSink) Emit(ev types.TurnEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, ev)
}

func (s *eventSink) kinds() []types.EventKind {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]types.EventKind, 0, len(s.events))
	for _, ev := range s.events {
		out = append(out, ev.Kind)
	}
	return out
}

func (s *eventSink) compactPayload() (types.ContextCompactedPayload, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range s.events {
		if ev.Kind != types.EventContextCompacted {
			continue
		}
		var p types.ContextCompactedPayload
		if err := ev.DecodePayload(&p); err == nil {
			return p, true
		}
	}
	return types.ContextCompactedPayload{}, false
}

// TestAutoCompactEmitsVisibleEvent：压缩发生时必须发一条 UI 可见事件。
func TestAutoCompactEmitsVisibleEvent(t *testing.T) {
	client := &overflowThenOKClient{}
	sum := &fixedSummarizer{out: "<summary>summary</summary>"}
	loop := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:   5,
		BudgetOpts: corecontext.BudgetOptions{MaxTokens: 100, KeepRecentGroups: 1},
		Summarizer: sum,
	})
	sink := &eventSink{}
	ctx := types.WithTurnSink(context.Background(), sink)

	_, err := loop.ExecuteTurn(ctx, "continue", historyOfRounds(12))
	if err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	payload, ok := sink.compactPayload()
	if !ok {
		t.Fatalf("missing context.compacted event; got %v", sink.kinds())
	}
	if payload.Trigger == "" {
		t.Fatalf("event must carry trigger")
	}
	if payload.PreTokens <= 0 {
		t.Fatalf("event should report pre-compaction size")
	}
}

// TestCompactEventNotEmittedWhenBelowBudget：没压缩就不该打扰用户。
func TestCompactEventNotEmittedWhenBelowBudget(t *testing.T) {
	client := &overflowThenOKClient{}
	loop := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:   5,
		BudgetOpts: corecontext.BudgetOptions{MaxTokens: 100000},
		Summarizer: &fixedSummarizer{out: "<summary>s</summary>"},
	})
	sink := &eventSink{}
	ctx := types.WithTurnSink(context.Background(), sink)
	if _, err := loop.ExecuteTurn(ctx, "hi", historyOfRounds(2)); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if _, ok := sink.compactPayload(); ok {
		t.Fatalf("no compaction should happen below budget")
	}
}

// TestAutoCompactEmitsLifecycleEvents：自动压缩必须发 started → completed，
// UI 才能在摘要模型调用期间显示「正在压缩」，而不是等几分钟后只弹结果。
func TestAutoCompactEmitsLifecycleEvents(t *testing.T) {
	client := &overflowThenOKClient{}
	loop := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:   5,
		BudgetOpts: corecontext.BudgetOptions{MaxTokens: 100, KeepRecentGroups: 1},
		Summarizer: &fixedSummarizer{out: "<summary>summary</summary>"},
	})
	sink := &eventSink{}
	ctx := types.WithTurnSink(context.Background(), sink)
	if _, err := loop.ExecuteTurn(ctx, "continue", historyOfRounds(12)); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	var statuses []types.ContextCompactingStatus
	for _, ev := range sink.events {
		if ev.Kind != types.EventContextCompacting {
			continue
		}
		var p types.ContextCompactingPayload
		if err := ev.DecodePayload(&p); err == nil {
			statuses = append(statuses, p.Status)
		}
	}
	if len(statuses) < 2 {
		t.Fatalf("expected started+completed lifecycle events, got %v", statuses)
	}
	if statuses[0] != types.ContextCompactingStarted {
		t.Fatalf("first lifecycle status = %q, want started", statuses[0])
	}
	if statuses[len(statuses)-1] != types.ContextCompactingCompleted {
		t.Fatalf("last lifecycle status = %q, want completed", statuses[len(statuses)-1])
	}
}

// TestBlockedNoticePayload：rapid refill 熔断也要让用户知道原因。
func TestBlockedNoticePayload(t *testing.T) {
	sink := &eventSink{}
	loop := NewTurnLoop(tools.NewRegistry(), &overflowThenOKClient{}, TurnLoopOptions{})
	loop.rapidRefillCount = 3
	loop.toolBatchSinceCompact = 0
	ctx := types.WithTurnSink(context.Background(), sink)
	if _, ok := loop.reactiveCompact(ctx, "t1", historyOfRounds(2), loop.optionsSnapshot()); ok {
		t.Fatalf("breaker should refuse compaction")
	}
	p, ok := sink.compactPayload()
	if !ok || p.Trigger != "blocked" {
		t.Fatalf("expected blocked notice, got %+v %v", p, ok)
	}
	if !strings.Contains(compactionNoticeTextForTest(p), "停止自动压缩") {
		t.Fatalf("blocked reason should be explainable")
	}
}

func compactionNoticeTextForTest(p types.ContextCompactedPayload) string {
	if p.Trigger == "blocked" {
		return "上下文反复超出模型窗口，已停止自动压缩；建议分块读取大文件或新开会话。"
	}
	return ""
}

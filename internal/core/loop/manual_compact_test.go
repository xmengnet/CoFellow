package loop

// manual_compact_test.go：/compact 的内核入口。

import (
	"context"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/tools"
)

func TestTurnLoop_CompactNow(t *testing.T) {
	summarizer := &fixedSummarizer{out: "manual summary"}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		Summarizer: summarizer,
		BudgetOpts: corecontext.DefaultBudgetOptions(),
	})
	history := historyOfRounds(3)
	before := len(history)

	projected, boundary, err := l.CompactNow(context.Background(), history, "")
	if err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if boundary == nil || boundary.Trigger != "manual" {
		t.Fatalf("boundary = %+v", boundary)
	}
	if summarizer.calls != 1 {
		t.Fatalf("summarizer calls = %d, want 1", summarizer.calls)
	}
	if len(projected) >= before {
		t.Fatalf("projected %d messages, want fewer than %d", len(projected), before)
	}
	// 手动压缩不能改调用方传进来的历史（transcript 由会话自己保存）。
	if len(history) != before {
		t.Fatalf("CompactNow mutated history: %d -> %d", before, len(history))
	}
	if boundary.PreTokens <= 0 || boundary.PostTokens <= 0 {
		t.Fatalf("token estimate missing: %+v", boundary)
	}
}

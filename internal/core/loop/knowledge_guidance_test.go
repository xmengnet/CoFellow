package loop

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

// TestKnowledgeGuidanceInjectedPerRequest: 会话启用了知识库时，引导作为本轮
// ambient 进入请求，但不写入 transcript——下轮重新求值，不累计重复清单。
func TestKnowledgeGuidanceInjectedPerRequest(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{
		KnowledgeGuidance: func() string { return "本会话已启用知识库：手册。命中后用 [cite:kc_x] 标注。" },
	})
	if _, err := l.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	seen := false
	for _, msg := range model.seen[0] {
		if msg.Synthetic && strings.Contains(msg.Content.PlainText(), "本会话已启用知识库") {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("knowledge guidance missing from the request: %+v", model.seen[0])
	}
	for _, msg := range l.TurnAddedMessages() {
		if strings.Contains(msg.Content.PlainText(), "本会话已启用知识库") {
			t.Fatal("knowledge guidance must not be recorded as transcript history")
		}
	}
}

// TestKnowledgeGuidanceSkippedWhenEmpty: scope 为空（引导返回空串）时不注入任何 note。
func TestKnowledgeGuidanceSkippedWhenEmpty(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{
		KnowledgeGuidance: func() string { return "   " },
	})
	if _, err := l.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	for _, msg := range model.seen[0] {
		if strings.HasSuffix(msg.ID, "_knowledge") {
			t.Fatalf("empty guidance must not inject a knowledge note: %+v", msg)
		}
	}
}

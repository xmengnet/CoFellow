package loop

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

// TestVisualizeGuidanceInjectedPerRequest: WebView 可用且 HTML 预览开启时，
// 交互视图引导作为本轮 ambient 进入请求，但不写入 transcript。
func TestVisualizeGuidanceInjectedPerRequest(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{
		VisualizeGuidance: func() string {
			return "Interactive views are available. Visualization directory: /tmp/vis"
		},
	})
	if _, err := l.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	seen := false
	for _, msg := range model.seen[0] {
		if msg.Synthetic && strings.Contains(msg.Content.PlainText(), "Interactive views") {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("visualize guidance missing from the request: %+v", model.seen[0])
	}
	for _, msg := range l.TurnAddedMessages() {
		if strings.Contains(msg.Content.PlainText(), "Interactive views") {
			t.Fatal("visualize guidance must not be recorded as transcript history")
		}
	}
}

// TestVisualizeGuidanceSkippedWhenEmpty: WebView 不可用/HTML 预览关闭时
// 引导返回空串，不注入任何 note。
func TestVisualizeGuidanceSkippedWhenEmpty(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{
		VisualizeGuidance: func() string { return "   " },
	})
	if _, err := l.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	for _, msg := range model.seen[0] {
		if strings.HasSuffix(msg.ID, "_visualize") {
			t.Fatalf("empty guidance must not inject a visualize note: %+v", msg)
		}
	}
}

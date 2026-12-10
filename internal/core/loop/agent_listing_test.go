package loop

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

// TestAgentListingIsPerRequestOnly: 子代理类型清单像原版一样作为本轮 ambient
// 上下文进入请求，但不写入 transcript。
func TestAgentListingIsPerRequestOnly(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{
		AgentListing: func() string { return "Available agent types: probe-agent" },
	})
	if _, err := l.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	if len(model.seen) == 0 {
		t.Fatal("model saw no request")
	}
	seen := false
	for _, msg := range model.seen[0] {
		if strings.Contains(msg.Content.PlainText(), "probe-agent") {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("agent listing missing from the request: %+v", model.seen[0])
	}
	for _, msg := range l.TurnAddedMessages() {
		if strings.Contains(msg.Content.PlainText(), "probe-agent") {
			t.Fatal("agent listing must not be recorded as transcript history")
		}
	}
}

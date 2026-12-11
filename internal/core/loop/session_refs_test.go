package loop

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// TestReferencedSessionNoteInjectedOnlyWithTool：用户用 #sess_… 引用会话时，
// 本轮请求里必须出现 ReadSession 提醒；工具面没有该工具（子代理/受限轮）时不注入。
func TestReferencedSessionNoteInjectedOnlyWithTool(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	reg := tools.NewRegistry()
	if err := reg.Register(builtin.NewReadSessionTool(nil)); err != nil {
		t.Fatal(err)
	}
	l := NewTurnLoop(reg, model, TurnLoopOptions{})
	if _, err := l.ExecuteTurn(context.Background(), "看看 #sess_abc 怎么做的", nil); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	if len(model.seen) == 0 {
		t.Fatal("model saw no request")
	}
	found := false
	for _, msg := range model.seen[0] {
		text := msg.Content.PlainText()
		if strings.Contains(text, "sess_abc") && strings.Contains(text, "ReadSession") {
			found = true
			if !msg.Synthetic {
				t.Fatal("session reference reminder must be synthetic")
			}
		}
	}
	if !found {
		t.Fatalf("reference reminder missing from the request: %+v", model.seen[0])
	}

	// 提醒随本轮落盘：下一轮请求前缀与落盘顺序必须一致。
	persisted := false
	for _, msg := range l.TurnAddedMessages() {
		if msg.Synthetic && strings.Contains(msg.Content.PlainText(), "ReadSession") {
			persisted = true
		}
	}
	if !persisted {
		t.Fatal("reference reminder should be recorded in turn-added messages")
	}
}

func TestReferencedSessionNoteSkippedWithoutTool(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{})
	if _, err := l.ExecuteTurn(context.Background(), "看看 #sess_abc 怎么做的", nil); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	for _, msg := range model.seen[0] {
		if strings.Contains(msg.Content.PlainText(), "ReadSession") {
			t.Fatalf("reminder must not mention a tool that is not registered: %+v", msg)
		}
	}
}

// TestReferencedSessionNoteDoesNotDuplicateUserMessage：提醒排在幂等追加之后，
// 不能把用户消息再发一遍。
func TestReferencedSessionNoteDoesNotDuplicateUserMessage(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	reg := tools.NewRegistry()
	if err := reg.Register(builtin.NewReadSessionTool(nil)); err != nil {
		t.Fatal(err)
	}
	l := NewTurnLoop(reg, model, TurnLoopOptions{})
	history := []types.ModelMessage{{Role: types.RoleUser, Content: types.NewTextContent("看看 #sess_abc")}}
	if _, err := l.ExecuteTurnWithContent(context.Background(), types.NewTextContent("看看 #sess_abc"), history); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	count := 0
	for _, msg := range model.seen[0] {
		if msg.Role == types.RoleUser && !msg.Synthetic && strings.Contains(msg.Content.PlainText(), "#sess_abc") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("user message appears %d times, want 1", count)
	}
}

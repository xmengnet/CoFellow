package loop

import (
	"context"
	"strings"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

type recordingBGModel struct {
	mu       sync.Mutex
	requests [][]types.ModelMessage
	step     int
}

func (m *recordingBGModel) Chat(_ context.Context, messages []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	m.mu.Lock()
	m.requests = append(m.requests, append([]types.ModelMessage(nil), messages...))
	step := m.step
	m.step++
	m.mu.Unlock()
	if step == 0 {
		return &ModelStepResponse{
			ToolCalls: []types.ModelToolCall{
				{ID: "call_bg_1", Name: "dummy_tool", Input: RawJSON(map[string]string{})},
			},
		}, nil
	}
	return &ModelStepResponse{Text: "done"}, nil
}

type fakeBGNotifier struct {
	mu    sync.Mutex
	calls int
	notes []string
}

func (f *fakeBGNotifier) DrainBackgroundNotifications(_, _ string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.calls == 1 {
		return f.notes
	}
	return nil
}

func (f *fakeBGNotifier) HasPendingBackgroundNotifications(_ string) bool {
	return false
}

func TestTurnLoop_InjectsBackgroundTaskNotification(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&dummyTool{})

	model := &recordingBGModel{}
	notifier := &fakeBGNotifier{notes: []string{
		"<task-notification>\n<task-id>bg_1</task-id>\n<status>completed</status>\n</task-notification>",
	}}
	tl := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 5, BackgroundTasks: notifier})

	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	history, err := tl.ExecuteTurn(ctx, "run the command in the background", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}

	model.mu.Lock()
	requests := append([][]types.ModelMessage(nil), model.requests...)
	model.mu.Unlock()
	if len(requests) < 2 {
		t.Fatalf("got %d model requests, want at least 2", len(requests))
	}

	found := false
	for _, msg := range requests[1] {
		if strings.Contains(msg.Content.PlainText(), "<task-notification>") {
			found = true
			if !msg.Synthetic {
				t.Error("background notification should be marked synthetic so it is not rendered as a user bubble")
			}
		}
	}
	if !found {
		t.Fatalf("second model request does not contain the background notification: %+v", requests[1])
	}

	foundInHistory := false
	for _, msg := range history {
		if strings.Contains(msg.Content.PlainText(), "<task-id>bg_1</task-id>") {
			foundInHistory = true
			break
		}
	}
	if !foundInHistory {
		t.Fatal("background notification was not persisted into the turn history")
	}
}

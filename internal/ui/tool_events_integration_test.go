package ui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// fakeToolModel 第一次返回 write 工具调用，第二次返回终结文本。
type fakeToolModel struct {
	calls  int
	target string
}

func (m *fakeToolModel) Chat(ctx context.Context, msgs []types.ModelMessage, defs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.calls++
	if m.calls == 1 {
		args, _ := json.Marshal(map[string]string{"file_path": m.target, "content": "hello"})
		return &loop.ModelStepResponse{
			ToolCalls: []types.ModelToolCall{{ID: "call_live_1", Name: "write", Input: args}},
		}, nil
	}
	return &loop.ModelStepResponse{Text: "finished"}, nil
}

// TestToolCardsAppearFromLoopEvents 覆盖「工具卡实时生成 + 轮末不重复」的完整链路：
// loop 的 OnToolStart/OnToolEnd 回调 → ChatApp.AppendToolStart/AppendToolEnd →
// 轮次结束后 chat.go 的历史回填按 ToolCallID 合并。
//
// 这条链路之前是不存在的：工具卡只在整轮结束后一次性补画，且全部标记 completed。
func TestToolCardsAppearFromLoopEvents(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "note.txt")

	reg := tools.NewRegistry()
	if err := reg.Register(&builtin.WriteTool{Root: dir}); err != nil {
		t.Fatalf("register write tool: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.Runner = loop.NewTurnLoop(reg, &fakeToolModel{target: target}, loop.TurnLoopOptions{
		MaxSteps: 3,
		OnToolStart: func(ev loop.ToolEvent) {
			app.AppendToolStart(ev.CallID, ev.Name, ev.Input)
		},
		OnToolEnd: func(ev loop.ToolEvent) {
			app.AppendToolEnd(ev.CallID, ev.Name, ev.Output, ev.Err != nil)
		},
	})

	app.SubmitPrompt("write a note")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		enoughMessages := len(app.Messages) >= 2
		app.mu.Unlock()
		// IsStreamingSnapshot 自带锁，不能套在 app.mu 里调用。
		if !app.IsStreamingSnapshot() && enoughMessages {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	app.mu.Lock()
	defer app.mu.Unlock()

	if len(app.Messages) < 2 {
		t.Fatalf("want user + assistant message, got %d", len(app.Messages))
	}
	assistant := app.Messages[1]
	if len(assistant.Tools) != 1 {
		t.Fatalf("want exactly 1 tool card (real-time event merged with turn-end backfill), got %d", len(assistant.Tools))
	}
	card := assistant.Tools[0]
	if card.ToolCallID != "call_live_1" || card.ToolName != "write" {
		t.Errorf("card identity = %q/%q, want call_live_1/write", card.ToolCallID, card.ToolName)
	}
	if card.State != types.ToolStateCompleted {
		t.Errorf("card state = %q, want completed", card.State)
	}
	if card.Output == "" {
		t.Error("card should carry tool output after the turn")
	}
}

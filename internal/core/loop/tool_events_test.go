package loop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
	"zcode-go/internal/tools/builtin"
)

// TestTurnLoop_EmitsToolLifecycleEvents 验证工具生命周期回调：
//  1. 每个 ToolCall 在真正执行前先发 start，执行后发 end；
//  2. end 能拿到输出与错误标记，顺序与调用一一对应；
//  3. 没有工具调用的轮次不会凭空产生事件。
//
// 背景：UI 之前只能在整轮结束后从历史回填工具卡，执行期间完全不可见；
// loop 新增的 OnToolStart/OnToolEnd 是这条链路的唯一事件源头。
func TestTurnLoop_EmitsToolLifecycleEvents(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-loop-events-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	target := filepath.Join(tmpDir, "note.txt")

	reg := tools.NewRegistry()
	_ = reg.Register(&builtin.WriteTool{})

	mock := &mockModelClient{
		steps: []*ModelStepResponse{
			{
				ToolCalls: []types.ModelToolCall{
					{
						ID:   "call_write_note",
						Name: "write",
						Input: RawJSON(map[string]string{
							"file_path": target,
							"content":   "hello tool events",
						}),
					},
				},
			},
			{Text: "done"},
		},
	}

	var mu sync.Mutex
	var events []string
	record := func(s string) {
		mu.Lock()
		events = append(events, s)
		mu.Unlock()
	}

	l := NewTurnLoop(reg, mock, TurnLoopOptions{
		MaxSteps: 5,
		OnToolStart: func(ev ToolEvent) {
			record("start:" + ev.CallID + ":" + ev.Name)
		},
		OnToolEnd: func(ev ToolEvent) {
			failed := "false"
			if ev.Err != nil {
				failed = "true"
			}
			record("end:" + ev.CallID + ":failed=" + failed + ":hasOutput=" + boolWord(ev.Output != ""))
		},
	})

	if _, err := l.ExecuteTurn(context.Background(), "write a note", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	if len(events) != 2 {
		t.Fatalf("want exactly 2 lifecycle events, got %d: %v", len(events), events)
	}
	if events[0] != "start:call_write_note:write" {
		t.Errorf("first event = %q, want start of call_write_note", events[0])
	}
	if !strings.HasPrefix(events[1], "end:call_write_note:failed=false") {
		t.Errorf("second event = %q, want successful end of call_write_note", events[1])
	}
	if !strings.HasSuffix(events[1], "hasOutput=true") {
		t.Errorf("second event = %q, want write tool output attached", events[1])
	}
}

// TestTurnLoop_NoToolEventsWithoutToolCalls 普通纯文本轮次不应产生工具事件。
func TestTurnLoop_NoToolEventsWithoutToolCalls(t *testing.T) {
	reg := tools.NewRegistry()
	mock := &mockModelClient{steps: []*ModelStepResponse{{Text: "plain answer"}}}

	called := 0
	l := NewTurnLoop(reg, mock, TurnLoopOptions{
		MaxSteps:    3,
		OnToolStart: func(ToolEvent) { called++ },
		OnToolEnd:   func(ToolEvent) { called++ },
	})

	if _, err := l.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	if called != 0 {
		t.Errorf("want no tool events, got %d", called)
	}
}

func boolWord(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

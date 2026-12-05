package subagent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归 P1-1：运行中 SendMessage 必须以「引导」方式投递给当前轮，
// 而不是直接报 busy。语义对齐原版 message-steering.ts（delivery: guide）：
// 正文在下一个模型步开始前追加进历史，不开启新的子代理轮次。

// steerHarnessModel 让第一步悬挂在模型调用里，测试据此在「运行中」投递引导。
type steerHarnessModel struct {
	firstStarted chan struct{}
	releaseFirst chan struct{}
	// seen 收到第二步看到的用户消息（含引导），只发一次。
	seen chan []string

	mu    sync.Mutex
	calls int
}

func (m *steerHarnessModel) Chat(ctx context.Context, msgs []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	m.calls++
	call := m.calls
	m.mu.Unlock()

	if call == 1 {
		close(m.firstStarted)
		select {
		case <-m.releaseFirst:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		// 返回一个工具调用，迫使循环进入第二步（steer 在第二步开始前消费）。
		return &loop.ModelStepResponse{ToolCalls: []types.ModelToolCall{{
			ID:    "call_1",
			Name:  "read",
			Input: json.RawMessage(`{"file_path":"x"}`),
		}}}, nil
	}

	var users []string
	for _, msg := range msgs {
		if msg.Role == types.RoleUser {
			users = append(users, msg.Content.PlainText())
		}
	}
	select {
	case m.seen <- users:
	default:
	}
	return &loop.ModelStepResponse{Text: "done after steer"}, nil
}

// TestSendMessage_SteersRunningSubagent 验证运行中投递不报错、不新开轮次，
// 且消息在下一个模型步之前进入子代理历史。
func TestSendMessage_SteersRunningSubagent(t *testing.T) {
	base := tools.NewRegistry()
	_ = base.Register(namedTool{name: "read"})

	model := &steerHarnessModel{
		firstStarted: make(chan struct{}),
		releaseFirst: make(chan struct{}),
		seen:         make(chan []string, 1),
	}
	mgr := NewManager(base, model)

	steered := make(chan string, 4)
	mgr.AddSink(func(ev SubagentEvent) {
		if ev.Kind == EventSteered {
			steered <- ev.Text
		}
	})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:     "steer target",
		Prompt:          "start",
		RunInBackground: true,
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	select {
	case <-model.firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("subagent never reached the model")
	}

	ack, err := mgr.SendMessage(context.Background(), inst.ID, "改用方案 B")
	if err != nil {
		t.Fatalf("running SendMessage must steer instead of erroring: %v", err)
	}
	if !strings.Contains(ack, "delivered") {
		t.Fatalf("ack should say the message was delivered: %q", ack)
	}
	select {
	case got := <-steered:
		if got != "改用方案 B" {
			t.Fatalf("steer event text = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no EventSteered emitted for a running instance")
	}

	close(model.releaseFirst)

	select {
	case users := <-model.seen:
		joined := strings.Join(users, "\n")
		if !strings.Contains(joined, "改用方案 B") {
			t.Fatalf("steer did not reach the next model step: %v", users)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("subagent never reached its second step")
	}

	select {
	case <-inst.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("subagent did not finish")
	}

	// 引导消息必须作为用户消息进入子代理历史（续跑/落盘都依赖它）。
	inst.mu.RLock()
	history := append([]types.ModelMessage(nil), inst.History...)
	inst.mu.RUnlock()
	found := false
	for _, msg := range history {
		if msg.Role == types.RoleUser && strings.Contains(msg.Content.PlainText(), "改用方案 B") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("steer message missing from final history: %+v", history)
	}
}

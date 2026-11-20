package ui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"zcode-go/internal/config"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
	"zcode-go/internal/tools"
	"zcode-go/internal/tools/builtin"
)

// 本文件回归 parity spec P1-4 的 UI 侧闭环：「用户停止」后部分历史必须落盘。
//
// 修复前：错误分支只在 err == nil 时写回 Messages，点「停止」后 UI 上看到的半轮输出
// 在切走会话后就消失；下一条用户消息还会带着悬空 ToolCall 发给模型。

// slowModel 先返回一次 write 调用（进入工具执行），再在下一步阻塞直到 ctx 取消。
type slowModel struct {
	target string
	step   int
}

func (m *slowModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.step++
	if m.step == 1 {
		args, _ := json.Marshal(map[string]string{"file_path": m.target, "content": "partial"})
		return &loop.ModelStepResponse{
			Text:      "我先写一个文件…",
			ToolCalls: []types.ModelToolCall{{ID: "interrupt_call", Name: "write", Input: args}},
		}, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestInterruptedTurnPersistsPartialHistory 验证中断轮次落盘 + 追加中断标记。
func TestInterruptedTurnPersistsPartialHistory(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	dir := t.TempDir()
	target := dir + "/partial.txt"
	reg := tools.NewRegistry()
	_ = reg.Register(&builtin.WriteTool{Root: dir})

	turnLoop := loop.NewTurnLoop(reg, &slowModel{target: target}, loop.TurnLoopOptions{MaxSteps: 3})

	app := NewChatApp(turnLoop, sessStore, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.SubmitPrompt("开始写文件")

	// 等工具卡进入 Completed：那时 ToolResult 已经写进历史，
	// 再停止才能验证「中断后历史闭合」而不是「取消在工具前」。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		var completed bool
		if app.activeAssistMsg != nil {
			for _, tool := range app.activeAssistMsg.Tools {
				if tool.State == types.ToolStateCompleted {
					completed = true
				}
			}
		}
		app.mu.Unlock()
		// IsStreamingSnapshot 自带锁，不能套在 app.mu 里调用。
		if app.IsStreamingSnapshot() && completed {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	app.StopCurrentTurn()

	app.mu.Lock()
	sessionID := app.CurrentSession.ID
	app.mu.Unlock()

	// 等落盘完成。不能用 !app.IsStreaming 判断：StopCurrentTurn 会立刻清掉该标志，
	// 执行协程的 defer 之后才 SaveSession，那样会读到尚未落盘的旧数据。
	var loaded *session.Session
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s, loadErr := sessStore.LoadSession(sessionID)
		if loadErr == nil && s != nil && len(s.Messages) > 1 {
			loaded = s
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if loaded == nil {
		t.Fatal("interrupted turn was never persisted to the session store")
	}
	var sawAssistant, sawToolResult, sawNotice bool
	for _, m := range loaded.Messages {
		switch m.Role {
		case types.RoleAssistant:
			if len(m.ToolCalls) > 0 {
				sawAssistant = true
			}
		case types.RoleTool:
			if m.ToolCallID == "interrupt_call" {
				sawToolResult = true
			}
		case types.RoleUser:
			if strings.Contains(m.Content.Text, "[Request interrupted by user]") {
				sawNotice = true
			}
		}
	}

	if !sawAssistant {
		t.Error("interrupted turn lost the assistant message carrying tool calls")
	}
	if !sawToolResult {
		t.Error("interrupted turn left a dangling ToolCall (no ToolResult persisted)")
	}
	if !sawNotice {
		t.Error("interrupted turn should append the interruption notice for the model")
	}
}

// TestInterruptedTurnKeepsVisibleText 验证半轮正文不被错误卡清空。
func TestInterruptedTurnKeepsVisibleText(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	dir := t.TempDir()
	reg := tools.NewRegistry()
	_ = reg.Register(&builtin.WriteTool{Root: dir})

	turnLoop := loop.NewTurnLoop(reg, &slowModel{target: dir + "/x.txt"}, loop.TurnLoopOptions{MaxSteps: 3})
	app := NewChatApp(turnLoop, sessStore, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.SubmitPrompt("开始写文件")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		hasTools := app.activeAssistMsg != nil && len(app.activeAssistMsg.Tools) > 0
		app.mu.Unlock()
		// IsStreamingSnapshot 自带锁，不能套在 app.mu 里调用。
		if app.IsStreamingSnapshot() && hasTools {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	app.StopCurrentTurn()
	time.Sleep(200 * time.Millisecond)

	app.mu.Lock()
	defer app.mu.Unlock()
	var assistant *ChatMessageItem
	for _, m := range app.Messages {
		if m.Role == types.RoleAssistant {
			assistant = m
		}
	}
	if assistant == nil {
		t.Fatal("assistant message missing after interrupt")
	}
	if !strings.Contains(assistant.Text, "我先写一个文件") {
		t.Errorf("partial text was cleared on interrupt: %q", assistant.Text)
	}
}

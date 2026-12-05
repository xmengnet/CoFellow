package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件回归 kernel-ui-decoupling-spec.md §3 的核心缺陷：
// 后台轮次（定时/闲时）曾经把正文串进当前对话。
//
// 旧机制：父轮正文的判据是 ctx 上的布尔标记，而 TurnLoop 在 client.Chat 前
// 统一打这个标记；后台轮次复用的又是同一个 ModelClient 与同一组
// StreamHandler 回调，于是它的流式正文被 AppendTextStream 追加到
// activeAssistMsg——用户在聊天里凭空看到后台任务的输出。
//
// 新机制：正文归属由 ctx 里的 TurnSink 决定。后台轮次的事件只带自己的
// SessionID，UI 按会话路由，因此不会写进用户正在看的对话。

// collectSink 记录收到的所有事件，用来断言「串台」。
type collectSink struct {
	mu     sync.Mutex
	events []types.TurnEvent
}

func (s *collectSink) Emit(ev types.TurnEvent) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
}

func (s *collectSink) texts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, ev := range s.events {
		if ev.Kind != types.EventText {
			continue
		}
		var p types.DeltaPayload
		if ev.DecodePayload(&p) == nil {
			out = append(out, p.Text)
		}
	}
	return out
}

// count 返回收到的事件数（内部加锁，调用方不要在外面持锁）。
func (s *collectSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.events)
}

// TestDetachedTurnDoesNotLeakIntoInteractiveSink 是本次改造的核心回归：
// 主轮装 sink，同时执行一个后台轮次（与定时任务同一条执行器构造路径），
// 断言后台轮次的正文一个字节都没进主轮 sink。
func TestDetachedTurnDoesNotLeakIntoInteractiveSink(t *testing.T) {
	rt := newTestRuntime(t)
	workspaceRoot := t.TempDir()

	// 主轮：sink 绑定在它的 ctx 上，模拟 UI 的提交路径。
	interactiveSink := &collectSink{}
	interactiveCtx := types.WithTurnSink(context.Background(), &types.SeqSink{
		SessionID: "sess_interactive",
		Next:      interactiveSink,
	})

	// 后台轮次：复用同一个 Runtime（因而同一个 ModelClient 与 handler），
	// 但走隔离 runner，且 ctx 上没有交互 sink。
	detachedSession, err := rt.SessStore.CreateSessionWithProject(workspaceRoot, "detached", "", "")
	if err != nil {
		t.Fatalf("failed to create detached session: %v", err)
	}
	runner, err := rt.newAutomationRunner(
		detachedSession.ID, workspaceRoot, "yolo", nil, automationTurnDenylist,
	)
	if err != nil {
		t.Fatalf("build detached runner: %v", err)
	}
	prompt := "detached body should stay silent"
	if _, err := rt.executeThroughService(context.Background(), detachedSession.ID, prompt, agentservice.Submission{
		SessionID:      detachedSession.ID,
		Content:        types.NewTextContent(prompt),
		DisplayText:    prompt,
		Channel:        "automation",
		AutomationID:   "auto_test",
		RunnerOverride: runner,
	}); err != nil {
		t.Fatalf("detached turn failed: %v", err)
	}

	// 主轮自己跑一轮，确认 sink 通道本身是通的（否则这条断言没有意义）。
	if _, err := rt.TurnLoop.ExecuteTurn(interactiveCtx, "hello from interactive", nil); err != nil {
		t.Fatalf("interactive turn failed: %v", err)
	}

	for _, text := range interactiveSink.texts() {
		if text == "" {
			continue
		}
		// 只要出现后台轮次的痕迹就说明串台回来了。
		if containsDetachedMarker(text) {
			t.Fatalf("detached turn leaked into interactive sink: %q", text)
		}
	}

	// 主轮必须真的收到过事件，否则上面的断言是空转。
	if interactiveSink.count() == 0 {
		t.Fatal("interactive sink received no events at all; the leak check would be vacuous")
	}
}

// containsDetachedMarker 判断一段正文是否来自后台轮次。
// 使用两个来源：任务标题与提示词，避免依赖模型的具体措辞。
func containsDetachedMarker(text string) bool {
	for _, marker := range []string{"detached body should stay silent", "leak check"} {
		if marker != "" && strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

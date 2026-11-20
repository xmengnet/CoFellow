package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"zcode-go/internal/core/types"
)

// 本文件回归 kernel-ui-decoupling-spec.md §3 的核心缺陷：
// 定时/闲时任务（detached 轮次）曾经把正文串进当前对话。
//
// 旧机制：父轮正文的判据是 ctx 上的布尔标记，而 TurnLoop 在 client.Chat 前
// 统一打这个标记；detached 轮次复用的又是同一个 ModelClient 与同一组
// StreamHandler 回调，于是它的流式正文被 AppendTextStream 追加到
// activeAssistMsg——用户在聊天里凭空看到定时任务的输出。
//
// 新机制：正文归属由 ctx 里的 TurnSink 决定。adapter 只给交互轮次装 sink，
// detached 轮次的 ctx 没有 sink，事件根本不产生。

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
// 主轮装 sink，同时执行一个 detached 轮次（与定时任务同一条 executeDetachedTurn 路径），
// 断言 detached 的正文一个字节都没进主轮 sink。
//
// 刻意直接调 executeDetachedTurn 而不是经 Scheduler.Trigger：
// 要回归的是「流归属」，而 Scheduler 路径带一组既有竞态
// （known-issues-2026-11-19.md §2，HEAD 上同样失败），
// 混进来会让本用例的失败无法归因。
func TestDetachedTurnDoesNotLeakIntoInteractiveSink(t *testing.T) {
	rt := newTestRuntime(t)
	workspaceRoot := t.TempDir()

	// 主轮：sink 绑定在它的 ctx 上，模拟 UI 的提交路径。
	interactiveSink := &collectSink{}
	interactiveCtx := types.WithTurnSink(context.Background(), &types.SeqSink{
		SessionID: "sess_interactive",
		Next:      interactiveSink,
	})

	// detached 轮次：复用同一个 Runtime（因而同一个 ModelClient 与 handler），
	// 但 ctx 上没有 sink——这正是定时/闲时任务的真实路径。
	detachedSession, err := rt.SessStore.CreateSessionWithProject(workspaceRoot, "detached", "", "")
	if err != nil {
		t.Fatalf("failed to create detached session: %v", err)
	}
	if _, err := rt.executeDetachedTurn(context.Background(), detachedSession,
		"detached body should stay silent", "yolo"); err != nil {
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
		// 只要出现 detached 轮次的痕迹就说明串台回来了。
		if containsDetachedMarker(text) {
			t.Fatalf("detached turn leaked into interactive sink: %q", text)
		}
	}

	// 主轮必须真的收到过事件，否则上面的断言是空转。
	if interactiveSink.count() == 0 {
		t.Fatal("interactive sink received no events at all; the leak check would be vacuous")
	}
}

// containsDetachedMarker 判断一段正文是否来自自动化轮次。
// 使用两个来源：任务标题与提示词，避免依赖模型的具体措辞。
func containsDetachedMarker(text string) bool {
	for _, marker := range []string{"detached body should stay silent", "leak check"} {
		if marker != "" && strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

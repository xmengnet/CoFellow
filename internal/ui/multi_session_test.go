package ui

import (
	"encoding/json"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 本文件回归多会话并行的 UI 侧契约：
// 一个会话的流式增量/工具事件只能写进它自己的那条 assistant 消息。
//
// 改造前 activeAssistMsg 是单槽：A 跑着时切到 B，A 的正文会画到 B 上。
// 现在按 sessionID 路由（activeAssist map）。

func newTwoSessionApp(t *testing.T) (*ChatApp, *session.Session, *session.Session) {
	t.Helper()
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	a, _ := store.CreateSession(t.TempDir(), "会话 A")
	b, _ := store.CreateSession(t.TempDir(), "会话 B")
	return app, a, b
}

// 两个会话各自的增量必须落到各自的 assistant 消息。
func TestStreamDeltasRoutePerSession(t *testing.T) {
	app, sessA, sessB := newTwoSessionApp(t)

	msgA := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	msgB := &ChatMessageItem{ID: 2, Role: types.RoleAssistant}

	app.mu.Lock()
	app.CurrentSession = sessA
	app.setActiveAssistLocked(sessA.ID, msgA)
	app.setActiveAssistLocked(sessB.ID, msgB)
	app.mu.Unlock()

	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessA.ID, Kind: types.EventText,
		Payload: mustPayload(t, types.DeltaPayload{Text: "A 的正文"}),
	})
	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessB.ID, Kind: types.EventText,
		Payload: mustPayload(t, types.DeltaPayload{Text: "B 的正文"}),
	})

	if msgA.Text != "A 的正文" {
		t.Fatalf("A message got %q", msgA.Text)
	}
	if msgB.Text != "B 的正文" {
		t.Fatalf("B message got %q", msgB.Text)
	}
}

// 切走会话后，原会话的增量仍写回它自己的消息（用户切回来能看到完整内容）。
func TestStreamKeepsWritingAfterSessionSwitch(t *testing.T) {
	app, sessA, sessB := newTwoSessionApp(t)

	msgA := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	app.mu.Lock()
	app.CurrentSession = sessB // 用户当前在看 B
	app.setActiveAssistLocked(sessA.ID, msgA)
	app.mu.Unlock()

	// A 的后台轮次继续产出
	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessA.ID, Kind: types.EventText,
		Payload: mustPayload(t, types.DeltaPayload{Text: "后台继续"}),
	})

	if msgA.Text != "后台继续" {
		t.Fatalf("background session output lost: %q", msgA.Text)
	}
}

// 工具事件同样按会话路由。
func TestToolEventsRoutePerSession(t *testing.T) {
	app, sessA, sessB := newTwoSessionApp(t)

	msgA := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	msgB := &ChatMessageItem{ID: 2, Role: types.RoleAssistant}
	app.mu.Lock()
	app.setActiveAssistLocked(sessA.ID, msgA)
	app.setActiveAssistLocked(sessB.ID, msgB)
	app.mu.Unlock()

	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessA.ID, Kind: types.EventToolStart,
		Payload: mustPayload(t, types.ToolStartPayload{CallID: "c1", Name: "read"}),
	})
	app.applyTurnEvent(types.TurnEvent{
		SessionID: sessB.ID, Kind: types.EventToolStart,
		Payload: mustPayload(t, types.ToolStartPayload{CallID: "c2", Name: "write"}),
	})

	if findToolItem(msgA, "c1") == nil {
		t.Fatal("A should own tool c1")
	}
	if findToolItem(msgA, "c2") != nil {
		t.Fatal("tool c2 belongs to B, must not appear in A")
	}
	if findToolItem(msgB, "c2") == nil {
		t.Fatal("B should own tool c2")
	}
	if findToolItem(msgB, "c1") != nil {
		t.Fatal("tool c1 belongs to A, must not appear in B")
	}
}

func mustPayload(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return raw
}

// 会话回收时清掉它的活跃消息，避免 map 随会话数增长。
func TestActiveAssistClearedOnSessionClose(t *testing.T) {
	app, sessA, _ := newTwoSessionApp(t)

	msgA := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	app.mu.Lock()
	app.setActiveAssistLocked(sessA.ID, msgA)
	app.setActiveAssistLocked(sessA.ID, nil)
	_, still := app.activeAssist[sessA.ID]
	app.mu.Unlock()

	if still {
		t.Fatal("active assist should be removed when cleared")
	}
}

// 并发写入不同会话不能触发竞态（-race 下验证）。
func TestConcurrentSessionWritesAreSafe(t *testing.T) {
	app, sessA, sessB := newTwoSessionApp(t)

	msgA := &ChatMessageItem{ID: 1, Role: types.RoleAssistant}
	msgB := &ChatMessageItem{ID: 2, Role: types.RoleAssistant}
	app.mu.Lock()
	app.setActiveAssistLocked(sessA.ID, msgA)
	app.setActiveAssistLocked(sessB.ID, msgB)
	app.mu.Unlock()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			app.AppendTextStreamFor(sessA.ID, "a")
		}()
		go func() {
			defer wg.Done()
			app.AppendTextStreamFor(sessB.ID, "b")
		}()
	}
	wg.Wait()

	if len(msgA.Text) != 20 || len(msgB.Text) != 20 {
		t.Fatalf("unexpected lengths: A=%d B=%d", len(msgA.Text), len(msgB.Text))
	}
}

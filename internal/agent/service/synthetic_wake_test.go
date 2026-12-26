package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
)

// stubSubagentSource 是后台子代理通知来源的测试桩。
type stubSubagentSource struct {
	mu    sync.Mutex
	notes map[string][]string
}

func newStubSubagentSource() *stubSubagentSource {
	return &stubSubagentSource{notes: make(map[string][]string)}
}

func (s *stubSubagentSource) add(sessionID, note string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes[sessionID] = append(s.notes[sessionID], note)
}

func (s *stubSubagentSource) DrainSubagentNotifications(sessionID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	notes := s.notes[sessionID]
	delete(s.notes, sessionID)
	return append([]string(nil), notes...)
}

func (s *stubSubagentSource) HasPendingSubagentNotifications(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.notes[sessionID]) > 0
}

// DrainBackgroundNotifications / HasPendingBackgroundNotifications 实现
// BackgroundWakeSource：空闲唤醒统一走组合源接口，测试桩同源转发。
func (s *stubSubagentSource) DrainBackgroundNotifications(sessionID, _ string) []string {
	return s.DrainSubagentNotifications(sessionID)
}

func (s *stubSubagentSource) HasPendingBackgroundNotifications(sessionID string) bool {
	return s.HasPendingSubagentNotifications(sessionID)
}

// waitSeatIdle 等会话 seat 回到 idle（最多 3 秒）。
func waitSeatIdle(t *testing.T, svc *Service, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if seat := svc.Seats().Get(sessionID); seat != nil && seat.State() == agentsession.SeatIdle {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("seat %q did not become idle", sessionID)
}

// 空闲会话收到子代理完成通知时，应以合成轮次唤醒并把通知交给模型。
func TestWakeWithSubagentNotificationsStartsSyntheticTurn(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)
	src := newStubSubagentSource()
	svc.SetSubagentNotifications(src)
	svc.SetBackgroundWakeSource(src)

	const note = "<task-notification><status>completed</status><result>child done</result></task-notification>"
	src.add("sess_wake", note)

	svc.WakeWithSubagentNotifications("sess_wake")
	waitStart(t, runner, 1)
	waitSeatIdle(t, svc, "sess_wake")

	if got := runner.lastContentText(); !strings.Contains(got, note) {
		t.Fatalf("synthetic turn content = %q, want notification", got)
	}
	if !strings.Contains(runner.lastContentText(), note) {
		t.Fatal("notification was not delivered to the model")
	}

	sess := svc.loadSession("sess_wake")
	var synthetic *string
	for i := range sess.Messages {
		msg := sess.Messages[i]
		if msg.Role == "user" && msg.Synthetic {
			text := msg.Content.PlainText()
			synthetic = &text
		}
	}
	if synthetic == nil || !strings.Contains(*synthetic, "child done") {
		t.Fatalf("session history missing synthetic notification: %+v", sess.Messages)
	}
	if src.HasPendingSubagentNotifications("sess_wake") {
		t.Fatal("notification should be drained when the synthetic turn starts")
	}
}

// 父会话正忙时不能插队起合成轮次；通知留到轮次收尾后的空闲唤醒。
func TestWakeWithSubagentNotificationsWaitsForBusySession(t *testing.T) {
	runner := &stubRunner{gate: make(chan struct{})}
	svc := newTestService(runner)
	src := newStubSubagentSource()
	svc.SetSubagentNotifications(src)
	svc.SetBackgroundWakeSource(src)

	if _, err := svc.Submit(context.Background(), newSub("sess_busy", "user work")); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	waitStart(t, runner, 1)

	const note = "<task-notification><result>late result</result></task-notification>"
	src.add("sess_busy", note)
	svc.WakeWithSubagentNotifications("sess_busy")

	time.Sleep(60 * time.Millisecond)
	if got := runner.startCount(); got != 1 {
		t.Fatalf("busy session started %d turns, want 1 before the running turn finishes", got)
	}
	if !src.HasPendingSubagentNotifications("sess_busy") {
		t.Fatal("notification must stay queued while the session is busy")
	}

	// 放行第一轮：收尾后的空闲唤醒应该自动起第二轮并投递通知。
	close(runner.gate)
	waitStart(t, runner, 2)
	waitSeatIdle(t, svc, "sess_busy")

	if got := runner.lastContentText(); !strings.Contains(got, note) {
		t.Fatalf("second turn content = %q, want queued notification", got)
	}
}

// 没有待投递通知时不能被 empty wake 凭空起一轮。
func TestWakeWithSubagentNotificationsNoPendingIsNoop(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)
	svc.SetSubagentNotifications(newStubSubagentSource())
	svc.SetBackgroundWakeSource(newStubSubagentSource())

	svc.WakeWithSubagentNotifications("sess_empty")
	time.Sleep(50 * time.Millisecond)
	if got := runner.startCount(); got != 0 {
		t.Fatalf("empty wake started %d turns, want 0", got)
	}
}

// 合成唤醒轮落盘的 user 消息必须带 WakeTurn=true（独立轮次边界标记），
// 普通用户提问不带，避免水合时把唤醒轮并进上一轮并重算上一轮工时。
func TestWakeWithSubagentNotificationsMarksWakeTurnMessage(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)
	src := newStubSubagentSource()
	svc.SetSubagentNotifications(src)
	svc.SetBackgroundWakeSource(src)

	// 先造一条真实用户消息历史（模拟上一轮已完成）
	seed := svc.loadSession("sess_wake_mark")
	seed.Messages = append(seed.Messages, types.ModelMessage{
		Role:      types.RoleUser,
		Content:   types.NewTextContent("先跑一轮"),
		CreatedAt: time.Now(),
	})

	const note = "<task-notification><status>completed</status><result>child done</result></task-notification>"
	src.add("sess_wake_mark", note)
	svc.WakeWithSubagentNotifications("sess_wake_mark")
	waitStart(t, runner, 1)
	waitSeatIdle(t, svc, "sess_wake_mark")

	sess := svc.loadSession("sess_wake_mark")
	var wakeCount, plainCount int
	for _, m := range sess.Messages {
		if m.Role != types.RoleUser {
			continue
		}
		if m.Synthetic && m.WakeTurn {
			wakeCount++
		} else if !m.Synthetic {
			plainCount++
			if m.WakeTurn {
				t.Fatal("non-synthetic user message must not have WakeTurn")
			}
		}
	}
	if wakeCount != 1 || plainCount != 1 {
		t.Fatalf("want 1 wakeTurn message and 1 plain user message, got wake=%d plain=%d (msgs=%+v)", wakeCount, plainCount, sess.Messages)
	}
}

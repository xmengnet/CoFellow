package ui

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestCompactionNoticeAppearsInConversation：压缩事件必须让用户在对话流里看到。
func TestCompactionNoticeAppearsInConversation(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_a"}

	app.AppendCompactionNoticeFor("sess_a", types.ContextCompactedPayload{
		Trigger: "auto", PreTokens: 120000, PostTokens: 40000,
	})

	found := false
	for _, m := range app.Messages {
		if m.Notice != "" {
			found = true
			if !strings.Contains(m.Notice, "压缩") {
				t.Fatalf("notice should explain compaction, got %q", m.Notice)
			}
			if m.Role != types.RoleSystem {
				t.Fatalf("notice must not be a user bubble, got role %s", m.Role)
			}
		}
	}
	if !found {
		t.Fatalf("compaction notice missing from conversation")
	}
	// 提示不能写进 transcript，否则会被模型当成历史。
	if len(app.CurrentSession.Messages) != 0 {
		t.Fatalf("notice leaked into transcript: %d", len(app.CurrentSession.Messages))
	}
}

// TestCompactionNoticeNotShownInOtherSession：多会话并行时不能串台。
func TestCompactionNoticeNotShownInOtherSession(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_b"}

	app.AppendCompactionNoticeFor("sess_a", types.ContextCompactedPayload{Trigger: "auto"})

	for _, m := range app.Messages {
		if m.Notice != "" {
			t.Fatalf("notice for another session must not be rendered")
		}
	}
	if len(app.pendingCompactionNotices["sess_a"]) != 1 {
		t.Fatalf("notice should be buffered for sess_a, got %v", app.pendingCompactionNotices)
	}
}

// TestDrainPendingCompactionNoticeOnSwitch：切回会话时补显示错过的提示。
func TestDrainPendingCompactionNoticeOnSwitch(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_b"}
	app.AppendCompactionNoticeFor("sess_a", types.ContextCompactedPayload{Trigger: "reactive"})

	app.mu.Lock()
	app.CurrentSession = &session.Session{ID: "sess_a"}
	app.drainPendingCompactionNotices("sess_a")
	app.mu.Unlock()
	found := false
	for _, m := range app.Messages {
		if m.Notice != "" && strings.Contains(m.Notice, "重试") {
			found = true
		}
	}
	if !found {
		t.Fatalf("buffered reactive notice not shown after switching back")
	}
}

// TestCompactionNoticeNotShownInDraft：草稿态（新任务）不属于任何会话，
// 别的会话的压缩提示必须缓存，不能插进空白新任务的对话流。
func TestCompactionNoticeNotShownInDraft(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.enterDraft("", "", t.TempDir())

	app.AppendCompactionNoticeFor("sess_a", types.ContextCompactedPayload{Trigger: "auto"})

	if len(app.Messages) != 0 {
		t.Fatalf("draft view must not render another session's compaction notice: %+v", app.Messages)
	}
	if len(app.pendingCompactionNotices["sess_a"]) != 1 {
		t.Fatalf("notice should be buffered for sess_a, got %v", app.pendingCompactionNotices)
	}
}

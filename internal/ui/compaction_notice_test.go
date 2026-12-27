package ui

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestCompactingNoticeStartedThenCompleted：手动压缩的 started 行必须立即出现，
// completed 按 operationId 原地替换，不能堆出两行。
func TestCompactingNoticeStartedThenCompleted(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_a"}

	app.AppendCompactingNoticeFor("sess_a", types.ContextCompactingPayload{
		OperationID: "op1",
		Status:      types.ContextCompactingStarted,
		Trigger:     "manual",
	})
	if len(app.Messages) != 1 {
		t.Fatalf("started notice rows = %d, want 1", len(app.Messages))
	}
	if app.Messages[0].NoticeStatus != string(types.ContextCompactingStarted) {
		t.Fatalf("started status = %q", app.Messages[0].NoticeStatus)
	}
	if !strings.Contains(app.Messages[0].Notice, "压缩") {
		t.Fatalf("started notice text = %q", app.Messages[0].Notice)
	}

	app.AppendCompactingNoticeFor("sess_a", types.ContextCompactingPayload{
		OperationID: "op1",
		Status:      types.ContextCompactingCompleted,
		Trigger:     "manual",
		PreTokens:   120000,
		PostTokens:  40000,
	})
	if len(app.Messages) != 1 {
		t.Fatalf("completed must replace in place, rows = %d", len(app.Messages))
	}
	if app.Messages[0].NoticeStatus != string(types.ContextCompactingCompleted) {
		t.Fatalf("completed status = %q", app.Messages[0].NoticeStatus)
	}
	if !app.Messages[0].Done {
		t.Fatal("completed notice must be marked done")
	}
}

// TestCompactionNoticeDedupedAfterCompactingCompleted：context.compacting
// completed 已经原地更新过提示，兼容事件 context.compacted 不能再插一条重复行。
func TestCompactionNoticeDedupedAfterCompactingCompleted(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_a"}

	app.AppendCompactingNoticeFor("sess_a", types.ContextCompactingPayload{
		OperationID: "op1", Status: types.ContextCompactingStarted, Trigger: "auto",
	})
	app.AppendCompactingNoticeFor("sess_a", types.ContextCompactingPayload{
		OperationID: "op1", Status: types.ContextCompactingCompleted, Trigger: "auto",
		PreTokens: 120000, PostTokens: 40000,
	})
	app.AppendCompactionNoticeFor("sess_a", types.ContextCompactedPayload{
		Trigger: "auto", PreTokens: 120000, PostTokens: 40000,
	})

	if len(app.Messages) != 1 {
		t.Fatalf("duplicate compaction notice: rows = %d", len(app.Messages))
	}
}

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

// TestCompactionNoticeBeforeStreamingAnswer 回归用户报障「自动压缩顺序不对」：
// 自动压缩发生在当前轮流式进行中，提示必须插到这条正在生成的 assistant 消息
// **之前**（压缩是为本轮的后续请求腾上下文），而不是压到回答下面。
func TestCompactionNoticeBeforeStreamingAnswer(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_a"}

	streaming := &ChatMessageItem{
		ID:   2,
		Role: types.RoleAssistant,
		Text: "前半段回答",
		Done: false,
	}
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "继续", Done: true},
		streaming,
	}
	app.activeAssist = map[string]*ChatMessageItem{"sess_a": streaming}
	app.activeAssistMsg = streaming

	app.AppendCompactionNoticeFor("sess_a", types.ContextCompactedPayload{
		Trigger: "auto", PreTokens: 120000, PostTokens: 40000,
	})

	if len(app.Messages) != 3 {
		t.Fatalf("want 3 rows, got %d", len(app.Messages))
	}
	if app.Messages[0].Role != types.RoleUser {
		t.Fatalf("row0 should be user bubble, got %+v", app.Messages[0])
	}
	if app.Messages[1].Notice == "" {
		t.Fatalf("notice should sit right above the streaming answer, got %+v", app.Messages[1])
	}
	if app.Messages[2] != streaming {
		t.Fatalf("streaming answer must stay after the notice: %+v", app.Messages[2])
	}
}

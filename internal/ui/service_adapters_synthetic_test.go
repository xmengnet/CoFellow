package ui

import (
	"strings"
	"testing"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 合成唤醒轮次不能渲染用户气泡：只显示一条状态提示与助手回复。
func TestOnSubmissionStarted_SyntheticSkipsUserBubble(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_synth"}

	const ref = "ref_synth"
	app.onSubmissionStarted("sess_synth", agentservice.Submission{
		SessionID: "sess_synth",
		ClientRef: ref,
		Synthetic: true,
	})

	var sawNotice, sawAssistant bool
	for _, msg := range app.Messages {
		if msg.Role == types.RoleUser {
			t.Fatalf("synthetic turn must not render a user bubble: %+v", msg)
		}
		if msg.Notice != "" && strings.Contains(msg.Notice, "子智能体") {
			sawNotice = true
		}
		if msg.Role == types.RoleAssistant {
			sawAssistant = true
		}
	}
	if !sawNotice {
		t.Fatal("synthetic turn should show a status notice")
	}
	if !sawAssistant {
		t.Fatal("synthetic turn should show an assistant placeholder")
	}
	if pt := app.pendingByRef[ref]; pt == nil || pt.userMsg != nil {
		t.Fatalf("pending turn must not track a user message: %+v", pt)
	}
}

// 合成轮次的助手回复只提取通知之后的内容，不能把上一轮当成本轮起点。
func TestOnSubmissionFinished_SyntheticUsesNotificationAsTurnStart(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_synth"}

	const ref = "ref_synth_finish"
	note := types.NewTextContent("<task-notification><result>child done</result></task-notification>")
	app.onSubmissionStarted("sess_synth", agentservice.Submission{
		SessionID: "sess_synth",
		ClientRef: ref,
		Synthetic: true,
	})

	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("old question")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("old answer")},
		{Role: types.RoleUser, Content: note, Synthetic: true},
		{Role: types.RoleAssistant, Content: types.NewTextContent("new answer")},
	}
	app.onSubmissionFinished("sess_synth", agentservice.Submission{
		SessionID: "sess_synth",
		ClientRef: ref,
		Synthetic: true,
		Content:   note,
	}, agentservice.TurnDone{
		Outcome:      agentsession.TurnOutcome{History: history},
		HistoryAfter: history,
	})

	var assistant *ChatMessageItem
	for _, msg := range app.Messages {
		if msg.Role == types.RoleAssistant {
			assistant = msg
		}
	}
	if assistant == nil {
		t.Fatal("assistant message missing")
	}
	if !assistant.Done {
		t.Fatal("assistant message should be finalized")
	}
	if assistant.Text != "new answer" {
		t.Fatalf("assistant text = %q, want new answer", assistant.Text)
	}
	if assistant.SourceIndex != len(history)-1 {
		t.Fatalf("assistant source index = %d, want %d", assistant.SourceIndex, len(history)-1)
	}
}

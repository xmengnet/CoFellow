package ui

import (
	"strings"
	"testing"
	"time"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 本文件回归「起跑渲染必须按会话路由」：任何不属于当前显示会话的轮次
// 都只能登记展示状态，不能把用户气泡/助手占位追加进当前对话流。
//
// 用户报障的复现路径：在 A 会话排队 → 切到 B → A 上一轮结束、队首自动起跑。
// 这类提交的 Origin 为 nil（用户亲手输入），旧实现把它当成「前台轮次」，
// 于是 A 的排队消息与回答被画进 B。

// 普通提交（Origin=nil）在别的会话起跑：不画行、不改当前视图，但要登记。
func TestOnSubmissionStarted_QueuedTurnDoesNotLeakIntoOtherSession(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_b"}
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleAssistant, Text: "B 的历史", Done: true}}
	app.StatusMessage = "B idle"

	const ref = "ref_queued_a"
	app.onSubmissionStarted("sess_a", agentservice.Submission{
		SessionID:   "sess_a",
		ClientRef:   ref,
		DisplayText: "排队的问题",
	})

	if len(app.Messages) != 1 || app.Messages[0].Text != "B 的历史" {
		t.Fatalf("A 的排队轮次不能画进 B 的对话流: %+v", app.Messages)
	}
	if app.pendingByRef[ref] == nil {
		t.Fatal("后台会话的提交仍要登记 pendingByRef，否则收尾丢失")
	}
	if app.activeAssist["sess_a"] == nil {
		t.Fatal("A 的助手占位必须登记，否则流式增量无处可写")
	}
	if app.activeAssistMsg != nil {
		t.Fatalf("后台轮次不能抢走当前会话的 activeAssistMsg: %+v", app.activeAssistMsg)
	}
	if app.StatusMessage != "B idle" {
		t.Fatalf("后台轮次不能改写当前会话状态: %q", app.StatusMessage)
	}
}

// 草稿态（新任务）同样不是目标会话：排队续发不能落进空白新任务里。
func TestOnSubmissionStarted_QueuedTurnDoesNotLeakIntoDraft(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	app.enterDraft("", "", t.TempDir())
	app.StatusMessage = "Ready"

	app.onSubmissionStarted("sess_a", agentservice.Submission{
		SessionID:   "sess_a",
		ClientRef:   "ref_draft_leak",
		DisplayText: "排队的问题",
	})

	if len(app.Messages) != 0 {
		t.Fatalf("草稿态不能显示别的会话的排队轮次: %+v", app.Messages)
	}
	if app.activeAssistMsg != nil {
		t.Fatal("草稿态不该有活跃助手消息")
	}
	if app.StatusMessage != "Ready" {
		t.Fatalf("草稿态状态被后台轮次改写: %q", app.StatusMessage)
	}
}

// 端到端复现用户报障：A 会话排队 → 切到 B → A 收尾后队首自动起跑。
// B 的对话流里既不能出现排队的用户气泡，也不能出现 A 的回答。
func TestQueueDrain_DoesNotLeakIntoOtherSessionView(t *testing.T) {
	withTempHome(t)
	runner := &gatedQueueRunner{gate: make(chan struct{})}
	app := NewChatApp(runner, nil, nil, nil)
	app.Draft = false

	sessA := &session.Session{ID: "sess_leak_a", Title: "A"}
	sessB := &session.Session{ID: "sess_leak_b", Title: "B"}
	app.mu.Lock()
	app.CurrentSession = sessA
	app.mu.Unlock()
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleAssistant, Text: "A 旧回复", Done: true}}

	// A 第一轮在跑，第二条进入队列。
	app.SubmitPrompt("A 第一轮")
	app.SubmitPrompt("A 排队的一轮")
	if got := len(app.queuedForCurrentLocked()); got != 1 {
		t.Fatalf("expected 1 queued item in A, got %d", got)
	}

	// 用户切到 B（空闲），此时 A 仍在执行。
	app.mu.Lock()
	app.activateSessionLocked(sessB, true)
	app.StatusMessage = "B idle"
	bBefore := len(app.Messages)
	app.mu.Unlock()

	// 放行 A：第一轮收尾后队首自动起跑并完成。
	close(runner.gate)
	waitRunnerText(t, runner, "A 排队的一轮")
	waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.activeAssist["sess_leak_a"] == nil
	})

	app.mu.Lock()
	defer app.mu.Unlock()
	for _, m := range app.Messages[bBefore:] {
		if m.Text != "" && strings.Contains(m.Text, "A 排队的一轮") {
			t.Fatalf("A 的排队消息串进了 B 的对话流: role=%v text=%q", m.Role, m.Text)
		}
		if m.Role == types.RoleUser && m.Text == "A 第一轮" {
			t.Fatalf("A 的轮次内容串进了 B 的对话流: %+v", m)
		}
	}
	if app.StatusMessage != "B idle" {
		t.Fatalf("A 的后台起跑改写了 B 的状态文案: %q", app.StatusMessage)
	}
}

// 后台会话收尾时不能重建当前视图的「文件与变更」面板：
// 那是当前显示会话的投影，后台历史重建会把它换成别人的产物。
func TestOnSubmissionFinished_BackgroundTurnKeepsCurrentArtifacts(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_b"}
	app.Artifacts = nil

	app.onSubmissionStarted("sess_a", agentservice.Submission{
		SessionID: "sess_a",
		ClientRef: "ref_bg_artifact",
	})
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("改个文件")},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{
			ID:    "tc_bg",
			Name:  "write",
			Input: []byte(`{"file_path":"a_only.go","content":"package a"}`),
		}}},
		{Role: types.RoleTool, ToolCallID: "tc_bg", Content: types.NewTextContent("ok")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("改好了")},
	}
	app.onSubmissionFinished("sess_a", agentservice.Submission{
		SessionID: "sess_a",
		ClientRef: "ref_bg_artifact",
	}, agentservice.TurnDone{
		Outcome:      fakeOutcome(history),
		HistoryAfter: history,
	})

	app.mu.Lock()
	defer app.mu.Unlock()
	if len(app.Artifacts) != 0 {
		t.Fatalf("后台会话收尾污染了当前会话的文件面板: %+v", app.Artifacts)
	}
}

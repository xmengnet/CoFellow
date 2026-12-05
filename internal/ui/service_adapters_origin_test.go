package ui

import (
	"testing"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 伙伴在会话 A 里给会话 B 派活：B 的气泡与占位必须登记在 B 名下，
// 不能落进正在显示的 A 的对话流里（origin spec §5.2）。
func TestOnSubmissionStarted_OriginTurnDoesNotLeakIntoOtherSession(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	// 用户正看着伙伴主会话 A。
	app.CurrentSession = &session.Session{ID: "sess_buddy"}

	const ref = "ref_origin"
	app.onSubmissionStarted("sess_task", agentservice.Submission{
		SessionID:   "sess_task",
		ClientRef:   ref,
		DisplayText: "查一下构建为什么失败",
		Origin: &types.MessageOrigin{
			Kind:      types.OriginKindBuddyDispatch,
			SessionID: "sess_buddy",
			BuddyID:   "buddy_1",
			BuddyName: "小满",
		},
	})

	if len(app.Messages) != 0 {
		t.Fatalf("别的会话的提交不该画进当前对话流: %+v", app.Messages)
	}
	// 但展示上下文必须留下来：否则收尾时 pt == nil，任务会话的回复永远没人管。
	if app.pendingByRef[ref] == nil {
		t.Fatal("后台会话的提交仍要登记 pendingByRef，否则收尾丢失")
	}
}

// 同一条提交的收尾不能把别的会话的助手消息标成完成——
// 这正是「切走后伙伴会话里显示的是任务的输出」的成因。
func TestOnSubmissionFinished_DoesNotTouchOtherSessionView(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_buddy"}

	// 伙伴会话自己的往返：用户提问 + 助手占位。
	app.onSubmissionStarted("sess_buddy", agentservice.Submission{
		SessionID:   "sess_buddy",
		ClientRef:   "ref_buddy",
		DisplayText: "帮我派个活",
	})
	buddyAssist := app.activeAssist["sess_buddy"]
	if buddyAssist == nil {
		t.Fatal("伙伴会话应有活跃助手消息")
	}
	app.onSubmissionFinished("sess_buddy", agentservice.Submission{
		SessionID: "sess_buddy",
		ClientRef: "ref_buddy",
	}, agentservice.TurnDone{
		Outcome: fakeOutcome([]types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("帮我派个活")},
			{Role: types.RoleAssistant, Content: types.NewTextContent("已开任务")},
		}),
	})
	if !buddyAssist.Done {
		t.Fatal("伙伴会话自己的收尾应当标完成")
	}

	// 紧接着任务会话起跑并收尾：它有自己的对话流，不能动伙伴会话。
	app.onSubmissionStarted("sess_task", agentservice.Submission{
		SessionID:   "sess_task",
		ClientRef:   "ref_task",
		DisplayText: "查一下构建为什么失败",
		Origin: &types.MessageOrigin{
			Kind:      types.OriginKindBuddyDispatch,
			SessionID: "sess_buddy",
			BuddyID:   "buddy_1",
		},
	})
	if len(app.Messages) != 2 {
		t.Fatalf("任务会话的起跑不该往当前对话流追加任何行, got %d", len(app.Messages))
	}
	app.onSubmissionFinished("sess_task", agentservice.Submission{
		SessionID: "sess_task",
		ClientRef: "ref_task",
	}, agentservice.TurnDone{
		Outcome: fakeOutcome([]types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("查一下构建为什么失败")},
			{Role: types.RoleAssistant, Content: types.NewTextContent("构建失败在 X")},
		}),
	})
	if len(app.Messages) != 2 {
		t.Fatalf("任务会话的收尾不该往当前对话流追加任何行, got %d", len(app.Messages))
	}
	for _, m := range app.Messages {
		if m.Role == types.RoleAssistant && m.Text == "构建失败在 X" {
			t.Fatal("任务会话的输出串进了伙伴会话的对话流")
		}
	}
}

func fakeOutcome(history []types.ModelMessage) agentsession.TurnOutcome {
	return agentsession.TurnOutcome{History: history}
}

// 后台会话收尾不能污染当前会话的全局展示字段（状态文案、窗口水位、指标）。
// 这些字段是「当前这一轮」的投影，被别的会话覆盖后，用户看到的是别人的数据。
func TestOnSubmissionFinished_BackgroundTurnKeepsCurrentViewMetrics(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_buddy"}
	app.StatusMessage = "Thinking..."
	app.LastPromptTokens = 111
	app.CurrentContextWindow = 64000

	app.onSubmissionStarted("sess_task", agentservice.Submission{
		SessionID:   "sess_task",
		ClientRef:   "ref_task",
		DisplayText: "查构建失败",
		Origin: &types.MessageOrigin{
			Kind:      types.OriginKindBuddyDispatch,
			SessionID: "sess_buddy",
			BuddyID:   "buddy_1",
		},
	})
	if app.StatusMessage != "Thinking..." {
		t.Fatalf("后台会话起跑不该改写当前会话的状态文案: %q", app.StatusMessage)
	}

	app.onSubmissionFinished("sess_task", agentservice.Submission{
		SessionID: "sess_task",
		ClientRef: "ref_task",
	}, agentservice.TurnDone{
		Outcome: fakeOutcome([]types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("查构建失败")},
			{Role: types.RoleAssistant, Content: types.NewTextContent("失败在 X")},
		}),
	})

	if app.StatusMessage != "Thinking..." {
		t.Fatalf("后台会话收尾不该把当前会话状态改成: %q", app.StatusMessage)
	}
	if app.LastPromptTokens != 111 {
		t.Fatalf("后台会话不该覆盖当前会话的窗口水位: %d", app.LastPromptTokens)
	}
	if app.CurrentContextWindow != 64000 {
		t.Fatalf("后台会话不该覆盖上下文窗口: %d", app.CurrentContextWindow)
	}
}

// 后台轮次不能抢走 activeAssistMsg（「当前显示会话」的快捷字段）。
// 抢走后渲染层会把任务的流式输出画进伙伴会话——图上「伙伴对话里出现任务结果」即此。
func TestOnSubmissionStarted_BackgroundTurnKeepsActiveAssistMsg(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_buddy"}

	// 伙伴会话自己的轮次先起跑：它持有 activeAssistMsg。
	app.onSubmissionStarted("sess_buddy", agentservice.Submission{
		SessionID:   "sess_buddy",
		ClientRef:   "ref_buddy",
		DisplayText: "帮我派个活",
	})
	buddyAssist := app.activeAssistMsg
	if buddyAssist == nil {
		t.Fatal("伙伴会话应有 activeAssistMsg")
	}

	// 后台任务起跑：不能把它抢走。
	app.onSubmissionStarted("sess_task", agentservice.Submission{
		SessionID:   "sess_task",
		ClientRef:   "ref_task",
		DisplayText: "查构建失败",
		Origin: &types.MessageOrigin{
			Kind:      types.OriginKindBuddyDispatch,
			SessionID: "sess_buddy",
			BuddyID:   "buddy_1",
		},
	})
	if app.activeAssistMsg != buddyAssist {
		t.Fatalf("后台轮次抢走了 activeAssistMsg: %p -> %p", buddyAssist, app.activeAssistMsg)
	}
	// 但它自己的流式增量仍要能落到位。
	if app.activeAssistFor("sess_task") == nil {
		t.Fatal("后台轮次仍应在 activeAssist 表里，否则收不到流式增量")
	}
}

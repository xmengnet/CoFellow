package ui

import (
	"encoding/json"
	"strings"
	"testing"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

func setupTwoParentsWithSideChat(t *testing.T) (session.Store, session.Store, *session.Session, *session.Session, *session.Session) {
	t.Helper()
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mkParent := func(title, q, a string) *session.Session {
		s, err := store.CreateSession(t.TempDir(), title)
		if err != nil {
			t.Fatal(err)
		}
		s.ProviderID, s.ModelID = "magpie", "model-a"
		s.Messages = []types.ModelMessage{
			{ID: s.ID + "_u1", Role: types.RoleUser, Content: types.NewTextContent(q)},
			{ID: s.ID + "_a1", Role: types.RoleAssistant, Content: types.NewTextContent(a)},
		}
		if err := store.SaveSession(s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	pA := mkParent("主任务 A", "父A的问题", "父A的回答")
	pB := mkParent("主任务 B", "父B的问题", "父B的回答")
	child, err := store.ForkSideChatSession(pA.ID)
	if err != nil {
		t.Fatal(err)
	}
	return store, store, pA, pB, child
}

func scMustJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func textEvent(sessionID, text string) types.TurnEvent {
	return types.TurnEvent{
		Kind: types.EventText, SessionID: sessionID, TurnID: "t1", Seq: 1,
		Payload: scMustJSON(types.DeltaPayload{Text: text}),
	}
}

func TestApplyTurnEvent_SideChatWithoutOpenTabNeverLeaksToMainComposer(t *testing.T) {
	store, _, pA, pB, child := setupTwoParentsWithSideChat(t)
	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store

	// 用户正停在主会话 B 的正文上（B 正在流式输出）：
	app.CurrentSession = pB
	app.Draft = false
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleUser, Text: "父B的问题", Done: true}}
	app.activeAssistMsg = &ChatMessageItem{ID: 2, Role: types.RoleAssistant, Text: "父B正在回答", Done: false}
	app.setActiveAssistLocked(pB.ID, app.activeAssistMsg)

	// 辅助对话 C（属于父 A）当前在右侧栏没有打开的 tab（切走了或关掉了）。
	app.SidePaneTabs = nil
	app.SidePaneOpen = false

	// 模拟 C 的事件持续到达（含晚到的收尾事件与推理事件）。
	app.applyTurnEvent(textEvent(child.ID, "辅助对话的回答内容"))
	app.applyTurnEvent(types.TurnEvent{Kind: types.EventReasoning, SessionID: child.ID, TurnID: "t1", Seq: 2, Payload: scMustJSON(types.DeltaPayload{Text: "辅助思考"})})

	if strings.Contains(app.activeAssistMsg.Text, "辅助对话") {
		t.Fatalf("side chat text leaked into main active assistant message: %q", app.activeAssistMsg.Text)
	}
	if app.activeAssist[child.ID] != nil {
		t.Errorf("side chat must not register activeAssist entries: %+v", app.activeAssist[child.ID])
	}

	// 再切回主会话 A，验证 A 的正文也没有混入 C 的回答。
	app.SelectSession(pA.ID)
	for _, m := range app.Messages {
		if strings.Contains(m.Text, "辅助对话的回答内容") || strings.Contains(m.Text, "辅助思考") {
			t.Fatalf("side chat content leaked into parent A conversation: %+v", m)
		}
	}
}

func TestSubmissionCallbacks_SideChatSyntheticTurnNotTreatedAsMainTurn(t *testing.T) {
	store, _, _, _, child := setupTwoParentsWithSideChat(t)
	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store
	app.CurrentSession = child // 极端场景：当前显示的就是 child（或后台正在跑）
	app.Draft = false
	app.activeAssist = make(map[string]*ChatMessageItem)
	app.pendingByRef = make(map[string]*pendingTurnUI)

	// 合成唤醒轮次（WakeWithSubagentNotifications 等）不经过 SubmitSideChatTurn，没有 pendingSideChatByRef 登记。
	sub := agentservice.Submission{
		SessionID:   child.ID,
		ClientRef:   "wake-synthetic-1",
		DisplayText: "子代理结果唤醒",
		Synthetic:   true,
	}
	app.onSubmissionStarted(child.ID, sub)
	app.applyTurnEvent(textEvent(child.ID, "合成轮次输出"))

	if app.pendingByRef[sub.ClientRef] != nil {
		t.Errorf("side chat turn must not enter pendingByRef")
	}
	if app.activeAssist[child.ID] != nil {
		t.Errorf("side chat turn must not enter main activeAssist map")
	}

	done := agentservice.TurnDone{Err: nil}
	app.onSubmissionFinished(child.ID, sub, done)
	// 再发一轮增量，确认收尾后仍不会写入主视图。
	app.applyTurnEvent(textEvent(child.ID, "迟到增量"))
	if len(app.Messages) > 0 {
		for _, m := range app.Messages {
			if strings.Contains(m.Text, "合成轮次输出") || strings.Contains(m.Text, "迟到增量") {
				t.Fatalf("side chat synthetic turn rendered into app.Messages: %+v", m)
			}
		}
	}
}

func TestSelectSession_SideChatRedirectsToParentAndOpensTab(t *testing.T) {
	store, _, pA, _, child := setupTwoParentsWithSideChat(t)
	// 给 child 写入一轮独立的辅助对话问答，模拟用户在辅助对话里问过问题。
	child.Messages = append(child.Messages,
		types.ModelMessage{ID: "sc_q1", Role: types.RoleUser, Content: types.NewTextContent("辅助问题：这段能提交吗？")},
		types.ModelMessage{ID: "sc_a1", Role: types.RoleAssistant, Content: types.NewTextContent("辅助回答：建议先补测试")},
	)
	if err := store.SaveSession(child); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store
	app.CurrentSession = pA
	app.Draft = false
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleUser, Text: "父A的问题", Done: true}}

	// 例如点击了辅助对话的通知或历史导航，调 SelectSession(child.ID)。
	app.SelectSession(child.ID)

	if app.CurrentSession == nil || app.CurrentSession.ID != pA.ID {
		t.Fatalf("SelectSession on side chat must keep/redirect to parent %s, got %+v", pA.ID, app.CurrentSession)
	}
	for _, m := range app.Messages {
		if strings.Contains(m.Text, "辅助问题") || strings.Contains(m.Text, "辅助回答") {
			t.Fatalf("side chat messages rendered in main conversation: %+v", m)
		}
	}
	// 右侧应当打开并激活这个 child 的辅助对话页签。
	tab := app.SideChatTabForSession(child.ID)
	if tab == nil || app.ActiveSidePaneTabID != tab.ID {
		t.Errorf("expected side chat tab activated for child, got active=%q tab=%v", app.ActiveSidePaneTabID, tab != nil)
	}
}

func TestSideChatNotifications_NotForwardedForSideChatEvents(t *testing.T) {
	store, _, _, _, child := setupTwoParentsWithSideChat(t)
	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store

	if app.shouldForwardTurnEventToNotifier(textEvent(child.ID, "hi")) {
		t.Fatalf("expected side chat text events not to be forwarded to Notifier")
	}
	fin := types.TurnEvent{Kind: types.EventTurnFinished, SessionID: child.ID, TurnID: "t1", Seq: 2}
	if app.shouldForwardTurnEventToNotifier(fin) {
		t.Fatalf("expected side chat turn.finished not to trigger system notification")
	}
}

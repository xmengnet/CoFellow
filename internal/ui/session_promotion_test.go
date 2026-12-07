package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 「确定当前会话」的路径统一性。
//
// 历史缺陷：草稿转正（首条消息落地成会话）曾经只是 `CurrentSession = sess`，
// 而切换会话走 activateSessionLocked 的完整收尾。两条路径不一致导致
// 计划横幅残留、审批卡串会话、输入框被误判执行中等「看着像会话丢失」的现象。
// 下面的用例把两条路径必须一致的视图状态逐项钉住。

// TestSessionPromotion_ClearsPlanState 草稿转正必须退出计划模式。
func TestSessionPromotion_ClearsPlanState(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.NewTask()

	// 草稿前一个会话残留着计划面板与提问进度。
	app.PlanExpanded = true
	app.QuestionFlow = QuestionFlowState{RequestID: "req_old", Index: 1}

	app.ensureSessionForSubmitContent(types.ModelMessageContent{IsText: true, Text: "hi"}, "hi")
	if app.CurrentSession == nil {
		t.Fatal("应创建会话")
	}
	if app.PlanExpanded {
		t.Error("新会话不应继承上一个会话的计划面板展开态")
	}
	if app.QuestionFlow.RequestID != "" || app.QuestionFlow.Index != 0 {
		t.Errorf("新会话不应继承上一个会话的提问进度：%+v", app.QuestionFlow)
	}
}

// TestSessionPromotion_ResetsRunningFlags 草稿转正后运行态必须按新会话重算。
func TestSessionPromotion_ResetsRunningFlags(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.NewTask()

	// 模拟「别的会话正在跑」的残留。
	app.RunningSessionID = "sess_other"

	app.ensureSessionForSubmitContent(types.ModelMessageContent{IsText: true, Text: "hi"}, "hi")
	if app.IsStreaming {
		t.Error("新会话不应被别的会话的运行态拖成「执行中」，否则输入框会拒绝提交")
	}
}

// TestSessionPromotion_MessageIDsStartFresh 消息 ID 必须从新会话重新计数。
//
// 旧实现的 nextMsgID 不归零，新会话的消息 ID 接着上一个会话继续涨。
// 单看界面没问题，但调试时会被误认为「串会话」。
func TestSessionPromotion_MessageIDsStartFresh(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.NewTask()
	// 模拟此前已经发过很多条消息。
	app.nextMsgID = 99

	app.ensureSessionForSubmitContent(types.ModelMessageContent{IsText: true, Text: "hi"}, "hi")
	if app.nextMsgID >= 99 {
		t.Fatalf("新会话的 nextMsgID 应重置，实际 %d", app.nextMsgID)
	}
}

// TestSessionPromotion_SwitchesSidePaneOwner 右侧面板归属跟着新会话走。
func TestSessionPromotion_SwitchesSidePaneOwner(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.NewTask()
	app.ensureSessionForSubmitContent(types.ModelMessageContent{IsText: true, Text: "hi"}, "hi")

	app.ensureSidePaneOwnerKeyLocked()
	if app.sidePaneOwnerKey != app.CurrentSession.ID {
		t.Fatalf("右侧面板归属应切到新会话，实际 %q（会话 %q）",
			app.sidePaneOwnerKey, app.CurrentSession.ID)
	}
}

// TestSessionPromotion_MatchesSelectSession 两条路径对同一会话的收尾一致。
//
// 用「同一份会话分别经草稿转正与 SelectSession 载入」对比可观测状态。
func TestSessionPromotion_MatchesSelectSession(t *testing.T) {
	withTempHome(t)

	// 路径 A：草稿转正。
	appA := NewChatApp(nil, nil, nil, nil)
	appA.NewTask()
	appA.PlanExpanded = true
	appA.RunningSessionID = "sess_other"
	appA.ensureSessionForSubmitContent(types.ModelMessageContent{IsText: true, Text: "hi"}, "hi")

	// 路径 B：把 A 产出的会话交给一个干净的应用，用 SelectSession 载入。
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(appA.CurrentSession); err != nil {
		t.Fatal(err)
	}
	appB := NewChatApp(nil, store, nil, nil)
	appB.NewTask()
	appB.PlanExpanded = true
	appB.RunningSessionID = "sess_other"
	appB.SelectSession(appA.CurrentSession.ID)

	if appA.PlanExpanded != appB.PlanExpanded {
		t.Errorf("计划面板状态不一致：草稿转正=%v，切换会话=%v", appA.PlanExpanded, appB.PlanExpanded)
	}
	if appA.IsStreaming != appB.IsStreaming {
		t.Errorf("运行态不一致：草稿转正=%v，切换会话=%v", appA.IsStreaming, appB.IsStreaming)
	}
	if appA.sidePaneOwnerKey != appB.sidePaneOwnerKey {
		t.Errorf("侧栏归属不一致：草稿转正=%q，切换会话=%q", appA.sidePaneOwnerKey, appB.sidePaneOwnerKey)
	}
}

package notify

import (
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// buildEvent 把载荷编码进 TurnEvent，与内核真实发送路径一致（Payload 是 JSON）。
func buildEvent(t *testing.T, kind types.EventKind, sessionID string, payload any) types.TurnEvent {
	t.Helper()
	ev := types.TurnEvent{Kind: kind, SessionID: sessionID}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal %s payload: %v", kind, err)
		}
		ev.Payload = raw
	}
	return ev
}

func enabledSettings() Settings {
	return Settings{Enabled: true, Sound: true, OnAsk: true}
}

// TestDecide_TurnFinished_CompletedUnfocused 窗户外时完成任务必须弹通知，
// 正文带会话标题（原版文案「任务：{title}」）。
func TestDecide_TurnFinished_CompletedUnfocused(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	msg := Decide(ev, Input{Settings: enabledSettings(), Focused: false, SessionTitle: "修复登录"})
	if msg == nil {
		t.Fatal("completed turn while unfocused should notify")
	}
	if msg.Title != "任务已完成" {
		t.Fatalf("title = %q, want 任务已完成", msg.Title)
	}
	if msg.Body != "任务：修复登录" {
		t.Fatalf("body = %q, want 任务：修复登录", msg.Body)
	}
	if msg.SessionID != "sess_1" {
		t.Fatalf("sessionID = %q", msg.SessionID)
	}
}

// TestDecide_TurnFinished_FocusedSuppressed 窗口在前台时终态通知一律抑制：
// 用户就在看，弹窗只会打扰。
func TestDecide_TurnFinished_FocusedSuppressed(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	if msg := Decide(ev, Input{Settings: enabledSettings(), Focused: true}); msg != nil {
		t.Fatalf("focused terminal notification should be suppressed, got %+v", msg)
	}
}

// TestDecide_TurnFinished_ErrorCarriesErrTitle 失败通知的正文要带分类标题，
// 否则用户只看到「任务出错」却不知道是网络、额度还是模型问题。
func TestDecide_TurnFinished_ErrorCarriesErrTitle(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status:    string(types.TurnUsageError),
		ErrTitle:  "额度不足",
		ErrDetail: "402 payment required",
	})
	msg := Decide(ev, Input{Settings: enabledSettings(), Focused: false, SessionTitle: "写周报"})
	if msg == nil {
		t.Fatal("failed turn should notify")
	}
	if msg.Title != "任务出错" {
		t.Fatalf("title = %q, want 任务出错", msg.Title)
	}
	if msg.Body != "写周报 · 额度不足" {
		t.Fatalf("body = %q, want 写周报 · 额度不足", msg.Body)
	}
}

// TestDecide_TurnFinished_CancelledSuppressed 用户自己按的停止不该反过来打扰用户。
func TestDecide_TurnFinished_CancelledSuppressed(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCancelled),
	})
	if msg := Decide(ev, Input{Settings: enabledSettings(), Focused: false}); msg != nil {
		t.Fatalf("cancelled turn should not notify, got %+v", msg)
	}
}

// TestDecide_TurnFinished_DisabledSuppressed 总开关关闭时任何终态事件都不弹。
func TestDecide_TurnFinished_DisabledSuppressed(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	s := Settings{Enabled: false, Sound: true, OnAsk: true}
	if msg := Decide(ev, Input{Settings: s, Focused: false}); msg != nil {
		t.Fatalf("disabled notifications should not fire, got %+v", msg)
	}
}

// TestDecide_PermissionAsked_CurrentSessionFocusedSuppressed 正在看的会话、窗口在前台：
// 审批卡就在眼前，再弹系统通知是重复打扰。
func TestDecide_PermissionAsked_CurrentSessionFocusedSuppressed(t *testing.T) {
	ev := buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_1", ToolName: "bash",
	})
	in := Input{Settings: enabledSettings(), Focused: true, ActiveSessionID: "sess_1"}
	if msg := Decide(ev, in); msg != nil {
		t.Fatalf("ask for the focused session should be suppressed, got %+v", msg)
	}
}

// TestDecide_PermissionAsked_OtherSessionWhileFocused 别的会话被阻塞时即使窗口在前台也要弹：
// 当前会话的卡片不在用户眼前，轮次会一直空等。
func TestDecide_PermissionAsked_OtherSessionWhileFocused(t *testing.T) {
	ev := buildEvent(t, types.EventPermissionAsked, "sess_2", types.PermissionAskedPayload{
		RequestID: "req_2", SessionID: "sess_2", ToolName: "bash", Reason: "写入 ~/.zshrc",
	})
	in := Input{Settings: enabledSettings(), Focused: true, ActiveSessionID: "sess_1", SessionTitle: "迁移脚本"}
	msg := Decide(ev, in)
	if msg == nil {
		t.Fatal("ask from another session should notify even when focused")
	}
	if msg.Title != "需要你的确认" {
		t.Fatalf("title = %q, want 需要你的确认", msg.Title)
	}
	if msg.Body != "迁移脚本 · 写入 ~/.zshrc" {
		t.Fatalf("body = %q", msg.Body)
	}
	if msg.RequestID != "req_2" || msg.SessionID != "sess_2" {
		t.Fatalf("ids = %q/%q", msg.SessionID, msg.RequestID)
	}
}

// TestDecide_PermissionAsked_Unfocused 窗口不在前台时任何会话的审批都弹。
func TestDecide_PermissionAsked_Unfocused(t *testing.T) {
	ev := buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_1", ToolName: "write",
	})
	msg := Decide(ev, Input{Settings: enabledSettings(), Focused: false})
	if msg == nil {
		t.Fatal("ask while unfocused should notify")
	}
	// 没有会话标题时正文回落到工具名，不能留空。
	if msg.Body != "write" {
		t.Fatalf("body = %q, want write", msg.Body)
	}
}

// TestDecide_QuestionAsked_Shows 澄清提问同样阻塞整轮，必须通知。
func TestDecide_QuestionAsked_Shows(t *testing.T) {
	ev := buildEvent(t, types.EventQuestionAsked, "sess_1", types.QuestionAskedPayload{
		RequestID: "req_q",
		SessionID: "sess_1",
		Questions: []types.QuestionPayload{{Question: "用哪个数据库？"}},
	})
	msg := Decide(ev, Input{Settings: enabledSettings(), Focused: true, ActiveSessionID: "sess_3", SessionTitle: "选型"})
	if msg == nil {
		t.Fatal("question should notify")
	}
	if msg.Title != "需要你的回复" {
		t.Fatalf("title = %q", msg.Title)
	}
	if msg.Body != "选型 · 用哪个数据库？" {
		t.Fatalf("body = %q", msg.Body)
	}
}

// TestDecide_PlanApproval_Shows 方案待批准与审批同类：轮次停在等待上。
func TestDecide_PlanApproval_Shows(t *testing.T) {
	ev := buildEvent(t, types.EventPlanApprovalAsked, "sess_1", types.PlanApprovalAskedPayload{
		RequestID: "req_p", SessionID: "sess_1", Plan: "1. 拆分存储层",
	})
	msg := Decide(ev, Input{Settings: enabledSettings(), Focused: true, ActiveSessionID: "sess_9"})
	if msg == nil {
		t.Fatal("plan approval should notify")
	}
	if msg.Title != "计划等待确认" {
		t.Fatalf("title = %q", msg.Title)
	}
	if msg.Body != "请确认计划后继续执行" {
		t.Fatalf("body = %q", msg.Body)
	}
}

// TestDecide_AskDisabledSuppressed 用户关掉「需要你确认时提醒」后，
// 终态通知照旧，交互类不再打扰。
func TestDecide_AskDisabledSuppressed(t *testing.T) {
	ev := buildEvent(t, types.EventPermissionAsked, "sess_2", types.PermissionAskedPayload{
		RequestID: "req_2", SessionID: "sess_2", ToolName: "bash",
	})
	s := Settings{Enabled: true, Sound: true, OnAsk: false}
	if msg := Decide(ev, Input{Settings: s, Focused: false}); msg != nil {
		t.Fatalf("ask notification should respect OnAsk, got %+v", msg)
	}

	done := buildEvent(t, types.EventTurnFinished, "sess_2", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	if msg := Decide(done, Input{Settings: s, Focused: false}); msg == nil {
		t.Fatal("terminal notification must not depend on OnAsk")
	}
}

// TestDecide_SilentWhenSoundOff 提示音关闭只影响 Silent 标记，不影响是否展示。
func TestDecide_SilentWhenSoundOff(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	s := Settings{Enabled: true, Sound: false, OnAsk: true}
	msg := Decide(ev, Input{Settings: s, Focused: false})
	if msg == nil {
		t.Fatal("muted notification should still be shown")
	}
	if !msg.Silent {
		t.Fatal("Sound=false must set Silent")
	}

	s.Sound = true
	if msg := Decide(ev, Input{Settings: s, Focused: false}); msg.Silent {
		t.Fatal("Sound=true must not set Silent")
	}
}

// TestDecide_IgnoresUnrelatedEvents 正文增量、工具事件等高频事件一律不弹。
func TestDecide_IgnoresUnrelatedEvents(t *testing.T) {
	for _, kind := range []types.EventKind{
		types.EventText, types.EventReasoning, types.EventToolStart, types.EventToolEnd,
		types.EventTurnStarted, types.EventContextCompacted, types.EventSubagent,
	} {
		ev := buildEvent(t, kind, "sess_1", nil)
		if msg := Decide(ev, Input{Settings: enabledSettings(), Focused: false}); msg != nil {
			t.Fatalf("%s must not notify, got %+v", kind, msg)
		}
	}
}

// TestNotificationID_RoundTrip 通知 ID 必须能反解出路由信息：
// 点击通知（包括上次运行遗留的点击）只能靠 ID 找回会话与请求。
func TestNotificationID_RoundTrip(t *testing.T) {
	cases := []struct {
		msg      Message
		session  string
		request  string
		topicOK  bool
		topicExp Topic
	}{
		{Message{SessionID: "sess_1", topic: TopicTerminal}, "sess_1", "", true, TopicTerminal},
		{Message{SessionID: "sess_2", RequestID: "req_9", topic: TopicAsk}, "sess_2", "req_9", true, TopicAsk},
	}
	for _, c := range cases {
		id := NotificationID(c.msg)
		got, ok := ParseNotificationID(id)
		if !ok {
			t.Fatalf("id %q did not parse", id)
		}
		if got.SessionID != c.session || got.RequestID != c.request {
			t.Fatalf("parsed %+v, want session=%q request=%q", got, c.session, c.request)
		}
		if !c.topicOK || got.topic != c.topicExp {
			t.Fatalf("topic = %q, want %q", got.topic, c.topicExp)
		}
	}

	if _, ok := ParseNotificationID("some-other-app:1"); ok {
		t.Fatal("foreign ids must not parse")
	}
	if _, ok := ParseNotificationID(""); ok {
		t.Fatal("empty id must not parse")
	}
}

// TestShouldMarkUnread_OtherSessionWhileFocused 用户在看会话 B 时会话 A 跑完：
// A 的产出用户没看到，必须标未读（侧栏蓝点），否则回来时找不到哪些跑完了。
func TestShouldMarkUnread_OtherSessionWhileFocused(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	in := Input{Focused: true, ActiveSessionID: "sess_b"}
	if !ShouldMarkUnread(ev, in) {
		t.Fatal("output of a background session must be marked unread")
	}
}

// TestShouldMarkUnread_CurrentSessionFocused 用户正盯着这个会话，产出已经看到了：
// 不需要蓝点（原版打开任务即清除未读，同一个语义）。
func TestShouldMarkUnread_CurrentSessionFocused(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	in := Input{Focused: true, ActiveSessionID: "sess_a"}
	if ShouldMarkUnread(ev, in) {
		t.Fatal("output the user is looking at must not be marked unread")
	}
}

// TestShouldMarkUnread_CurrentSessionUnfocused 窗口在后台：即使用户切回来看它，
// 也得有提示告诉他这轮跑完了。
func TestShouldMarkUnread_CurrentSessionUnfocused(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	in := Input{Focused: false, ActiveSessionID: "sess_a"}
	if !ShouldMarkUnread(ev, in) {
		t.Fatal("background window must mark the turn unread")
	}
}

// TestShouldMarkUnread_IgnoresNonTerminalAndCancelled 只有完成/失败才算「有产出」：
// 用户自己停止的轮次、以及轮次开始的中间事件都不标未读。
func TestShouldMarkUnread_IgnoresNonTerminalAndCancelled(t *testing.T) {
	in := Input{Focused: false}
	cancelled := buildEvent(t, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCancelled),
	})
	if ShouldMarkUnread(cancelled, in) {
		t.Fatal("cancelled turns must not be marked unread")
	}
	for _, kind := range []types.EventKind{types.EventTurnStarted, types.EventText, types.EventToolStart} {
		if ShouldMarkUnread(buildEvent(t, kind, "sess_a", nil), in) {
			t.Fatalf("%s must not mark unread", kind)
		}
	}
}

// TestShouldMarkUnread_IgnoresNotificationSwitch 未读标记不是通知：
// 用户关掉桌面通知后，侧栏蓝点仍要工作（它是不打扰的注意力机制）。
func TestShouldMarkUnread_IgnoresNotificationSwitch(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	s := Settings{Enabled: false, Sound: false, OnAsk: false, OnAutomation: false}
	if !ShouldMarkUnread(ev, Input{Settings: s, Focused: false}) {
		t.Fatal("unread marks must not depend on the notification switch")
	}
}

// TestShouldMarkUnread_FailedTurnCounts 失败也是「用户需要知道的结果」。
func TestShouldMarkUnread_FailedTurnCounts(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageError),
	})
	if !ShouldMarkUnread(ev, Input{Focused: false}) {
		t.Fatal("failed turns must be marked unread")
	}
}

// TestDecide_TurnFinished_FocusedButIdleNotifies 窗口在前台但人已离开（Idle）时
// 终态通知必须照发：电脑放着没人，提醒正是给不在场的人看的。
func TestDecide_TurnFinished_FocusedButIdleNotifies(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	msg := Decide(ev, Input{Settings: enabledSettings(), Focused: true, Idle: true, SessionTitle: "跑测试"})
	if msg == nil {
		t.Fatal("focused-but-idle terminal notification should still fire")
	}
}

// TestDecide_Ask_FocusedButIdleNotifies 窗口在前台但人已离开时，当前会话的审批
// 也要弹：否则那一轮会一直空等，而人根本不在电脑前。
func TestDecide_Ask_FocusedButIdleNotifies(t *testing.T) {
	ev := buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_1", ToolName: "bash",
	})
	in := Input{Settings: enabledSettings(), Focused: true, Idle: true, ActiveSessionID: "sess_1"}
	if msg := Decide(ev, in); msg == nil {
		t.Fatal("focused-but-idle ask in active session should still notify")
	}
}

// TestShouldMarkUnread_FocusedButIdleMarks 窗口在前台但人已离开时仍要标未读：
// 用户回来会以为没有新产出。
func TestShouldMarkUnread_FocusedButIdleMarks(t *testing.T) {
	ev := buildEvent(t, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	in := Input{Focused: true, Idle: true, ActiveSessionID: "sess_a"}
	if !ShouldMarkUnread(ev, in) {
		t.Fatal("focused-but-idle turn must be marked unread")
	}
}

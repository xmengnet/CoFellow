package notify

import (
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// recordingSender 记录所有已展示/关闭的通知，供断言使用。
type recordingSender struct {
	shown    []Message
	closed   []string
	clearAll int
}

func (r *recordingSender) Show(m Message)  { r.shown = append(r.shown, m) }
func (r *recordingSender) Close(id string) { r.closed = append(r.closed, id) }
func (r *recordingSender) Clear()          { r.clearAll++ }

// TestNotifier_DeduplicatesWithinWindow 同一键在去重窗口内只弹一次。
func TestNotifier_DeduplicatesWithinWindow(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	n.UpdateSettings(enabledSettings())
	n.SetInput(func() Input { return Input{Focused: false} })

	ev := buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	n.HandleEvent(ev)
	n.HandleEvent(ev)
	if len(fake.shown) != 1 {
		t.Fatalf("expected 1 notification after dedupe, got %d", len(fake.shown))
	}
}

// TestNotifier_DedupeWindowExpires 窗口过去之后同一键可以再次通知，
// 否则同一个会话第二次跑完会永远静默。
func TestNotifier_DedupeWindowExpires(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	base := time.Unix(1000, 0)
	n.now = func() time.Time { return base }
	n.UpdateSettings(enabledSettings())

	ev := buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	n.HandleEvent(ev)
	n.now = func() time.Time { return base.Add(DedupeWindow + time.Millisecond) }
	n.HandleEvent(ev)
	if len(fake.shown) != 2 {
		t.Fatalf("expected dedupe window to expire, got %d notifications", len(fake.shown))
	}
}

// TestNotifier_AsksDedupeByRequestID 审批与提问按 RequestID 去重而不是会话 ID：
// 同一会话连续两次 Ask 是两次独立阻塞，第二条不能被吞掉。
func TestNotifier_AsksDedupeByRequestID(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	n.UpdateSettings(enabledSettings())
	n.SetInput(func() Input { return Input{Focused: false} })

	n.HandleEvent(buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_1", ToolName: "bash",
	}))
	n.HandleEvent(buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_2", SessionID: "sess_1", ToolName: "write",
	}))
	if len(fake.shown) != 2 {
		t.Fatalf("distinct requests must both notify, got %d", len(fake.shown))
	}
	// 同一请求重复送达（事件重放）只弹一次。
	n.HandleEvent(buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_1", ToolName: "bash",
	}))
	if len(fake.shown) != 2 {
		t.Fatalf("replayed request must be deduped, got %d", len(fake.shown))
	}
}

// TestNotifier_TerminalRewritesSameNotificationID 同一会话的终态通知复用同一 ID：
// 系统侧替换上一条而不是堆叠，用户不会看到同一个任务的多条「已完成」。
func TestNotifier_TerminalRewritesSameNotificationID(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	n.UpdateSettings(enabledSettings())
	n.SetInput(func() Input { return Input{Focused: false} })

	n.now = func() time.Time { return time.Unix(2000, 0) }
	n.HandleEvent(buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	}))
	// 第二轮：让去重窗口过期（不同状态，键本身也不同），ID 必须保持一致。
	n.now = func() time.Time { return time.Unix(2020, 0) }
	n.HandleEvent(buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageError),
	}))

	if len(fake.shown) != 2 {
		t.Fatalf("expected two notifications, got %d", len(fake.shown))
	}
	if fake.shown[0].ID != fake.shown[1].ID {
		t.Fatalf("terminal notifications should share an id: %q vs %q", fake.shown[0].ID, fake.shown[1].ID)
	}
}

// TestNotifier_OnAnswered 用户答复后清掉对应通知：
// 卡片已经不在了，通知还挂着会让用户点进一个没有待办的任务。
func TestNotifier_OnAnswered(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	n.UpdateSettings(enabledSettings())
	n.SetInput(func() Input { return Input{Focused: false} })

	n.HandleEvent(buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_1", ToolName: "bash",
	}))
	n.ClearAsk("req_1")
	if len(fake.closed) != 1 || fake.closed[0] != fake.shown[0].ID {
		t.Fatalf("answered request should close its notification, closed=%v", fake.closed)
	}
	// 已经答复过的请求再被事件重放时不能复活通知。
	n.HandleEvent(buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_1", ToolName: "bash",
	}))
	if len(fake.shown) != 1 {
		t.Fatalf("settled request must not be shown again, got %d", len(fake.shown))
	}
}

// TestNotifier_SettledEventClosesAskNotification 结算事件（而非某个按钮的回调）
// 必须撤销对应通知：答复可能来自桌面、Web、手机或 CLI 任一端。
func TestNotifier_SettledEventClosesAskNotification(t *testing.T) {
	for _, kind := range []types.EventKind{
		types.EventPermissionSettled, types.EventQuestionSettled,
		types.EventPlanApprovalSettled,
	} {
		t.Run(string(kind), func(t *testing.T) {
			fake := &recordingSender{}
			n := New(fake)
			n.UpdateSettings(enabledSettings())
			n.SetInput(func() Input { return Input{Focused: false} })

			// 先弹出一条待办通知。
			n.HandleEvent(buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
				RequestID: "req_1", SessionID: "sess_1", ToolName: "bash",
			}))
			if len(fake.shown) != 1 {
				t.Fatalf("ask notification was not shown: %+v", fake.shown)
			}

			// 结算事件到达：撤通知；且不产生任何新通知（settled 不是关注事件）。
			n.HandleEvent(buildEvent(t, kind, "sess_1", types.InteractionSettledPayload{
				RequestID: "req_1", SessionID: "sess_1", Outcome: types.SettleOutcomeAnswered,
			}))
			if len(fake.closed) != 1 || fake.closed[0] != fake.shown[0].ID {
				t.Fatalf("settled event should close the ask notification, closed=%v", fake.closed)
			}
			if len(fake.shown) != 1 {
				t.Fatalf("settled event must not raise a new notification, shown=%d", len(fake.shown))
			}
		})
	}
}

// TestNotifier_ClearAll 回到应用时清空全部通知（原版用法）。
func TestNotifier_ClearAll(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	n.UpdateSettings(enabledSettings())
	n.SetInput(func() Input { return Input{Focused: false} })
	n.HandleEvent(buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_1", ToolName: "bash",
	}))
	n.ClearAll()
	if fake.clearAll != 1 {
		t.Fatalf("expected Clear on sender, got %d", fake.clearAll)
	}
}

// TestNotifier_NilSenderIsSafe 平台不支持通知（宿主传 nil）时不得 panic：
// Linux 无 d-bus、macOS 未打包都属于正常情况。
func TestNotifier_NilSenderIsSafe(t *testing.T) {
	n := New(nil)
	n.UpdateSettings(enabledSettings())
	n.SetInput(func() Input { return Input{Focused: false} })
	n.HandleEvent(buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	}))
	n.ClearAsk("req_x")
	n.ClearAll()
}

// TestNotifier_AutomationFinished 定时/闲时任务没有轮次事件，走显式入口。
func TestNotifier_AutomationFinished(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	n.UpdateSettings(Settings{
		Enabled: true, Sound: true, OnAsk: true, OnAutomation: true,
		// 无人值守任务默认不看焦点：用户根本不在场（这里模拟前台仍要通知）。
		AutomationAppliesFocus: false,
	})
	n.SetInput(func() Input { return Input{Focused: true} })

	n.AutomationFinished(AutomationResult{ID: "auto_1", Title: "每日构建"})
	if len(fake.shown) != 1 {
		t.Fatalf("automation completion should notify, got %d", len(fake.shown))
	}
	if fake.shown[0].Title != "定时任务完成" {
		t.Fatalf("title = %q", fake.shown[0].Title)
	}
	if fake.shown[0].SessionID != "" || fake.shown[0].topic != TopicAutomation {
		t.Fatalf("automation message must stay identifiable: %+v", fake.shown[0])
	}
}

// TestNotifier_AutomationDisabledSuppressed 独立的自动化开关关闭时不再通知。
func TestNotifier_AutomationDisabledSuppressed(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	n.UpdateSettings(Settings{Enabled: true, Sound: true, OnAsk: true, OnAutomation: false})
	n.SetInput(func() Input { return Input{Focused: false} })
	n.AutomationFinished(AutomationResult{ID: "auto_1", Title: "每日构建"})
	if len(fake.shown) != 0 {
		t.Fatalf("OnAutomation=false must suppress, got %d", len(fake.shown))
	}
}

// TestNotifier_AutomationFailureBody 失败任务的通知正文必须带上失败原因，
// 否则用户只知道「失败了」，还得自己翻日志。
func TestNotifier_AutomationFailureBody(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	n.UpdateSettings(Settings{Enabled: true, Sound: true, OnAsk: true, OnAutomation: true})
	n.SetInput(func() Input { return Input{Focused: false} })
	n.AutomationFinished(AutomationResult{ID: "auto_1", Title: "每日构建", Err: errString("exit status 1")})
	if len(fake.shown) != 1 {
		t.Fatalf("expected 1 notification, got %d", len(fake.shown))
	}
	if fake.shown[0].Title != "定时任务失败" {
		t.Fatalf("title = %q", fake.shown[0].Title)
	}
	if fake.shown[0].Body != "每日构建 · exit status 1" {
		t.Fatalf("body = %q", fake.shown[0].Body)
	}
}

// errString 是最小的 error 实现，避免测试引入额外依赖。
type errString string

func (e errString) Error() string { return string(e) }

// TestNotifier_TurnFinishedClearsPendingAsks 轮次收尾时撤销该会话的全部待办通知：
// 等待中的审批会随 ctx 退出、卡片消失，通知不能还挂在通知中心。
func TestNotifier_TurnFinishedClearsPendingAsks(t *testing.T) {
	fake := &recordingSender{}
	n := New(fake)
	n.UpdateSettings(enabledSettings())
	n.SetInput(func() Input { return Input{Focused: false} })

	n.HandleEvent(buildEvent(t, types.EventPermissionAsked, "sess_1", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_1", ToolName: "bash",
	}))
	n.HandleEvent(buildEvent(t, types.EventQuestionAsked, "sess_2", types.QuestionAskedPayload{
		RequestID: "req_2", SessionID: "sess_2", Questions: []types.QuestionPayload{{Question: "选哪个？"}},
	}))
	if len(fake.shown) != 2 {
		t.Fatalf("expected two ask notifications, got %d", len(fake.shown))
	}

	// sess_1 收尾：只撤销它自己的那条，sess_2 的不受影响。
	n.HandleEvent(buildEvent(t, types.EventTurnFinished, "sess_1", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	}))
	if len(fake.closed) != 1 {
		t.Fatalf("only sess_1's ask should be closed, got %v", fake.closed)
	}
	if len(fake.shown) != 3 {
		// 两条 ask + 一条终态通知
		t.Fatalf("terminal notification should still fire, got %d shown", len(fake.shown))
	}
}

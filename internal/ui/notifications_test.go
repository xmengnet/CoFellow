package ui

import (
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/notify"
	"liyp.cc/cofellow/internal/session"
)

// stubNotifierSender 记录策略层交给平台的每条通知。
type stubNotifierSender struct {
	shown    []notify.Message
	closed   []string
	clearAll int
}

func (s *stubNotifierSender) Show(m notify.Message) { s.shown = append(s.shown, m) }
func (s *stubNotifierSender) Close(id string)       { s.closed = append(s.closed, id) }
func (s *stubNotifierSender) Clear()                { s.clearAll++ }

// newAppWithNotifier 构造带通知策略层的 ChatApp（无头、无 Store）。
func newAppWithNotifier(t *testing.T) (*ChatApp, *stubNotifierSender) {
	t.Helper()
	app := NewChatApp(nil, nil, nil, nil)
	sender := &stubNotifierSender{}
	n := notify.New(sender)
	n.UpdateSettings(notify.Settings{Enabled: true, Sound: true, OnAsk: true, OnAutomation: true})
	app.Notifier = n
	n.SetInput(app.notificationInput)
	return app, sender
}

// TestApplyTurnEvent_ForwardsToNotifier 轮次事件必须经 applyTurnEvent 流进通知层：
// 这是 UI 与策略层唯一的接线点，漏掉它通知永远不会出现。
func TestApplyTurnEvent_ForwardsToNotifier(t *testing.T) {
	app, sender := newAppWithNotifier(t)

	ev := types.TurnEvent{Kind: types.EventTurnFinished, SessionID: "sess_1"}
	payload, _ := json.Marshal(types.TurnFinishedPayload{Status: string(types.TurnUsageCompleted)})
	ev.Payload = payload

	app.applyTurnEvent(ev)
	if len(sender.shown) != 1 {
		t.Fatalf("turn.finished should reach the notifier, got %d", len(sender.shown))
	}
	if sender.shown[0].Title != "任务已完成" {
		t.Fatalf("title = %q", sender.shown[0].Title)
	}
}

// TestApplyTurnEvent_FocusedWindowSuppressesTerminal 窗口在前台时终态通知必须静默，
// 但消息渲染照旧进行（通知是旁路，不能吞掉事件）。
func TestApplyTurnEvent_FocusedWindowSuppressesTerminal(t *testing.T) {
	app, sender := newAppWithNotifier(t)
	app.WindowFocused = true

	ev := types.TurnEvent{Kind: types.EventTurnFinished, SessionID: "sess_1"}
	payload, _ := json.Marshal(types.TurnFinishedPayload{Status: string(types.TurnUsageCompleted)})
	ev.Payload = payload
	app.applyTurnEvent(ev)

	if len(sender.shown) != 0 {
		t.Fatalf("focused window should suppress terminal notification, got %d", len(sender.shown))
	}
}

// TestNotificationInput_UsesActiveSessionAndTitle 判定快照必须反映真实界面状态：
// 当前会话 ID 用于「审批卡就在眼前」判定，标题用于通知正文。
func TestNotificationInput_UsesActiveSessionAndTitle(t *testing.T) {
	app, _ := newAppWithNotifier(t)
	app.WindowFocused = true
	app.Draft = false
	app.CurrentSession = &session.Session{ID: "sess_active", Title: "活跃任务"}

	in := app.notificationInput()
	if !in.Focused {
		t.Fatal("focus snapshot should follow WindowFocused")
	}
	if in.ActiveSessionID != "sess_active" {
		t.Fatalf("active session = %q", in.ActiveSessionID)
	}
	if got := in.TitleFor("sess_active"); got != "" {
		// 无 Store 时按会话 ID 查不到标题；正文兜底由策略层处理。
		t.Fatalf("without a session store the title should be empty, got %q", got)
	}

	// 显式标题优先于查询回调：这是策略层「测试/宿主自建快照」的契约。
	explicit := in
	explicit.SessionTitle = "活跃任务"
	if got := explicit.TitleFor("sess_active"); got != "活跃任务" {
		t.Fatalf("explicit title should win, got %q", got)
	}
}

// TestNotificationInput_DraftHasNoActiveSession 草稿态没有会话：
// 此时任何审批请求都不该被当成「用户眼前的那张卡」。
func TestNotificationInput_DraftHasNoActiveSession(t *testing.T) {
	app, _ := newAppWithNotifier(t)
	app.Draft = true
	app.CurrentSession = &session.Session{ID: "sess_active"}

	if in := app.notificationInput(); in.ActiveSessionID != "" {
		t.Fatalf("draft should report no active session, got %q", in.ActiveSessionID)
	}
}

// TestSetNotificationSettings_PersistsAndApplies 设置页开关必须点击即写盘并热应用：
// 写盘 → 草稿回填 → 策略层偏好更新 → 宿主回调。
func TestSetNotificationSettings_PersistsAndApplies(t *testing.T) {
	withTempHome(t)
	app, _ := newAppWithNotifier(t)

	var notified []config.NotificationSettingsView
	app.OnNotificationPreferencesChanged = func(v config.NotificationSettingsView) {
		notified = append(notified, v)
	}

	next := NotificationSettingsDraft{Enabled: true, Sound: true, OnAsk: false, OnAutomation: true}
	app.SetNotificationSettings(next)

	if app.SettingsDraft.Notifications != next {
		t.Fatalf("draft should follow the saved values, got %+v", app.SettingsDraft.Notifications)
	}
	if app.Notifier.Settings().OnAsk {
		t.Fatal("notifier should apply OnAsk=false immediately")
	}
	if len(notified) != 1 || notified[0].OnAsk {
		t.Fatalf("host should be notified once with onAsk=false, got %+v", notified)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Notifications.IsAskEnabled() {
		t.Fatal("notifications.onAsk=false should be persisted immediately")
	}
	if !cfg.Notifications.IsEnabled() || !cfg.Notifications.IsSoundEnabled() {
		t.Fatal("untouched switches must stay enabled")
	}
}

// TestSetNotificationSettings_DisabledMasterTurnsOffSubSwitches 总开关关闭后，
// 「审批提醒」与「定时任务通知」都必须判为关闭：它们是子能力，不能脱离总开关生效。
func TestSetNotificationSettings_DisabledMasterTurnsOffSubSwitches(t *testing.T) {
	withTempHome(t)
	app, _ := newAppWithNotifier(t)

	app.SetNotificationSettings(NotificationSettingsDraft{
		Enabled: false, Sound: true, OnAsk: true, OnAutomation: true,
	})
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Notifications.IsAskEnabled() || cfg.Notifications.IsAutomationEnabled() {
		t.Fatal("sub-switches must be off while the master switch is off")
	}
}

// TestApplyExternalConfig_UpdatesNotifierSettings 外部改写 config.json 后
// 通知偏好也要跟着热更新，否则 Magpie 类插件的开关无法生效。
func TestApplyExternalConfig_UpdatesNotifierSettings(t *testing.T) {
	app, _ := newAppWithNotifier(t)

	cfg := config.DefaultConfig()
	off := false
	cfg.Notifications.Enabled = &off
	app.ApplyExternalConfig(cfg)

	if app.SettingsDraft.Notifications.Enabled {
		t.Fatal("external config should be projected into the notification draft")
	}
	if app.Notifier.Settings().Enabled {
		t.Fatal("external config should hot-apply to the notifier")
	}
}

// TestNotifyAskSettled_ClearsNotification 答复后撤销通知。
func TestNotifyAskSettled_ClearsNotification(t *testing.T) {
	app, sender := newAppWithNotifier(t)

	ev := types.TurnEvent{Kind: types.EventPermissionAsked, SessionID: "sess_1"}
	payload, _ := json.Marshal(types.PermissionAskedPayload{RequestID: "req_1", SessionID: "sess_1", ToolName: "bash"})
	ev.Payload = payload
	app.applyTurnEvent(ev)
	if len(sender.shown) != 1 {
		t.Fatalf("permission.asked should notify, got %d", len(sender.shown))
	}

	app.NotifyAskSettled("req_1")
	if len(sender.closed) != 1 || sender.closed[0] != sender.shown[0].ID {
		t.Fatalf("answered request should close its notification, closed=%v", sender.closed)
	}
}

// TestClearNotificationsOnFocusRegain_ClearsAll 回到前台清空通知中心。
func TestClearNotificationsOnFocusRegain_ClearsAll(t *testing.T) {
	app, sender := newAppWithNotifier(t)
	app.ClearNotificationsOnFocusRegain()
	if sender.clearAll != 1 {
		t.Fatalf("focus regain should clear notifications, got %d", sender.clearAll)
	}
}

// TestApplyTurnEvent_NotifierNilIsSafe 没有注入 Notifier（CLI/无头）时事件照常渲染，
// 不能因为通知缺失而 panic。
func TestApplyTurnEvent_NotifierNilIsSafe(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	ev := types.TurnEvent{Kind: types.EventTurnFinished, SessionID: "sess_1"}
	payload, _ := json.Marshal(types.TurnFinishedPayload{Status: string(types.TurnUsageCompleted)})
	ev.Payload = payload
	app.applyTurnEvent(ev) // 只要不 panic 即可
}

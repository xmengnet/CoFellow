package ui

import (
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/notify"
	"liyp.cc/cofellow/internal/session"
)

// newUITestSessionStore 创建临时会话存储。
func newUITestSessionStore(t *testing.T) *session.SessionStore {
	t.Helper()
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	return store
}

// turnFinishedEvent 构造一条与内核真实发送一致的 turn.finished 事件。
func turnFinishedEvent(t *testing.T, sessionID, status string) types.TurnEvent {
	t.Helper()
	payload, err := json.Marshal(types.TurnFinishedPayload{Status: status})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return types.TurnEvent{Kind: types.EventTurnFinished, SessionID: sessionID, Payload: payload}
}

// TestMarkSessionUnreadFromTurn_PersistsAndUpdatesBadge 轮次终态自动置未读：
// 写进会话存储（喂侧栏蓝点），并上报新的未读总数（喂应用角标）。
func TestMarkSessionUnreadFromTurn_PersistsAndUpdatesBadge(t *testing.T) {
	store := newUITestSessionStore(t)
	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	sess, err := store.CreateSession(t.TempDir(), "后台任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	var badges []int
	app.OnUnreadCountChanged = func(n int) { badges = append(badges, n) }

	app.MarkSessionUnreadFromTurn(sess.ID)

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if !loaded.Unread {
		t.Fatal("terminal turn should mark the session unread")
	}
	if len(badges) != 1 || badges[0] != 1 {
		t.Fatalf("badge should be 1, got %v", badges)
	}
}

// TestMarkSessionUnreadFromTurn_SkipsOpenSession 用户正在这个会话里看着：
// 不标未读（打开即已读，否则一跑完就冒出蓝点，切走又清掉，纯噪音）。
func TestMarkSessionUnreadFromTurn_SkipsOpenSession(t *testing.T) {
	store := newUITestSessionStore(t)
	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	sess, err := store.CreateSession(t.TempDir(), "当前任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	app.CurrentSession = sess
	app.Draft = false // 打开历史会话时离开草稿态，见 SelectSession

	app.MarkSessionUnreadFromTurn(sess.ID)

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.Unread {
		t.Fatal("the session the user is looking at must not be marked unread")
	}
}

// TestUnreadSessionCount_ExcludesArchived 归档的任务不计入未读总数：
// 它已经从侧栏主列表消失，角标还数着会让用户找不到。
func TestUnreadSessionCount_ExcludesArchived(t *testing.T) {
	store := newUITestSessionStore(t)
	app := NewChatApp(nil, store, nil, nil)

	a, err := store.CreateSession(t.TempDir(), "活跃未读")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	b, err := store.CreateSession(t.TempDir(), "归档未读")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.SetSessionUnread(a.ID, true); err != nil {
		t.Fatalf("SetSessionUnread: %v", err)
	}
	if err := store.SetSessionUnread(b.ID, true); err != nil {
		t.Fatalf("SetSessionUnread: %v", err)
	}
	if err := store.SetSessionArchived(b.ID, true); err != nil {
		t.Fatalf("SetSessionArchived: %v", err)
	}

	if got := app.UnreadSessionCount(); got != 1 {
		t.Fatalf("unread count = %d, want 1", got)
	}
}

// TestSelectSession_ClearsUnreadAndUpdatesBadge 打开任务即清除未读，
// 角标必须立刻跟着减（应用级注意力指标不能滞后）。
func TestSelectSession_ClearsUnreadAndUpdatesBadge(t *testing.T) {
	store := newUITestSessionStore(t)
	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	sess, err := store.CreateSession(t.TempDir(), "未读任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.SetSessionUnread(sess.ID, true); err != nil {
		t.Fatalf("SetSessionUnread: %v", err)
	}

	var badges []int
	app.OnUnreadCountChanged = func(n int) { badges = append(badges, n) }

	app.SelectSession(sess.ID)

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.Unread {
		t.Fatal("opening a session must clear its unread flag")
	}
	if len(badges) != 1 || badges[0] != 0 {
		t.Fatalf("badge should drop to 0, got %v", badges)
	}
}

// TestNotifierDrivenUnread_EndToEnd 端到端：把 Notifier 的 onUnread 接到 UI，
// 一条后台会话的 turn.finished 事件应同时产生未读标记与角标更新。
// 这是 P1 的核心链路（策略判定在 notify 包，落库在 UI 层）。
func TestNotifierDrivenUnread_EndToEnd(t *testing.T) {
	store := newUITestSessionStore(t)
	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	background, err := store.CreateSession(t.TempDir(), "后台任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	var badges []int
	app.OnUnreadCountChanged = func(n int) { badges = append(badges, n) }

	n := notify.New(nil)                              // 没有平台 Sender：只要策略与未读链路
	n.UpdateSettings(notify.Settings{Enabled: false}) // 通知全关，未读仍要工作
	n.SetInput(app.NotificationInput)
	n.SetOnUnread(app.MarkSessionUnreadFromTurn)
	app.Notifier = n

	// 用户正看着另一个会话（这里用草稿态模拟「没打开任何会话」）。
	app.applyTurnEvent(turnFinishedEvent(t, background.ID, "completed"))

	loaded, err := store.LoadSession(background.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if !loaded.Unread {
		t.Fatal("background turn completion must mark the session unread even with notifications off")
	}
	if len(badges) == 0 || badges[len(badges)-1] != 1 {
		t.Fatalf("badge should end at 1, got %v", badges)
	}
}

// TestNotifierDrivenUnread_FocusedCurrentSession 用户正在看这个会话、窗口在前台：
// 不产生未读，也不更新角标。
func TestNotifierDrivenUnread_FocusedCurrentSession(t *testing.T) {
	store := newUITestSessionStore(t)
	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	sess, err := store.CreateSession(t.TempDir(), "当前任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	badges := 0
	app.OnUnreadCountChanged = func(int) { badges++ }

	n := notify.New(nil)
	n.SetInput(app.NotificationInput)
	n.SetOnUnread(app.MarkSessionUnreadFromTurn)
	app.Notifier = n

	app.WindowFocused = true
	app.CurrentSession = sess
	app.Draft = false

	app.applyTurnEvent(turnFinishedEvent(t, sess.ID, "completed"))

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.Unread {
		t.Fatal("the focused, open session must not be marked unread")
	}
}

// TestConfigNotificationSettingsView 配置投影的四个字段与策略层偏好一一对应。
func TestConfigNotificationSettingsView(t *testing.T) {
	cfg := config.DefaultConfig()
	v := cfg.DefaultNotificationsSettings()
	if !v.Enabled || !v.Sound || !v.OnAsk || !v.OnAutomation {
		t.Fatalf("defaults should be all on, got %+v", v)
	}

	app := NewChatApp(nil, nil, nil, nil)
	draft := NotificationSettingsDraft{Enabled: true, Sound: false, OnAsk: true, OnAutomation: false}
	if got := draft.Settings(); got.Sound || got.OnAutomation {
		t.Fatalf("draft → settings mismatch: %+v", got)
	}
	if got := app.NotificationsSettings(); got.Enabled == false {
		// 无头构造时应是默认全开（syncPermissionModeFromConfig 已投影）。
		t.Fatalf("default app settings should be enabled, got %+v", got)
	}
}

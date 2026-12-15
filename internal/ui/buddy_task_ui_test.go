package ui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 伙伴任务展示面（胶囊、浮层、会话卡、右侧页签）的渲染与路由回归。

func setupBuddyTaskApp(t *testing.T) (*ChatApp, *session.Session, *session.Session) {
	t.Helper()
	withTempHome(t)
	dir := t.TempDir()
	sessions, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	canonical, err := sessions.CreateSessionWithProject(dir, "Leader", "", "")
	if err != nil {
		t.Fatalf("canonical: %v", err)
	}
	task, err := sessions.CreateSessionWithProject(dir, "调研任务", "", "")
	if err != nil {
		t.Fatalf("task: %v", err)
	}
	task.TaskType = session.BuddyTaskType
	task.Messages = append(task.Messages,
		types.ModelMessage{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent("做一件事"), CreatedAt: time.Now().Add(-2 * time.Minute)},
		types.ModelMessage{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("已完成第一步"), CreatedAt: time.Now().Add(-time.Minute)},
	)
	if err := sessions.SaveSession(task); err != nil {
		t.Fatalf("save task: %v", err)
	}

	bstore, err := buddy.OpenStore(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatalf("buddy store: %v", err)
	}
	t.Cleanup(func() { _ = bstore.Close() })
	ctx := context.Background()
	if err := bstore.CreateProfile(ctx, &buddy.Profile{ID: "leader", DisplayName: "Leader", Status: buddy.StatusActive}); err != nil {
		t.Fatalf("profile: %v", err)
	}
	_ = bstore.LinkSession(ctx, &buddy.Link{BuddyID: "leader", SessionID: canonical.ID, Role: buddy.RoleCanonical})
	_ = bstore.LinkSession(ctx, &buddy.Link{BuddyID: "leader", SessionID: task.ID, Role: buddy.RoleDelegation})

	bsvc, err := buddy.NewService(buddy.Config{
		Store:    bstore,
		Sessions: sessions,
		Agent:    agentservice.New(agentservice.Deps{Store: sessions}),
	})
	if err != nil {
		t.Fatalf("buddy svc: %v", err)
	}
	app := NewChatApp(nil, sessions, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.BuddyService = bsvc
	app.ReloadBuddies()

	app.mu.Lock()
	app.activateSessionLocked(canonical, false)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "帮我查一下 DeepSeek flash 1214", Done: true},
		{ID: 2, Role: types.RoleAssistant, Text: "已经让调研任务去查了。", Done: true},
	}
	app.mu.Unlock()
	return app, canonical, task
}

func TestBuddyTaskCapsuleAndCardRender(t *testing.T) {
	app, _, task := setupBuddyTaskApp(t)
	markSessionRunning(app, task)
	app.mu.Lock()
	app.buddyTaskLive = map[string]*buddyTaskLive{
		task.ID: {
			sessionID: task.ID, buddyID: "leader", title: "调研任务",
			status: buddy.TaskRunRunning, step: 2, activity: "bash go test ./...",
			activityCode: true, startedAt: time.Now().Add(-12 * time.Second), updatedAt: time.Now(),
		},
	}
	app.mu.Unlock()
	app.markBuddyTaskCacheDirty()

	tt := ui.NewTesterWith(app.View, 1100, 820, ui.TesterOptions{})
	tt.Frame()
	tt.Frame()

	if !containsText(tt, "伙伴任务") {
		t.Fatalf("capsule missing: %v", tt.Texts())
	}
	if !containsText(tt, "任务「调研任务」") {
		t.Fatalf("conversation task card missing: %v", tt.Texts())
	}
	if !containsText(tt, "进行中") {
		t.Fatalf("task card status missing: %v", tt.Texts())
	}
	if !containsText(tt, "bash go test ./...") {
		t.Fatalf("task card activity missing: %v", tt.Texts())
	}

	// 点开胶囊：浮层列出任务行。
	app.StatusBuddyTasksOpen = true
	tt.Frame()
	if !containsText(tt, "1 运行中") {
		t.Fatalf("popover summary missing: %v", tt.Texts())
	}
	if !containsText(tt, "查看任务详情") && !tt.HasText("调研任务") {
		t.Fatalf("popover task row missing: %v", tt.Texts())
	}
}

func TestBuddyTaskCardHiddenWhenReportedAndDone(t *testing.T) {
	app, _, task := setupBuddyTaskApp(t)
	app.mu.Lock()
	app.buddyTaskLive = map[string]*buddyTaskLive{
		task.ID: {
			sessionID: task.ID, buddyID: "leader", title: "调研任务",
			status: buddy.TaskRunCompleted, reported: true,
			startedAt: time.Now().Add(-time.Minute), finishedAt: time.Now().Add(-time.Second),
			updatedAt: time.Now().Add(-time.Second),
		},
	}
	app.mu.Unlock()
	app.markBuddyTaskCacheDirty()

	tt := ui.NewTesterWith(app.View, 1100, 820, ui.TesterOptions{})
	tt.Frame()
	if containsText(tt, "任务「调研任务」") {
		t.Fatalf("completed+reported task must yield to the report card: %v", tt.Texts())
	}
	// 胶囊仍在（任务历史可查看），点开能看到已完成任务。
	if !containsText(tt, "伙伴任务") {
		t.Fatalf("capsule should remain after completion: %v", tt.Texts())
	}
}

func TestOpenBuddyTaskTab_LoadsAndStreams(t *testing.T) {
	app, _, task := setupBuddyTaskApp(t)
	markSessionRunning(app, task)

	app.OpenBuddyTaskTab(task.ID, "调研任务")
	tab := app.BuddyTaskTabForSession(task.ID)
	if tab == nil {
		t.Fatal("task tab not opened")
	}
	data, ok := tab.Data.(*BuddyTaskTabData)
	if !ok || data == nil {
		t.Fatalf("unexpected tab data: %T", tab.Data)
	}
	if len(data.Messages) == 0 {
		t.Fatal("task tab should hydrate from the persisted transcript")
	}
	if !data.Streaming {
		t.Fatal("running task tab should stream")
	}

	// 事件续写：tool.start / text 挂到未完成 assistant 行。
	ev := types.TurnEvent{Kind: types.EventToolStart, SessionID: task.ID, At: time.Now()}
	ev.Payload = buddyTaskJSON(t, types.ToolStartPayload{Step: 1, CallID: "c9", Name: "bash", Input: `{"command":"echo hi"}`})
	app.applyBuddyTaskSessionEvent(tab, ev)
	app.applyTurnEvent(types.TurnEvent{Kind: types.EventTurnFinished, SessionID: task.ID, At: time.Now(),
		Payload: buddyTaskJSON(t, types.TurnFinishedPayload{Status: "completed"})})

	if data.Streaming {
		t.Fatal("turn.finished should stop streaming in the tab")
	}
	last := data.Messages[len(data.Messages)-1]
	if last == nil || !last.Done {
		t.Fatalf("last message should be finalized: %+v", last)
	}
	found := false
	for _, tItem := range last.Tools {
		if tItem != nil && tItem.ToolCallID == "c9" {
			found = true
		}
	}
	if !found {
		t.Fatalf("tool card not applied to task tab: %+v", last.Tools)
	}
	_ = context.Background()
}

// 新轮刚起跑、检查点还没写下新用户消息时：历史末尾仍是上一轮的完整回答，
// 不能因为 Streaming=true 就把它翻成运行中（否则新输出会并进旧回答）。
func TestBuddyTaskTabHydrate_DoesNotMarkPreviousTurnRunning(t *testing.T) {
	app, _, task := setupBuddyTaskApp(t)
	markSessionRunning(app, task)

	app.OpenBuddyTaskTab(task.ID, "调研任务")
	tab := app.BuddyTaskTabForSession(task.ID)
	if tab == nil {
		t.Fatal("task tab not opened")
	}
	data, _ := tab.Data.(*BuddyTaskTabData)
	if data == nil || len(data.Messages) == 0 {
		t.Fatalf("tab should hydrate previous transcript: %+v", data)
	}
	last := data.Messages[len(data.Messages)-1]
	if last.Role != types.RoleAssistant || !last.Done {
		t.Fatalf("previous completed turn must stay done: %+v", last)
	}

	// 当前轮已产出检查点（助手消息时间不早于本轮起跑）：应翻回未完成以便续写。
	data2 := &BuddyTaskTabData{SessionID: task.ID, Streaming: true, TurnStartedAt: time.Now()}
	data2.hydrate([]types.ModelMessage{
		{ID: "u2", Role: types.RoleUser, Content: types.NewTextContent("再查一次"), CreatedAt: time.Now()},
		{ID: "a2", Role: types.RoleAssistant, Content: types.NewTextContent("进行中"), CreatedAt: time.Now()},
	})
	last2 := data2.Messages[len(data2.Messages)-1]
	if last2.Role != types.RoleAssistant || last2.Done {
		t.Fatalf("current running tail should be unfinished: %+v", last2)
	}
}

// 事件旁路观察 + 单写落盘：一轮任务跑完后持久化快照应能读到终态。
func TestObserveBuddyTaskEvent_PersistsRun(t *testing.T) {
	app, _, task := setupBuddyTaskApp(t)
	now := time.Now()
	app.observeBuddyTaskEvent(buddyTaskEvent(types.EventTurnStarted, task.ID, now, nil))
	app.observeBuddyTaskEvent(buddyTaskEvent(types.EventToolStart, task.ID, now.Add(time.Second),
		types.ToolStartPayload{Step: 2, CallID: "c1", Name: "bash", Input: `{"command":"echo hi"}`}))
	app.observeBuddyTaskEvent(buddyTaskEvent(types.EventTurnFinished, task.ID, now.Add(2*time.Second),
		types.TurnFinishedPayload{Status: "completed"}))

	ok := waitUntil(t, 3*time.Second, func() bool {
		runs, err := app.BuddyService.TaskRuns(context.Background(), "leader", 10)
		if err != nil || len(runs) == 0 {
			return false
		}
		r := runs[0]
		return r.TaskSessionID == task.ID && r.Status == buddy.TaskRunCompleted && r.Step == 2 && r.Title == "调研任务"
	})
	if !ok {
		runs, _ := app.BuddyService.TaskRuns(context.Background(), "leader", 10)
		t.Fatalf("persisted run missing or wrong: %+v", runs)
	}
}

func buddyTaskEvent(kind types.EventKind, sid string, at time.Time, payload any) types.TurnEvent {
	ev := types.TurnEvent{Kind: kind, SessionID: sid, At: at}
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			panic(err)
		}
		ev.Payload = b
	}
	return ev
}

package ui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

func buddyTaskJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestBuddyTaskFold_ProgressSequence(t *testing.T) {
	live := &buddyTaskLive{status: buddy.TaskRunQueued}
	now := time.Now()

	changed, persist := buddyTaskFoldEvent(live, types.TurnEvent{Kind: types.EventTurnStarted, At: now})
	if !changed || !persist || live.status != buddy.TaskRunRunning {
		t.Fatalf("turn.started: changed=%v persist=%v status=%s", changed, persist, live.status)
	}
	if !live.startedAt.Equal(now) {
		t.Fatalf("startedAt not set")
	}

	// 思考相位只在第一次写文案（高频 delta 不重绘）。
	if changed, _ := buddyTaskFoldEvent(live, types.TurnEvent{Kind: types.EventReasoning, At: now}); !changed || live.activity != "思考中…" {
		t.Fatalf("reasoning phase: %+v", live)
	}
	if changed, _ := buddyTaskFoldEvent(live, types.TurnEvent{Kind: types.EventReasoning, At: now}); changed {
		t.Fatalf("duplicate reasoning delta must not report change")
	}

	// 工具开始：步数 + 工具摘要（复用子代理卡文案规则）+ 等宽标记。
	toolEv := types.TurnEvent{Kind: types.EventToolStart}
	toolEv.Payload = buddyTaskJSON(t, types.ToolStartPayload{Step: 3, CallID: "c1", Name: "bash", Input: `{"command":"go test ./..."}`})
	if changed, persist := buddyTaskFoldEvent(live, toolEv); !changed || !persist {
		t.Fatalf("tool.start: changed=%v persist=%v", changed, persist)
	}
	if live.step != 3 || live.activity != "bash go test ./..." || !live.activityCode {
		t.Fatalf("tool.start fold: %+v", live)
	}

	// 等待确认：审批事件进入 awaiting，settled 回到 running。
	asked := types.TurnEvent{Kind: types.EventPermissionAsked}
	asked.Payload = buddyTaskJSON(t, types.PermissionAskedPayload{ToolName: "bash"})
	if _, _ = buddyTaskFoldEvent(live, asked); live.status != buddy.TaskRunAwaiting || live.activity != "bash 需要确认" {
		t.Fatalf("awaiting fold: %+v", live)
	}
	settled := types.TurnEvent{Kind: types.EventPermissionSettled}
	settled.Payload = buddyTaskJSON(t, types.InteractionSettledPayload{RequestID: "r1"})
	if _, _ = buddyTaskFoldEvent(live, settled); live.status != buddy.TaskRunRunning {
		t.Fatalf("settled should return to running: %+v", live)
	}

	// 429 重试：状态与文案都要可读。
	retry := types.TurnEvent{Kind: types.EventRetrying}
	retry.Payload = buddyTaskJSON(t, types.RetryingPayload{Kind: "adapter_retry", Attempt: 2, WaitMs: 30000, StatusCode: 429})
	if _, _ = buddyTaskFoldEvent(live, retry); live.status != buddy.TaskRunRetrying || live.activity != "模型限流，30s 后重试（第 2 次）" {
		t.Fatalf("retry fold: %+v", live)
	}
	// 重试成功后收到正文：回到运行态而不是卡在「重试中」。
	text := types.TurnEvent{Kind: types.EventText}
	text.Payload = buddyTaskJSON(t, types.DeltaPayload{Text: "hi"})
	if _, _ = buddyTaskFoldEvent(live, text); live.status != buddy.TaskRunRunning {
		t.Fatalf("text after retry should clear retrying: %+v", live)
	}

	// 终态分类：completed / error / cancelled。
	fin := types.TurnEvent{Kind: types.EventTurnFinished, At: now.Add(time.Minute)}
	fin.Payload = buddyTaskJSON(t, types.TurnFinishedPayload{Status: "completed"})
	if _, _ = buddyTaskFoldEvent(live, fin); live.status != buddy.TaskRunCompleted || !live.finishedAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("completed fold: %+v", live)
	}

	failed := &buddyTaskLive{status: buddy.TaskRunRunning}
	finErr := types.TurnEvent{Kind: types.EventTurnFinished}
	finErr.Payload = buddyTaskJSON(t, types.TurnFinishedPayload{Status: "error", ErrTitle: "请求超时"})
	if _, _ = buddyTaskFoldEvent(failed, finErr); failed.status != buddy.TaskRunFailed || failed.errText != "请求超时" {
		t.Fatalf("error fold: %+v", failed)
	}
	stopped := &buddyTaskLive{status: buddy.TaskRunRunning}
	finStop := types.TurnEvent{Kind: types.EventTurnFinished}
	finStop.Payload = buddyTaskJSON(t, types.TurnFinishedPayload{Status: "cancelled"})
	if _, _ = buddyTaskFoldEvent(stopped, finStop); stopped.status != buddy.TaskRunStopped {
		t.Fatalf("cancel fold: %+v", stopped)
	}
}

func TestBuddyTaskFold_ReportedFlagHidesCompletedCard(t *testing.T) {
	live := &buddyTaskLive{status: buddy.TaskRunRunning}
	rep := types.TurnEvent{Kind: types.EventToolEnd}
	rep.Payload = buddyTaskJSON(t, types.ToolEndPayload{Step: 4, CallID: "r", Name: "ReportToBuddy"})
	_, _ = buddyTaskFoldEvent(live, rep)
	if !live.reported {
		t.Fatalf("ReportToBuddy tool.end must mark reported")
	}
	fin := types.TurnEvent{Kind: types.EventTurnFinished, At: time.Now().Add(-time.Second)}
	fin.Payload = buddyTaskJSON(t, types.TurnFinishedPayload{Status: "completed"})
	_, _ = buddyTaskFoldEvent(live, fin)

	view := buddyTaskView{Status: live.status, Reported: live.reported, FinishedAt: live.finishedAt}
	if out := conversationBuddyTaskCards([]buddyTaskView{view}, time.Now()); len(out) != 0 {
		t.Fatalf("completed+reported task must not render conversation card: %+v", out)
	}
	// 未回报的完成会停留展示。
	view.Reported = false
	if out := conversationBuddyTaskCards([]buddyTaskView{view}, time.Now()); len(out) != 1 {
		t.Fatalf("unreported completed task should linger: %+v", out)
	}
	// 超过停留时长后消失。
	if out := conversationBuddyTaskCards([]buddyTaskView{view}, time.Now().Add(buddyTaskLinger+time.Second)); len(out) != 0 {
		t.Fatalf("linger window should expire")
	}
	// 进行中的任务卡始终显示。
	running := buddyTaskView{Status: buddy.TaskRunRunning}
	if out := conversationBuddyTaskCards([]buddyTaskView{running}, time.Now()); len(out) != 1 {
		t.Fatalf("running task must always show")
	}
}

func TestBuddyTaskView_MetaAndLabels(t *testing.T) {
	running := buddyTaskView{Status: buddy.TaskRunRunning, Step: 3, StartedAt: time.Now().Add(-12 * time.Second), Elapsed: 12 * time.Second}
	if running.statusLabel() != "进行中" {
		t.Fatalf("label=%s", running.statusLabel())
	}
	if got := running.metaText(); got != "3 步 · 12s" {
		t.Fatalf("meta=%q", got)
	}
	awaiting := buddyTaskView{Status: buddy.TaskRunAwaiting, Activity: "bash 需要确认"}
	if awaiting.statusLabel() != "等待确认" || awaiting.bodyText() != "bash 需要确认" {
		t.Fatalf("awaiting view: %+v", awaiting)
	}
	failed := buddyTaskView{Status: buddy.TaskRunFailed, Error: "请求超时"}
	if failed.bodyText() != "本轮失败：请求超时" {
		t.Fatalf("failed body=%q", failed.bodyText())
	}
}

// 组装视图：会话 link 清单 + 持久化快照 + 内存实时 fold 的合并与重启遗留收口。
func TestComposeBuddyTaskViews_MergesPersistedAndRestartStale(t *testing.T) {
	dir := t.TempDir()
	sessions, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	canonical, _ := sessions.CreateSessionWithProject(dir, "Leader", "", "")
	taskA, _ := sessions.CreateSessionWithProject(dir, "运行中的任务", "", "")
	taskB, _ := sessions.CreateSessionWithProject(dir, "上次遗留的任务", "", "")
	taskB.TaskType = session.BuddyTaskType
	_ = sessions.SaveSession(taskB)

	bstore, err := buddy.OpenStore(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatalf("buddy store: %v", err)
	}
	t.Cleanup(func() { _ = bstore.Close() })
	ctx := context.Background()
	_ = bstore.CreateProfile(ctx, &buddy.Profile{ID: "leader", DisplayName: "Leader", Status: buddy.StatusActive})
	_ = bstore.LinkSession(ctx, &buddy.Link{BuddyID: "leader", SessionID: canonical.ID, Role: buddy.RoleCanonical})
	_ = bstore.LinkSession(ctx, &buddy.Link{BuddyID: "leader", SessionID: taskA.ID, Role: buddy.RoleDelegation})
	_ = bstore.LinkSession(ctx, &buddy.Link{BuddyID: "leader", SessionID: taskB.ID, Role: buddy.RoleDelegation})

	// taskB：上一进程留下的「运行中」快照（重启后没有内存实时态，应收口为已停止）。
	if err := bstore.SaveTaskRun(ctx, &buddy.TaskRun{
		TaskSessionID: taskB.ID, BuddyID: "leader", Title: "上次遗留的任务",
		Status: buddy.TaskRunRunning, StartedAt: time.Now().Add(-time.Hour),
		UpdatedAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("save run: %v", err)
	}

	app := NewChatApp(nil, sessions, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	bsvc, err := buddy.NewService(buddy.Config{
		Store:    bstore,
		Sessions: sessions,
		Agent:    agentservice.New(agentservice.Deps{Store: sessions}),
	})
	if err != nil {
		t.Fatalf("buddy svc: %v", err)
	}
	app.BuddyService = bsvc
	app.ReloadBuddies()

	app.mu.Lock()
	app.activateSessionLocked(canonical, false)
	app.mu.Unlock()

	// taskA：本进程实时 fold + seat running。
	markSessionRunning(app, taskA)
	app.mu.Lock()
	app.buddyTaskLive = map[string]*buddyTaskLive{
		taskA.ID: {
			sessionID: taskA.ID, buddyID: "leader", title: "运行中的任务",
			status: buddy.TaskRunRunning, step: 2, activity: "bash go test ./...",
			activityCode: true, startedAt: time.Now().Add(-5 * time.Second), updatedAt: time.Now(),
		},
	}
	app.mu.Unlock()

	views := app.currentBuddyTasks()
	if len(views) != 2 {
		t.Fatalf("views = %d (%+v), want 2", len(views), views)
	}
	// 进行态排在前面。
	if views[0].SessionID != taskA.ID || views[0].Status != buddy.TaskRunRunning {
		t.Fatalf("running task first: %+v", views[0])
	}
	if views[0].Step != 2 || views[0].Activity != "bash go test ./..." {
		t.Fatalf("live fold not merged: %+v", views[0])
	}
	// 重启遗留的运行中快照在没有实时态时收口为已停止。
	if views[1].SessionID != taskB.ID || views[1].Status != buddy.TaskRunStopped {
		t.Fatalf("stale persisted run must become stopped: %+v", views[1])
	}

	// 等待确认覆盖：awaitingSessions 来自每帧重算的展示投影。
	app.awaitingSessions = awaitingSessions{taskA.ID: true}
	views = app.currentBuddyTasks()
	if views[0].Status != buddy.TaskRunAwaiting {
		t.Fatalf("awaiting overlay failed: %+v", views[0])
	}
	app.awaitingSessions = nil

	// 重试中：seat 仍是 running（模型退避期间轮次没结束），不能被覆盖成「进行中」。
	app.mu.Lock()
	app.buddyTaskLive[taskA.ID].status = buddy.TaskRunRetrying
	app.buddyTaskLive[taskA.ID].activity = "模型限流，30s 后重试（第 2 次）"
	app.mu.Unlock()
	views = app.currentBuddyTasks()
	if views[0].Status != buddy.TaskRunRetrying {
		t.Fatalf("retrying must survive running overlay: %+v", views[0])
	}
	if views[0].bodyText() != "模型限流，30s 后重试（第 2 次）" {
		t.Fatalf("retry activity lost: %q", views[0].bodyText())
	}
}

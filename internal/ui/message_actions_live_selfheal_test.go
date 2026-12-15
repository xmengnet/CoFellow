package ui

import (
	"context"
	"testing"
	"time"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/core/types"
)

// 外部提交在后台起跑 → 打开运行中会话：live 必须挂上且行 ID 不与历史撞号；
// activeAssist 缺失时要能自愈建占位（否则增量全丢，直到收尾才看到结果）。
func TestActivateSessionLocked_SelfHealAndUniqueLiveID(t *testing.T) {
	model := newGatedModel()
	app, store, a, b := newReproApp(t, model)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()

	if _, err := app.Service.Submit(context.Background(), agentservice.Submission{
		SessionID:   b.ID,
		Content:     types.NewTextContent("委派任务"),
		DisplayText: "委派任务",
		Channel:     "buddy:test",
	}); err != nil {
		t.Fatalf("submit: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(b.ID)
	})
	waitUntil(t, 2*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		live := app.activeAssist[b.ID]
		return live != nil
	})

	// 模拟登记丢失（外部驱动 / UI 状态丢失等）：打开运行中会话必须自愈。
	app.mu.Lock()
	delete(app.activeAssist, b.ID)
	app.mu.Unlock()

	loaded, err := store.LoadSession(b.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	app.mu.Lock()
	app.activateSessionLocked(loaded, true)
	live := app.activeAssist[b.ID]
	ids := make(map[int]int, len(app.Messages))
	for _, m := range app.Messages {
		if m != nil {
			ids[m.ID]++
		}
	}
	var liveInList bool
	for _, m := range app.Messages {
		if m == live && live != nil {
			liveInList = true
		}
	}
	dup := 0
	for _, n := range ids {
		if n > 1 {
			dup++
		}
	}
	app.mu.Unlock()
	if live == nil {
		t.Fatal("open running session must self-heal the live assist placeholder")
	}
	if !liveInList {
		t.Fatal("self-healed live message must be attached to the message list")
	}
	if dup != 0 {
		t.Fatalf("duplicate message IDs after hydrate: %v", ids)
	}

	// 增量继续写进自愈占位。
	app.AppendTextStreamFor(b.ID, "后续输出")
	app.mu.Lock()
	got := app.activeAssist[b.ID].Text
	app.mu.Unlock()
	if got == "" {
		t.Fatal("streaming deltas must land in the self-healed live message")
	}
	// 模拟展示上下文（pendingByRef）也丢失：自愈出来的孤儿占位必须在收尾时被置 Done，
	// 否则它会永远停在未完成态。
	app.mu.Lock()
	liveRef := app.activeAssist[b.ID]
	app.pendingByRef = map[string]*pendingTurnUI{}
	app.mu.Unlock()
	model.finish()
	waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(b.ID)
	})
	app.mu.Lock()
	orphanDone := liveRef != nil && liveRef.Done
	cleared := app.activeAssist[b.ID] == nil
	app.mu.Unlock()
	if !orphanDone || !cleared {
		t.Fatalf("orphan self-healed live must be finalized: done=%v cleared=%v", orphanDone, cleared)
	}
}

// 自愈占位优先接管 hydrate 末尾的本轮半成品，避免「历史半截 + 空占位」画两遍。
func TestActivateSessionLocked_SelfHealAdoptsHydratedTail(t *testing.T) {
	model := newGatedModel()
	app, store, a, b := newReproApp(t, model)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	markSessionRunning(app, b)

	loaded, err := store.LoadSession(b.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	loaded.Messages = append(loaded.Messages,
		types.ModelMessage{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent("问题"), CreatedAt: time.Now()},
		types.ModelMessage{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("半成品"), CreatedAt: time.Now().Add(time.Millisecond)},
	)
	if err := store.SaveSession(loaded); err != nil {
		t.Fatalf("save: %v", err)
	}

	app.mu.Lock()
	app.activateSessionLocked(loaded, true)
	live := app.activeAssist[b.ID]
	count := len(app.Messages)
	app.mu.Unlock()
	if live == nil || live.Text != "半成品" {
		t.Fatalf("hydrated running tail should be adopted as live: %+v", live)
	}
	if count != 2 {
		t.Fatalf("same turn must not appear twice: messages=%d", count)
	}
	model.finish()
	app.mu.Lock()
	app.pendingByRef = map[string]*pendingTurnUI{}
	app.mu.Unlock()
}

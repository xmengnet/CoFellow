package ui

import (
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 后台子代理完成后开启的 WakeTurn 轮必须作为独立轮次，
// 独立的 UI 轮次、独立「已工作 Y」折叠段与自己的时间起点，绝不并进上一轮、
// 也绝不把等待子代理的间隔算进任何一轮工时。
func TestHydrateMessages_WakeTurnStartsIndependentTurn(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 18, 0, 0, 0, time.Local)
	// 第 1 轮：t0 提问，t0+30s 派完子代理并收尾；子代理跑了 3 分钟后才唤醒。
	wakeAt := t0.Add(3*time.Minute + 30*time.Second)
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("派子代理调研"), CreatedAt: t0},
		{Role: types.RoleAssistant, Content: types.NewTextContent("已派出 3 个子代理"), CreatedAt: t0.Add(30 * time.Second)},
		{Role: types.RoleUser, Synthetic: true, WakeTurn: true, Content: types.NewTextContent("<task-notification>done</task-notification>"), CreatedAt: wakeAt},
		{Role: types.RoleAssistant, Content: types.NewTextContent("汇总子代理结果"), CreatedAt: wakeAt.Add(12 * time.Second)},
	}

	msgs := hydrateMessages(history, hydrateOptions{})

	var assistants []*ChatMessageItem
	var notices int
	for _, m := range msgs {
		switch m.Role {
		case types.RoleUser:
			if strings.Contains(m.Text, "task-notification") {
				t.Fatalf("wake notification must not render as a user bubble: %+v", m)
			}
		case types.RoleSystem:
			if m.Notice != "" {
				notices++
			}
		case types.RoleAssistant:
			assistants = append(assistants, m)
		}
	}
	if notices != 1 {
		t.Fatalf("expected 1 subagent-done notice row, got %d (msgs=%+v)", notices, msgs)
	}
	if len(assistants) != 2 {
		t.Fatalf("expected 2 independent assistant turns, got %d", len(assistants))
	}
	first, second := assistants[0], assistants[1]
	if first.TurnDurationMs != 30*time.Second {
		t.Fatalf("first turn duration = %v, want 30s (must not include wake wait)", first.TurnDurationMs)
	}
	if first.Text != "已派出 3 个子代理" {
		t.Fatalf("first turn text polluted by wake turn: %q", first.Text)
	}
	if second.TurnDurationMs != 12*time.Second {
		t.Fatalf("wake turn duration = %v, want 12s (own start, not original question)", second.TurnDurationMs)
	}
	if second.Text != "汇总子代理结果" {
		t.Fatalf("wake turn text = %q", second.Text)
	}
}

// 轮内 steer 注入的通知（Synthetic 但 WakeTurn=false）属于当前轮内部，
// 不能切开轮次或重置 turnStartedAt。
func TestHydrateMessages_InTurnSyntheticNotificationDoesNotSplitTurn(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 18, 0, 0, 0, time.Local)
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("跑任务"), CreatedAt: t0},
		{Role: types.RoleAssistant, Content: types.NewTextContent("中途旁白"), ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "Bash"}}, CreatedAt: t0.Add(5 * time.Second)},
		{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok"), CreatedAt: t0.Add(6 * time.Second)},
		{Role: types.RoleUser, Synthetic: true, Content: types.NewTextContent("<task-notification>in-turn</task-notification>"), CreatedAt: t0.Add(10 * time.Second)},
		{Role: types.RoleAssistant, Content: types.NewTextContent("最终回复"), CreatedAt: t0.Add(20 * time.Second)},
	}

	msgs := hydrateMessages(history, hydrateOptions{})
	var assistants []*ChatMessageItem
	for _, m := range msgs {
		if m.Role == types.RoleAssistant {
			assistants = append(assistants, m)
		}
	}
	if len(assistants) != 1 {
		t.Fatalf("in-turn synthetic notification must not split turn, got %d assistants", len(assistants))
	}
	if got := assistants[0].TurnDurationMs; got != 20*time.Second {
		t.Fatalf("turn duration = %v, want 20s", got)
	}
}

// usage 绑定时，唤醒轮用自己的 TurnStartedAt 作为匹配窗口起点，
// 且上一轮 usage 不会串到唤醒轮上、唤醒轮 usage 也不会盖到上一轮上。
func TestApplyTurnUsagesToMessages_WakeTurnBindsOwnUsageWithoutInheritingPrevUser(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 18, 0, 0, 0, time.Local)
	wakeAt := t0.Add(4 * time.Minute)
	msgs := []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "原始提问", CreatedAt: t0, Done: true},
		{ID: 2, Role: types.RoleAssistant, Text: "第一轮答复", CreatedAt: t0.Add(30 * time.Second), TurnStartedAt: t0, Done: true},
		{ID: 3, Role: types.RoleSystem, Notice: "子智能体任务完成，继续处理结果", CreatedAt: wakeAt, Done: true},
		{ID: 4, Role: types.RoleAssistant, Text: "唤醒轮答复", CreatedAt: wakeAt.Add(40 * time.Second), TurnStartedAt: wakeAt, Done: true},
	}
	usages := []types.TurnUsageRecord{
		{TurnID: "turn-1", StartedAt: t0, CompletedAt: t0.Add(30 * time.Second), DurationMs: 30_000},
		{TurnID: "turn-2", StartedAt: wakeAt, CompletedAt: wakeAt.Add(40 * time.Second), DurationMs: 40_000},
	}

	out := applyTurnUsagesToMessages(msgs, usages, 128000, nil)
	var assistants []*ChatMessageItem
	for _, m := range out {
		if m.Role == types.RoleAssistant && !m.Failed {
			assistants = append(assistants, m)
		}
	}
	if len(assistants) != 2 {
		t.Fatalf("expected 2 assistant turns after usage binding, got %d", len(assistants))
	}
	if assistants[0].TurnDurationMs != 30*time.Second {
		t.Fatalf("turn 1 duration = %v, want 30s", assistants[0].TurnDurationMs)
	}
	if assistants[1].TurnDurationMs != 40*time.Second {
		t.Fatalf("wake turn duration = %v, want 40s (not bound to turn-1 or full span)", assistants[1].TurnDurationMs)
	}
}

// 完成态没有 TurnDurationMs 时不能继续读当前时钟。
func TestTurnElapsed_DoneMessageDoesNotUseWallClock(t *testing.T) {
	m := &ChatMessageItem{
		Done:          true,
		TurnStartedAt: time.Now().Add(-5 * time.Minute),
	}
	if got := m.turnElapsed(); got != 0 {
		t.Fatalf("done message turnElapsed = %v, want 0 (no wall clock for finished turns)", got)
	}
	m.Done = false
	if got := m.turnElapsed(); got < 4*time.Minute {
		t.Fatalf("running message turnElapsed = %v, want live elapsed", got)
	}
}

// 端到端回归：上一轮已结束后触发后台唤醒轮，用户在唤醒轮运行中切走再切回，
// 上一轮的正文与「已工作 X」必须原样保留，不被剥掉、不被合并、不被重算。
func TestActivateSession_WakeTurnRunningKeepsPreviousTurnDuration(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }

	t0 := time.Now().Add(-5 * time.Minute).Truncate(time.Millisecond)
	wakeAt := t0.Add(3 * time.Minute)
	sess := &session.Session{
		ID: "sess_wake_live",
		Messages: []types.ModelMessage{
			{ID: "m0", Role: types.RoleUser, Content: types.NewTextContent("派子代理"), CreatedAt: t0},
			{ID: "m1", Role: types.RoleAssistant, Content: types.NewTextContent("3 个子智能体还在后台分析中"), CreatedAt: t0.Add(30 * time.Second)},
			{ID: "m2", Role: types.RoleUser, Synthetic: true, WakeTurn: true, Content: types.NewTextContent("<task-notification>child done</task-notification>"), CreatedAt: wakeAt},
		},
		TurnUsages: []types.TurnUsageRecord{
			{TurnID: "u1", StartedAt: t0, CompletedAt: t0.Add(30 * time.Second), DurationMs: 30_000},
		},
	}

	// 正在运行的唤醒轮活跃 assistant（已经跑了一部分增量）
	live := &ChatMessageItem{
		ID:            99,
		Role:          types.RoleAssistant,
		Done:          false,
		TurnStartedAt: wakeAt,
	}
	appendText(live, "正在汇总")
	rebuildDerived(live)
	app.setActiveAssistLocked(sess.ID, live)

	app.activateSessionLocked(sess, false)

	var assistants []*ChatMessageItem
	for _, m := range app.Messages {
		if m.Role == types.RoleAssistant {
			assistants = append(assistants, m)
		}
	}
	if len(assistants) != 2 {
		t.Fatalf("expected previous finished turn + live wake turn, got %d assistants (%+v)", len(assistants), app.Messages)
	}
	prev, active := assistants[0], assistants[1]
	if prev.TurnDurationMs != 30*time.Second || prev.Text != "3 个子智能体还在后台分析中" || !prev.Done {
		t.Fatalf("previous turn modified by wake turn: dur=%v text=%q done=%v", prev.TurnDurationMs, prev.Text, prev.Done)
	}
	if active != live || active.Done || active.TurnDurationMs != 0 {
		t.Fatalf("live wake turn not attached cleanly: %+v", active)
	}
}

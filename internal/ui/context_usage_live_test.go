package ui

import (
	"testing"
	"time"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 本文件回归「上下文容量面板随每次模型调用实时更新」。
//
// 改造前容量快照（LastPromptTokens / LastBreakdown / 缓存命中）只在整轮收尾
// （onSubmissionFinished）赋值：一轮跑几分钟，圆环全程不动，压缩回落也要等收尾。
// 现在对齐原版 ZCode（product-projection.ts 在 ModelComplete 里直接写
// contextWindowState.usedTokens）：model.step 事件即更新，压缩成功即回落。

// stepEvent 构造一个带 SessionID 的 model.step 事件。
func stepEvent(t *testing.T, sessionID string, step types.StepUsage) types.TurnEvent {
	t.Helper()
	ev := turnEventWith(t, types.EventModelStep, step)
	ev.SessionID = sessionID
	return ev
}

// compactedEvent 构造一个带 SessionID 的 context.compacted 事件。
func compactedEvent(t *testing.T, sessionID string, p types.ContextCompactedPayload) types.TurnEvent {
	t.Helper()
	ev := turnEventWith(t, types.EventContextCompacted, p)
	ev.SessionID = sessionID
	return ev
}

// newUsageTestApp 构造带当前会话与活跃 assistant 消息的 app。
func newUsageTestApp(t *testing.T, sessionID string) (*ChatApp, *ChatMessageItem) {
	t.Helper()
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentContextWindow = 100000
	app.CurrentSession = &session.Session{ID: sessionID}
	live := &ChatMessageItem{ID: 1, Role: types.RoleAssistant, Done: false}
	app.mu.Lock()
	app.setActiveAssistLocked(sessionID, live)
	app.mu.Unlock()
	return app, live
}

// TestModelStepUpdatesContextUsageImmediately：model.step 事件后 contextUsage()
// 立即返回该步的 ContextTokens，不依赖 turn.finished。
func TestModelStepUpdatesContextUsageImmediately(t *testing.T) {
	app, live := newUsageTestApp(t, "sess")

	app.applyTurnEvent(stepEvent(t, "sess", types.StepUsage{
		StartedAt: time.Now(), InputTokens: 30000, ContextTokens: 30000,
		CachedTokens: 24000, OutputTokens: 500,
	}))

	if len(live.UsageSteps) != 1 {
		t.Fatalf("UsageSteps = %d, want 1", len(live.UsageSteps))
	}
	used, window, _ := app.contextUsage()
	if used != 30000 {
		t.Fatalf("used = %d, want 30000 (step value, applied before turn finished)", used)
	}
	if window != 100000 {
		t.Fatalf("window = %d, want 100000", window)
	}
}

// TestContextUsageGrowsAcrossSteps：多步轮次中 used 随步递增（每步覆盖为该步值）。
func TestContextUsageGrowsAcrossSteps(t *testing.T) {
	app, _ := newUsageTestApp(t, "sess")

	app.applyTurnEvent(stepEvent(t, "sess", types.StepUsage{ContextTokens: 20000}))
	used, _, _ := app.contextUsage()
	if used != 20000 {
		t.Fatalf("after step1 used = %d, want 20000", used)
	}
	app.applyTurnEvent(stepEvent(t, "sess", types.StepUsage{ContextTokens: 45000}))
	used, _, _ = app.contextUsage()
	if used != 45000 {
		t.Fatalf("after step2 used = %d, want 45000", used)
	}
	app.applyTurnEvent(stepEvent(t, "sess", types.StepUsage{ContextTokens: 68000}))
	used, _, _ = app.contextUsage()
	if used != 68000 {
		t.Fatalf("after step3 used = %d, want 68000", used)
	}
}

// TestModelStepUpdatesBreakdown：step 带 Breakdown 时 LastBreakdown 同步刷新，
// 分类占比条在轮次运行中就能显示。
func TestModelStepUpdatesBreakdown(t *testing.T) {
	app, _ := newUsageTestApp(t, "sess")

	app.applyTurnEvent(stepEvent(t, "sess", types.StepUsage{
		ContextTokens: 30000,
		Breakdown: &types.ContextBreakdown{
			Messages: 20000, SystemTools: 6000, Skills: 2000, SystemPrompt: 2000, Total: 30000,
		},
	}))

	if app.LastBreakdown.Total != 30000 || app.LastBreakdown.Messages != 20000 {
		t.Fatalf("LastBreakdown = %+v, want step breakdown", app.LastBreakdown)
	}
}

// TestContextCompactedDropsUsageImmediately：压缩成功（PostTokens>0）后圆环
// 立即回落到 PostTokens，分类占用作废（对齐原版 :6033）。
func TestContextCompactedDropsUsageImmediately(t *testing.T) {
	app, _ := newUsageTestApp(t, "sess")
	app.LastPromptTokens = 90000
	app.LastBreakdown = loop.ContextBreakdown{Messages: 90000, Total: 90000}

	app.applyTurnEvent(compactedEvent(t, "sess", types.ContextCompactedPayload{
		Trigger: "auto", PreTokens: 90000, PostTokens: 12000,
	}))

	used, _, _ := app.contextUsage()
	if used != 12000 {
		t.Fatalf("used = %d, want 12000 (postTokens) right after compaction", used)
	}
	if !app.LastBreakdown.IsZero() {
		t.Fatalf("LastBreakdown = %+v, want zeroed (stale projection)", app.LastBreakdown)
	}
}

// TestCompactedWithoutPostTokensKeepsUsage：没有 PostTokens 的压缩通知
// （如 rapid-refill 熔断的 blocked 提示）不能把水位清零。
func TestCompactedWithoutPostTokensKeepsUsage(t *testing.T) {
	app, _ := newUsageTestApp(t, "sess")
	app.LastPromptTokens = 90000

	app.applyTurnEvent(compactedEvent(t, "sess", types.ContextCompactedPayload{Trigger: "blocked"}))

	used, _, _ := app.contextUsage()
	if used != 90000 {
		t.Fatalf("used = %d, want 90000 (blocked notice must not reset usage)", used)
	}
}

// TestModelStepFromOtherSessionDoesNotTouchUsage：非当前会话的 step 事件
// 不改变当前圆环（后台会话/侧聊轮次不污染主会话面板）。
func TestModelStepFromOtherSessionDoesNotTouchUsage(t *testing.T) {
	app, _ := newUsageTestApp(t, "sess")
	app.LastPromptTokens = 10000

	app.applyTurnEvent(stepEvent(t, "sess_other", types.StepUsage{ContextTokens: 99000}))
	app.applyTurnEvent(compactedEvent(t, "sess_other", types.ContextCompactedPayload{
		Trigger: "auto", PreTokens: 99000, PostTokens: 500,
	}))

	used, _, _ := app.contextUsage()
	if used != 10000 {
		t.Fatalf("used = %d, want 10000 (background session events must not leak)", used)
	}
}

// TestDraftIgnoresPreviousSessionUsage：用户切到「新任务」草稿后，前一个会话
// 的步事件与收尾都不能把容量快照写回草稿视图——草稿没有任何数据，圆环必须隐藏。
//
// 用户报障：前一个会话完成后，还没开始的新会话会显示上下文容量。
// 根因是收尾/步事件曾无条件写 LastPromptTokens/LastBreakdown；现在
// onSubmissionFinished 用 onScreen 守卫、step/compacted 用 CurrentSession 守卫。
func TestDraftIgnoresPreviousSessionUsage(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_a"}
	app.CurrentContextWindow = 64000
	app.LastPromptTokens = 50000
	app.LastBreakdown = loop.ContextBreakdown{Messages: 50000, Total: 50000}

	app.onSubmissionStarted("sess_a", agentservice.Submission{
		SessionID: "sess_a", ClientRef: "ref_a", DisplayText: "hi",
	})
	app.enterDraft("", "", t.TempDir())

	// 草稿态：容量快照必须清零。
	if used, _, _ := app.contextUsage(); used != 0 {
		t.Fatalf("draft usage = %d, want 0", used)
	}

	// 前一个会话的步事件在草稿态到达：不能写回。
	app.applyTurnEvent(stepEvent(t, "sess_a", types.StepUsage{
		StartedAt: time.Now(), InputTokens: 60000, ContextTokens: 60000,
	}))
	if used, _, _ := app.contextUsage(); used != 0 {
		t.Fatalf("draft usage after background step = %d, want 0", used)
	}

	// 前一个会话收尾：同样不能写回。
	app.onSubmissionFinished("sess_a", agentservice.Submission{
		SessionID: "sess_a", ClientRef: "ref_a",
	}, agentservice.TurnDone{
		Outcome: agentsession.TurnOutcome{
			History: []types.ModelMessage{
				{Role: types.RoleUser, Content: types.NewTextContent("hi")},
				{Role: types.RoleAssistant, Content: types.NewTextContent("hello")},
			},
			LastPromptTokens: 60000,
			Breakdown:        types.ContextBreakdown{Messages: 60000, Total: 60000},
		},
	})
	if used, _, _ := app.contextUsage(); used != 0 {
		t.Fatalf("draft usage after background finish = %d, want 0", used)
	}
}

// TestModelStepCacheRatioFollowsStep：运行中的缓存命中率按单步口径刷新；
// 收尾后仍按整轮口径（LastTotalInputTokens/LastCachedTokens）恢复。
func TestModelStepCacheRatioFollowsStep(t *testing.T) {
	app, _ := newUsageTestApp(t, "sess")

	// 单步：cached 24000 / input 30000 = 80%
	app.applyTurnEvent(stepEvent(t, "sess", types.StepUsage{
		ContextTokens: 30000, InputTokens: 30000, CachedTokens: 24000,
	}))
	if ratio := app.cachedRatio(); ratio < 79.9 || ratio > 80.1 {
		t.Fatalf("running cache ratio = %f, want ~80.0", ratio)
	}

	// 整轮收尾口径：总 cached / 总 input = 83.3%（onSubmissionFinished 的语义）。
	// 收尾会 clearStepUsageLocked 清掉单步口径，命中率回到整轮平均。
	app.LastTotalInputTokens = 1200000
	app.LastCachedTokens = 1000000
	app.clearStepUsageLocked()
	if ratio := app.cachedRatio(); ratio < 83.0 || ratio > 84.0 {
		t.Fatalf("finished cache ratio = %f, want ~83.3", ratio)
	}
}

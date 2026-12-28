package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/locales"
)

// waitForTurnIdle 等待后台轮次结束。无头测试的 Dispatcher 是直接执行，
// 如果测试在轮次协程仍写 assistMsg 时立刻 Frame，会和 View 读同一字段触发 race。
func waitForTurnIdle(t *testing.T, app *ChatApp) {
	t.Helper()
	waitForTurnIdlePumping(t, app, nil)
}

// waitForTurnIdlePumping 与 waitForTurnIdle 相同，但在每次轮询前调用 pump。
// 使用 testUIDispatcher 的用例必须把队列里的收尾闭包跑起来：清 activeAssist
// 的动作在投递闭包里，只轮询不排空会一直等到超时。
func waitForTurnIdlePumping(t *testing.T, app *ChatApp, pump func()) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pump != nil {
			pump()
		}
		app.mu.Lock()
		noAssist := app.activeAssistMsg == nil
		app.mu.Unlock()
		// IsStreamingSnapshot 自带锁，不能套在 app.mu 里调用。
		if !app.IsStreamingSnapshot() && noAssist {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("turn did not finish")
}

// 加载历史会话时，user 之后连续的 assistant/tool 必须聚合为一轮：
// 只出现一份 TurnHeader 与操作栏，tool 结果进工具卡而不是正文。
func TestChatApp_HydrateGroupsToolStepsAndDedupesActions(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "工具轮次")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.ModelMessageContent{IsText: true, Text: "system prompt"}},
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "帮我执行任务"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "我先执行命令"},
			ToolCalls: []types.ModelToolCall{
				{ID: "call_1", Name: "bash", Input: []byte(`{"command":"pwd"}`)},
			},
		},
		{Role: types.RoleTool, ToolCallID: "call_1", Content: types.ModelMessageContent{IsText: true, Text: "工具输出内容"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "最终完成"}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	if len(app.Messages) != 2 {
		t.Fatalf("expected user + one aggregated assistant turn, got %d", len(app.Messages))
	}
	user, assist := app.Messages[0], app.Messages[1]
	if user.Role != types.RoleUser || user.SourceIndex != 1 {
		t.Fatalf("unexpected user message: %+v", user)
	}
	if assist.Role != types.RoleAssistant || assist.SourceIndex != 4 {
		t.Fatalf("unexpected assistant message: %+v", assist)
	}
	if !strings.Contains(assist.Text, "我先执行命令") || !strings.Contains(assist.Text, "最终完成") {
		t.Fatalf("assistant text did not merge turn steps: %q", assist.Text)
	}
	if strings.Contains(assist.Text, "工具输出内容") {
		t.Fatalf("tool result leaked into assistant body: %q", assist.Text)
	}
	if len(assist.Tools) != 1 || assist.Tools[0].Output != "工具输出内容" {
		t.Fatalf("tool result not attached to tool card: %+v", assist.Tools)
	}
	if !assist.Done {
		t.Fatal("complete turn should be marked Done")
	}

	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 轮次顶部的「已完成本轮工作」横条已按规范移除，过程折叠为「已工作」
	if got := countLabels(tt.Texts(), "已完成本轮工作"); got != 0 {
		t.Fatalf("expected '已完成本轮工作' to be removed, got %d", got)
	}
	if !tt.HasText("已工作 不到 1 秒") && !strings.Contains(strings.Join(tt.Texts(), "\n"), "已工作") {
		t.Fatalf("expected fold header '已工作' in output: %q", tt.Texts())
	}
	if got := countLabels(tt.Texts(), "Copy response"); got != 1 {
		t.Fatalf("expected exactly 1 copy action, got %d", got)
	}
	if got := countLabels(tt.Texts(), "Retry"); got != 1 {
		t.Fatalf("expected exactly 1 retry action, got %d", got)
	}
	if got := countLabels(tt.Texts(), "Branch to new chat"); got != 1 {
		t.Fatalf("expected exactly 1 branch action, got %d", got)
	}
	if tt.HasText("工具输出内容") {
		t.Fatal("tool output should stay inside the collapsed tool card")
	}
	if tt.HasText("system prompt") {
		t.Fatal("system prompt must not render as assistant body")
	}
}

// 多轮对话：每轮一份复制/分支；Retry 只出现在最后一轮。
func TestChatApp_ActionBarsPerTurnAndRetryOnlyLatest(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "多轮操作栏")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "第一问"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "第一答"}},
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "第二问"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "第二答"}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()

	texts := tt.Texts()
	if got := countLabels(texts, "Copy response"); got != 2 {
		t.Fatalf("expected 2 copy actions (one per turn), got %d", got)
	}
	if got := countLabels(texts, "Branch to new chat"); got != 2 {
		t.Fatalf("expected 2 branch actions, got %d", got)
	}
	if got := countLabels(texts, "Retry"); got != 1 {
		t.Fatalf("expected Retry only on latest turn, got %d", got)
	}
	if got := countLabels(texts, "已完成本轮工作"); got != 0 {
		t.Fatalf("expected '已完成本轮工作' to be removed, got %d", got)
	}
}

// 操作按钮必须给用户可见提示（tooltip），而不只是一个无障碍 Label。
func TestChatApp_MessageActionTooltips(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "tooltip")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "问题"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "回答"}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	hoverAndCheck := func(label, tip string) {
		t.Helper()
		rect, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q not found", label)
		}
		tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
		tt.Advance(600 * time.Millisecond)
		tt.Frame()
		if !tt.HasText(tip) {
			t.Fatalf("expected tooltip %q when hovering %q", tip, label)
		}
	}
	hoverAndCheck("Copy response", "复制本轮回复")
	hoverAndCheck("Branch to new chat", "分支到新聊天")
}

// 前缀里的工具调用没有结果时，这一轮不算完成，不能出现复制/分支操作栏。
func TestChatApp_HydratePendingToolTurnStaysIncomplete(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "未完成轮次")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "执行工具"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "准备执行"},
			ToolCalls: []types.ModelToolCall{
				{ID: "pending_1", Name: "bash", Input: []byte(`{"command":"pwd"}`)},
			},
		},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	if len(app.Messages) != 2 {
		t.Fatalf("expected user + assistant, got %d", len(app.Messages))
	}
	if app.Messages[1].Done {
		t.Fatal("pending tool turn must not be marked Done")
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if got := countLabels(tt.Texts(), "Copy response"); got != 0 {
		t.Fatalf("incomplete turn must not render actions, got %d", got)
	}
}

// 每个会话的 Composer 草稿互相隔离，并随 ui-state.json 在重启后恢复。
func TestChatApp_PerSessionComposerDrafts(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	a, err := store.CreateSession(".", "会话 A")
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}
	b, err := store.CreateSession(".", "会话 B")
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}

	app.SelectSession(a.ID)
	app.Input = "草稿 A"
	app.SelectSession(b.ID)
	if app.Input != "" {
		t.Fatalf("draft leaked from A to B: %q", app.Input)
	}
	app.Input = "草稿 B"

	app.SelectSession(a.ID)
	if app.Input != "草稿 A" {
		t.Fatalf("draft A not restored: %q", app.Input)
	}

	// 模拟重启：启动默认进入空页面草稿态；选中会话 B 后恢复其草稿。
	app.saveSidebarState()
	app2 := NewChatApp(nil, store, nil, nil)
	if !app2.Draft || app2.CurrentSession != nil {
		t.Fatalf("new app must start with default empty draft page, got draft=%v session=%+v", app2.Draft, app2.CurrentSession)
	}
	app2.SelectSession(b.ID)
	if app2.Input != "草稿 B" {
		t.Fatalf("persisted draft B not restored after select: %q", app2.Input)
	}

	// Composer 发送成功后只清空当前会话草稿。
	app.Input = "发送内容"
	app.SubmitPrompt("发送内容")
	waitForTurnIdle(t, app)
	if app.InputDrafts[a.ID] != "" {
		t.Fatalf("draft not cleared after send: %q", app.InputDrafts[a.ID])
	}
	if app.InputDrafts[b.ID] != "草稿 B" {
		t.Fatalf("other session draft must stay untouched, got %q", app.InputDrafts[b.ID])
	}
}

// Retry 只回退最后一轮的 assistant 回复，保留用户提问重新执行。
func TestChatApp_RetryLastTurnReplaysPrompt(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "重试测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.ModelMessageContent{IsText: true, Text: "sys"}},
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "原始提问"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "旧的回复"}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("Retry"); !ok {
		t.Fatal("expected Retry action on latest turn")
	}
	// 直接调用动作方法而不是 tt.Click：Tester.Click 内部会立即 settle 一帧，
	// 与后台轮次协程写 assistMsg 形成无头测试下的数据竞争（生产由 Dispatcher 串行化）。
	app.retryLastTurn()
	waitForTurnIdle(t, app)
	tt.Frame()

	if len(app.Messages) != 2 || app.Messages[0].Text != "原始提问" {
		t.Fatalf("retry did not rebuild the turn: %+v", app.Messages)
	}
	saved, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(saved.Messages) != 2 || saved.Messages[1].Content.Text != "原始提问" {
		t.Fatalf("retry history should keep system + replayed user, got %+v", saved.Messages)
	}
}

// 分支把 fork 点及之前的全部历史复制到新会话，切到子会话且源会话保持不变。
func TestChatApp_BranchCreatesChildSession(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	src, err := store.CreateSessionWithProject(".", "源会话", "proj", "对话")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	src.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.ModelMessageContent{IsText: true, Text: "sys"}},
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "分支前的问题"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "分支前的回答"}},
	}
	if err := store.SaveSession(src); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(src.ID)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	// 分支按钮现在是下拉：先打开菜单，再选「在当前目录分叉」。
	tt.Click("Branch to new chat")
	tt.Frame()
	if err := tt.Click(locales.MessageActionForkHere()); err != nil {
		t.Fatalf("click fork-here: %v", err)
	}
	tt.Frame()

	if app.CurrentSession == nil || app.CurrentSession.ID == src.ID || app.CurrentSession.ParentSessionID != src.ID {
		t.Fatalf("expected active session to switch to child branch, got %+v", app.CurrentSession)
	}
	if len(app.CurrentSession.Messages) != 3 {
		t.Fatalf("branch copied %d messages, want 3", len(app.CurrentSession.Messages))
	}
	if len(app.Messages) != 2 || app.Messages[1].Text != "分支前的回答" {
		t.Fatalf("branch UI not hydrated: %+v", app.Messages)
	}
	if !strings.HasPrefix(app.CurrentSession.Title, "分支 · ") {
		t.Fatalf("branch title = %q", app.CurrentSession.Title)
	}

	sourceAfter, err := store.LoadSession(src.ID)
	if err != nil {
		t.Fatalf("LoadSession source: %v", err)
	}
	if len(sourceAfter.Messages) != 3 {
		t.Fatalf("source session mutated: %d messages", len(sourceAfter.Messages))
	}
}

// 验证切回会话（activateSessionLocked）在多轮、Edit/Retry 遗留记录、Steer 拆分以及
// 活跃流式 live 消息共存时的逐轮指标与时间戳回填边界。
func TestActivateSessionLocked_AlignsTurnUsagesAndTimestamps(t *testing.T) {
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, time.Local)

	t.Run("multi_turn_and_edit_retry_orphan", func(t *testing.T) {
		app, store, _ := newIsolatedChatApp(t)
		sess, err := store.CreateSession(".", "多轮与编辑重试")
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		sess.Messages = []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("第一问"), CreatedAt: t0},
			{Role: types.RoleAssistant, Content: types.NewTextContent("第一答"), CreatedAt: t0.Add(5 * time.Second)},
			{Role: types.RoleUser, Content: types.NewTextContent("编辑后的第二问"), CreatedAt: t0.Add(60 * time.Second)},
			{Role: types.RoleAssistant, Content: types.NewTextContent("第二答"), CreatedAt: t0.Add(68 * time.Second)},
		}
		sess.TurnUsages = []types.TurnUsageRecord{
			{
				TurnID:       "turn_1",
				StartedAt:    t0,
				CompletedAt:  t0.Add(5 * time.Second),
				DurationMs:   5000,
				InputTokens:  1000,
				OutputTokens: 100,
				CachedTokens: 500,
				TotalTokens:  1100,
			},
			{
				TurnID:       "turn_2_orphan_before_edit",
				StartedAt:    t0.Add(20 * time.Second),
				CompletedAt:  t0.Add(25 * time.Second),
				DurationMs:   5000,
				InputTokens:  9999,
				OutputTokens: 999,
				TotalTokens:  10998,
			},
			{
				TurnID:       "turn_2_final",
				StartedAt:    t0.Add(60 * time.Second),
				CompletedAt:  t0.Add(68 * time.Second),
				DurationMs:   8000,
				InputTokens:  2000,
				OutputTokens: 320,
				CachedTokens: 1800,
				TotalTokens:  2320,
			},
		}
		app.mu.Lock()
		app.activateSessionLocked(sess, false)
		app.mu.Unlock()

		if len(app.Messages) != 4 {
			t.Fatalf("expected 4 UI messages, got %d", len(app.Messages))
		}
		if !app.Messages[0].CreatedAt.Equal(t0) {
			t.Fatalf("turn 1 user CreatedAt = %v, want %v", app.Messages[0].CreatedAt, t0)
		}
		a1, a2 := app.Messages[1], app.Messages[3]
		if a1.Metrics == nil || a1.Metrics.OutputTokens != 100 || a1.Metrics.CacheRateText != "50.0%" {
			t.Fatalf("turn 1 got wrong metrics: %+v", a1.Metrics)
		}
		if a2.Metrics == nil || a2.Metrics.OutputTokens != 320 || a2.Metrics.CacheRateText != "90.0%" {
			t.Fatalf("turn 2 should skip orphan usage and bind turn_2_final, got: %+v", a2.Metrics)
		}
		if a2.TurnDurationMs != 8*time.Second {
			t.Fatalf("turn 2 duration = %v, want 8s", a2.TurnDurationMs)
		}
	})

	t.Run("steer_split_and_live_assist_isolation", func(t *testing.T) {
		app, store, _ := newIsolatedChatApp(t)
		sess, err := store.CreateSession(".", "Steer 与 live 隔离")
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		sess.Messages = []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("首句"), CreatedAt: t0},
			{Role: types.RoleAssistant, Content: types.NewTextContent("中途输出"), ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "ls", Input: []byte(`{}`)}}, CreatedAt: t0.Add(3 * time.Second)},
			{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok")},
			{Role: types.RoleUser, Content: types.NewTextContent("steer 补充"), CreatedAt: t0.Add(9 * time.Second)},
			{Role: types.RoleAssistant, Content: types.NewTextContent("最终收尾"), CreatedAt: t0.Add(10 * time.Second)},
		}
		sess.TurnUsages = []types.TurnUsageRecord{
			{
				TurnID:       "turn_steer",
				StartedAt:    t0,
				CompletedAt:  t0.Add(10 * time.Second),
				DurationMs:   10000,
				InputTokens:  1000,
				OutputTokens: 400,
				CachedTokens: 800,
				TotalTokens:  1400,
			},
		}
		live := &ChatMessageItem{
			ID:   999,
			Role: types.RoleAssistant,
			Done: false,
			Text: "新一轮正在输出",
		}
		app.mu.Lock()
		app.setActiveAssistLocked(sess.ID, live)
		app.activateSessionLocked(sess, false)
		app.mu.Unlock()

		if len(app.Messages) != 5 {
			t.Fatalf("expected 4 hydrated + 1 live message, got %d", len(app.Messages))
		}
		if app.Messages[1].Metrics != nil {
			t.Fatalf("first segment before steer should not steal turn usage: %+v", app.Messages[1].Metrics)
		}
		if app.Messages[3].Metrics == nil || app.Messages[3].Metrics.OutputTokens != 400 {
			t.Fatalf("final segment after steer should receive turn usage: %+v", app.Messages[3].Metrics)
		}
		if app.Messages[4] != live || live.Metrics != nil {
			t.Fatalf("live active message must not receive historical metrics: %+v", live.Metrics)
		}
	})

	t.Run("legacy_uniform_timestamps_fallback", func(t *testing.T) {
		app, store, _ := newIsolatedChatApp(t)
		sess, err := store.CreateSession(".", "旧库同值时间戳回退")
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		same := t0.Add(99 * time.Second)
		sess.Messages = []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("q1"), CreatedAt: same},
			{Role: types.RoleAssistant, Content: types.NewTextContent("a1"), CreatedAt: same},
			{Role: types.RoleUser, Content: types.NewTextContent("q2"), CreatedAt: same},
			{Role: types.RoleAssistant, Content: types.NewTextContent("a2"), CreatedAt: same},
		}
		sess.TurnUsages = []types.TurnUsageRecord{
			{TurnID: "u1", StartedAt: t0, CompletedAt: t0.Add(4 * time.Second), DurationMs: 4000, InputTokens: 500, OutputTokens: 80},
			{TurnID: "u2", StartedAt: t0.Add(10 * time.Second), CompletedAt: t0.Add(16 * time.Second), DurationMs: 6000, InputTokens: 700, OutputTokens: 120},
		}
		app.mu.Lock()
		app.activateSessionLocked(sess, false)
		app.mu.Unlock()

		if app.Messages[1].Metrics == nil || app.Messages[1].Metrics.OutputTokens != 80 {
			t.Fatalf("turn 1 tail fallback mismatch: %+v", app.Messages[1].Metrics)
		}
		if app.Messages[3].Metrics == nil || app.Messages[3].Metrics.OutputTokens != 120 {
			t.Fatalf("turn 2 tail fallback mismatch: %+v", app.Messages[3].Metrics)
		}
	})
}

// 验证 Steer 场景下 onSubmissionFinished 保留首条用户消息的原始发送时间，
// 正确写入助手完成时间，并幂等同步 CurrentSession.TurnUsages（不重复追加同 TurnID）。
func TestOnSubmissionFinished_PreservesUserTimeAndSyncsUsageIdempotently(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }
	sess, err := store.CreateSession(".", "finish sync")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	app.CurrentSession = sess

	firstUserTime := time.Date(2026, 11, 25, 11, 0, 0, 0, time.Local)
	steerUserTime := firstUserTime.Add(5 * time.Second)
	assistTime := firstUserTime.Add(9 * time.Second)

	userMsg := &ChatMessageItem{ID: 1, Role: types.RoleUser, Text: "首条", Done: true, CreatedAt: firstUserTime}
	assistMsg := &ChatMessageItem{ID: 2, Role: types.RoleAssistant, Done: false, TurnStartedAt: firstUserTime}
	app.Messages = []*ChatMessageItem{userMsg, assistMsg}

	clientRef := "ref_steer_sync"
	app.pendingByRef = map[string]*pendingTurnUI{
		clientRef: {userMsg: userMsg, assistMsg: assistMsg, uiTurnMessages: app.Messages},
	}

	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("首条"), CreatedAt: firstUserTime},
		{Role: types.RoleUser, Content: types.NewTextContent("steer"), CreatedAt: steerUserTime},
		{Role: types.RoleAssistant, Content: types.NewTextContent("结果"), CreatedAt: assistTime},
	}
	detail := types.TurnUsageRecord{
		TurnID:       "turn_idempotent",
		StartedAt:    firstUserTime,
		CompletedAt:  assistTime,
		DurationMs:   9000,
		InputTokens:  1000,
		OutputTokens: 200,
	}

	app.onSubmissionFinished(sess.ID, agentservice.Submission{ClientRef: clientRef}, agentservice.TurnDone{
		Outcome: agentsession.TurnOutcome{History: history, Detail: detail},
	})
	if !userMsg.CreatedAt.Equal(firstUserTime) {
		t.Fatalf("userMsg.CreatedAt overwritten by steer time: got %v, want %v", userMsg.CreatedAt, firstUserTime)
	}
	if !assistMsg.CreatedAt.Equal(assistTime) {
		t.Fatalf("assistMsg.CreatedAt = %v, want %v", assistMsg.CreatedAt, assistTime)
	}
	if len(sess.TurnUsages) != 1 || sess.TurnUsages[0].TurnID != "turn_idempotent" {
		t.Fatalf("expected 1 TurnUsage synced, got %+v", sess.TurnUsages)
	}

	// 再次收到同一 TurnID（模拟 JSON store 已在缓存指针写入），不得重复追加。
	clientRef2 := "ref_steer_sync_2"
	app.pendingByRef[clientRef2] = &pendingTurnUI{userMsg: userMsg, assistMsg: assistMsg, uiTurnMessages: app.Messages}
	app.onSubmissionFinished(sess.ID, agentservice.Submission{ClientRef: clientRef2}, agentservice.TurnDone{
		Outcome: agentsession.TurnOutcome{History: history, Detail: detail},
	})
	if len(sess.TurnUsages) != 1 {
		t.Fatalf("duplicate TurnUsage appended: %+v", sess.TurnUsages)
	}
}

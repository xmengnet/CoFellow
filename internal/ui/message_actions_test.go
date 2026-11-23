package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/core/types"
)

// waitForTurnIdle 等待后台轮次结束。无头测试的 Dispatcher 是直接执行，
// 如果测试在轮次协程仍写 assistMsg 时立刻 Frame，会和 View 读同一字段触发 race。
func waitForTurnIdle(t *testing.T, app *ChatApp) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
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
	tt.Click("Branch to new chat")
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

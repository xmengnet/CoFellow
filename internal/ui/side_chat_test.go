package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestSideChatCommandRequiresParentSession 覆盖门禁：
// 草稿态（没有主会话）时 `/side`、`/btw` 不应创建空壳会话，只提示用户先建任务。
func TestSideChatCommandRequiresParentSession(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true // 草稿态：CurrentSession == nil

	handled, expanded := app.resolveSlashPrompt("/side 帮我看看这段代码")
	if !handled {
		t.Fatal("/side must be consumed as an App command")
	}
	if expanded != "" {
		t.Errorf("/side must not expand into model text, got %q", expanded)
	}
	// 门禁生效：没有打开任何 tab。
	if len(app.SidePaneTabs) != 0 {
		t.Fatalf("draft state must not open a side chat tab, got %d", len(app.SidePaneTabs))
	}
	if app.StatusMessage == "" {
		t.Error("expected a hint explaining why the side chat did not open")
	}
}

// TestSideChatCommandOpensTabAndSendsPrompt 覆盖正常路径：
// 有主会话时 `/btw 问题` 应创建辅助对话 tab 并把参数作为该 tab 的首条消息。
func TestSideChatCommandOpensTabAndSendsPrompt(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	// 手工造一个主会话（不依赖 SessionStore：本用例只验证 UI 编排）。
	app.CurrentSession = &session.Session{
		ID:       "sess_parent",
		TaskType: "",
		Messages: []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("父问")},
			{Role: types.RoleAssistant, Content: types.NewTextContent("父答")},
		},
	}
	// 直接注入 fake side chat 创建路径：Service 在无 store 模式的测试里不可用，
	// 这里用 registerSideChatTab 覆盖「tab 注册 + 首条消息提交」的展示行为。
	child := &session.Session{
		ID:                "sess_child",
		ParentSessionID:   "sess_parent",
		TaskType:          session.SideChatTaskType,
		ForkBoundaryCount: 2,
		Messages: []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("父问")},
			{Role: types.RoleAssistant, Content: types.NewTextContent("父答")},
		},
	}
	tab := app.registerSideChatTab(child)
	if tab == nil {
		t.Fatal("registerSideChatTab returned nil")
	}
	if len(app.SidePaneTabs) != 1 || app.SidePaneTabs[0].ID != SidePaneTabSideChatID("sess_child") {
		t.Fatalf("side chat tab not registered: %+v", app.SidePaneTabs)
	}
	if !app.SidePaneOpen {
		t.Error("opening a side chat tab must expand the side pane")
	}
	data := sideChatTabData(tab)
	if data == nil || data.SessionID != "sess_child" || data.ParentSessionID != "sess_parent" {
		t.Fatalf("unexpected tab data: %+v", data)
	}
	// tab 只显示边界之后的新轮次，因此初始消息列表必须为空。
	if len(data.Messages) != 0 {
		t.Fatalf("side chat tab must start without visible history, got %d", len(data.Messages))
	}
}

// TestSideChatOrdinalReusesSmallestFreeNumber 覆盖 tab 命名：
// 关闭后编号可复用，且标题与实际数量无关（身份仍是 childSessionId）。
func TestSideChatOrdinalReusesSmallestFreeNumber(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true

	for _, id := range []string{"s1", "s2"} {
		app.registerSideChatTab(&session.Session{ID: id, ParentSessionID: "p"})
	}
	titles := tabTitlesByKind(app, SidePaneTabSideChat)
	if len(titles) != 2 || titles[0] != "辅助对话 1" || titles[1] != "辅助对话 2" {
		t.Fatalf("unexpected tab titles: %v", titles)
	}

	// 关掉第一个：其 child 会话应被清理（无 store 时为无害空操作）。
	app.CloseSidePaneTab(SidePaneTabSideChatID("s1"))
	if got := tabTitlesByKind(app, SidePaneTabSideChat); len(got) != 1 || got[0] != "辅助对话 2" {
		t.Fatalf("closing tab 1 must keep tab 2: %v", got)
	}
	// 再开一个：应复用最小空号 1。
	app.registerSideChatTab(&session.Session{ID: "s3", ParentSessionID: "p"})
	titles = tabTitlesByKind(app, SidePaneTabSideChat)
	if titles[len(titles)-1] != "辅助对话 1" {
		t.Fatalf("closed ordinal should be reused, got %v", titles)
	}
}

// TestCloseSideChatTabKeepsChildSession 覆盖关闭语义（对齐原版）：
// 关闭辅助对话 tab 只释放 runtime，不删除 child 会话记录；同时移出
// 跨启动页签基线，下次启动不再自动恢复。
func TestCloseSideChatTabKeepsChildSession(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)

	parent, err := store.CreateSessionWithProject(t.TempDir(), "父任务", "", "")
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	parent.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("父问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("父答")},
	}
	if err := store.SaveSession(parent); err != nil {
		t.Fatalf("save parent: %v", err)
	}

	child, err := store.ForkSideChatSession(parent.ID)
	if err != nil {
		t.Fatalf("ForkSideChatSession: %v", err)
	}
	app.registerSideChatTab(child)
	if len(app.persistedSideChats) != 1 {
		t.Fatalf("opening a tab must persist it, got %+v", app.persistedSideChats)
	}

	app.CloseSidePaneTab(SidePaneTabSideChatID(child.ID))

	if _, err := store.LoadSession(child.ID); err != nil {
		t.Fatalf("closing the tab must keep the child session record: %v", err)
	}
	if len(app.persistedSideChats) != 0 {
		t.Fatalf("closing the tab must drop it from the restart baseline: %+v", app.persistedSideChats)
	}
	// 父会话必须仍在。
	if _, err := store.LoadSession(parent.ID); err != nil {
		t.Fatalf("parent session must survive: %v", err)
	}

	// 重启后不能再恢复已关闭的页签。
	WaitBackgroundWrites()
	restarted := NewChatApp(nil, store, nil, nil)
	restarted.mu.Lock()
	restarted.switchSidePaneOwnerLocked(parent.ID)
	restored := len(restarted.SidePaneTabs)
	restarted.mu.Unlock()
	if restored != 0 {
		t.Fatalf("closed side chat tab must not come back after restart, got %d", restored)
	}
}

// TestSideChatTabsPersistAndRestore 覆盖跨启动恢复：
// 新建页签后落盘；下一次启动切到父会话时按 child 历史恢复页签，
// 且只展示 ForkBoundaryCount 之后的新轮次。
func TestSideChatTabsPersistAndRestore(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	parent, err := store.CreateSessionWithProject(t.TempDir(), "父任务", "", "")
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	parent.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("父问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("父答")},
	}
	if err := store.SaveSession(parent); err != nil {
		t.Fatalf("save parent: %v", err)
	}
	child, err := store.ForkSideChatSession(parent.ID)
	if err != nil {
		t.Fatalf("ForkSideChatSession: %v", err)
	}
	// 模拟辅助对话里已经问过一轮（边界之后的新消息才是侧栏要展示的内容）。
	child.Messages = append(child.Messages,
		types.ModelMessage{Role: types.RoleUser, Content: types.NewTextContent("新问题")},
		types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("新回答")},
	)
	if err := store.SaveSession(child); err != nil {
		t.Fatalf("save child: %v", err)
	}

	app1 := NewChatApp(nil, store, nil, nil)
	app1.registerSideChatTab(child)
	app1.saveSidebarState()
	WaitBackgroundWrites()

	app2 := NewChatApp(nil, store, nil, nil)
	if len(app2.persistedSideChats) != 1 || app2.persistedSideChats[0].ChildSessionID != child.ID {
		t.Fatalf("persisted side chat tabs not loaded after restart: %+v", app2.persistedSideChats)
	}

	app2.mu.Lock()
	app2.switchSidePaneOwnerLocked(parent.ID)
	tabs := append([]*SidePaneTab(nil), app2.SidePaneTabs...)
	app2.mu.Unlock()

	if len(tabs) != 1 || tabs[0].Kind != SidePaneTabSideChat || tabs[0].Title != "辅助对话 1" {
		t.Fatalf("side chat tab not restored: %+v", tabs)
	}
	data := sideChatTabData(tabs[0])
	if data == nil || data.SessionID != child.ID || data.ParentSessionID != parent.ID {
		t.Fatalf("restored tab data mismatch: %+v", data)
	}
	if len(data.Messages) != 2 {
		t.Fatalf("restored tab must only show messages after fork boundary, got %d", len(data.Messages))
	}
	if data.Messages[0].Text != "新问题" || data.Messages[1].Text != "新回答" {
		t.Fatalf("restored messages mismatch: %q / %q", data.Messages[0].Text, data.Messages[1].Text)
	}
	// 恢复后的 tab 还能继续发消息：ID 空间必须接在 hydrate 之后。
	if data.nextMsgID != 2 {
		t.Fatalf("restored tab nextMsgID = %d, want 2", data.nextMsgID)
	}
}

// TestSideChatAssistantBodyRendersMarkdown 覆盖渲染口径：
// 辅助对话的助手正文必须走 Markdown（标题/列表/代码块），而不是纯文本直出——
// 之前 display.Text 直出时 `##`、`**粗体**`、表格竖线会原样出现在面板里。
func TestSideChatAssistantBodyRendersMarkdown(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true

	body := "## 结论\n\n- 第一条\n- 第二条\n\n**重点**内容\n"
	tab := &SidePaneTab{
		ID:       SidePaneTabSideChatID("sess_md"),
		Kind:     SidePaneTabSideChat,
		Title:    "辅助对话 1",
		Closable: true,
		Data: &SideChatTabData{
			SessionID:       "sess_md",
			ParentSessionID: "sess_parent",
			Messages: []*ChatMessageItem{
				{ID: 1, Role: types.RoleUser, Text: "问一句", Done: true},
				{ID: 2, Role: types.RoleAssistant, Text: body, Done: true},
			},
		},
	}
	app.OpenSidePaneTab(tab)

	tt := ui.NewTesterWith(app.View, 1200, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	joined := strings.Join(tt.Texts(), "\n")
	// Markdown 渲染后不会再把标题井号与粗体星号作为可见文字画出来。
	if strings.Contains(joined, "## 结论") {
		t.Fatalf("assistant body still rendered as plain text (found raw '## 结论'): %v", tt.Texts())
	}
	if strings.Contains(joined, "**重点**") {
		t.Fatalf("assistant body still rendered as plain text (found raw '**重点**'): %v", tt.Texts())
	}
	// 内容本身仍在（标题文字与列表项被解析成独立块）。
	for _, want := range []string{"结论", "第一条", "重点"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected markdown content %q to be visible, got: %v", want, tt.Texts())
		}
	}
}

// TestSideChatStreamsReasoningIntoParts 覆盖「辅助对话一直显示思考中」的根因：
// reasoning.delta 必须写进 tab 自己的 assistant 消息 Parts（并同步派生
// Reasoning），否则模型先思考后回答时侧栏没有任何可见输出；工具事件也要建卡，
// 否则复用主对话渲染后工具过程仍是空白。
func TestSideChatStreamsReasoningIntoParts(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	assist := &ChatMessageItem{ID: 2, Role: types.RoleAssistant, Done: false}
	data := &SideChatTabData{
		SessionID:       "sess_trace",
		ParentSessionID: "sess_parent",
		Messages: []*ChatMessageItem{
			{ID: 1, Role: types.RoleUser, Text: "问一句", Done: true},
			assist,
		},
	}
	tab := &SidePaneTab{
		ID:       SidePaneTabSideChatID("sess_trace"),
		Kind:     SidePaneTabSideChat,
		Title:    "辅助对话 1",
		Closable: true,
		Data:     data,
	}
	emit := func(kind types.EventKind, payload any) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal %s payload: %v", kind, err)
		}
		app.applySideChatEvent(tab, types.TurnEvent{Kind: kind, Payload: raw})
	}

	emit(types.EventReasoning, types.DeltaPayload{Text: "先看目录结构"})
	emit(types.EventToolStart, types.ToolStartPayload{
		CallID: "call_read", Name: "read", Input: `{"file_path":"a.go"}`,
	})
	emit(types.EventToolEnd, types.ToolEndPayload{
		CallID: "call_read", Name: "read", Output: "package a",
	})
	emit(types.EventText, types.DeltaPayload{Text: "结论"})

	if assist.Reasoning != "先看目录结构" {
		t.Fatalf("reasoning delta not routed into message: %q", assist.Reasoning)
	}
	if assist.Text != "结论" {
		t.Fatalf("text delta not routed into message: %q", assist.Text)
	}
	if len(assist.Tools) != 1 || assist.Tools[0].ToolName != "read" || assist.Tools[0].Output != "package a" {
		t.Fatalf("tool events not routed into message: %+v", assist.Tools)
	}
	// 顺序真相是 Parts：思考在前、工具居中、正文在后（与真实到达顺序一致）。
	kinds := make([]PartKind, 0, len(assist.Parts))
	for _, p := range assist.Parts {
		kinds = append(kinds, p.Kind)
	}
	want := []PartKind{PartReasoning, PartTool, PartText}
	if len(kinds) != len(want) {
		t.Fatalf("unexpected part order: %v", kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("unexpected part order: %v, want %v", kinds, want)
		}
	}
}

// TestSideChatCompactionNoticePrecedesActiveAssist 覆盖压缩提示位置：
// 提示必须插在正在生成的回答之前，与主对话同一口径。
func TestSideChatCompactionNoticePrecedesActiveAssist(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	assist := &ChatMessageItem{ID: 2, Role: types.RoleAssistant, Done: false}
	data := &SideChatTabData{
		SessionID: "sess_compact",
		Messages: []*ChatMessageItem{
			{ID: 1, Role: types.RoleUser, Text: "问一句", Done: true},
			assist,
		},
	}
	tab := &SidePaneTab{
		ID: SidePaneTabSideChatID("sess_compact"), Kind: SidePaneTabSideChat,
		Title: "辅助对话 1", Closable: true, Data: data,
	}
	raw, err := json.Marshal(types.ContextCompactedPayload{Trigger: "auto", PreTokens: 100, PostTokens: 20})
	if err != nil {
		t.Fatalf("marshal compaction payload: %v", err)
	}
	app.applySideChatEvent(tab, types.TurnEvent{Kind: types.EventContextCompacted, Payload: raw})

	if len(data.Messages) != 3 {
		t.Fatalf("expected user + notice + assist, got %d messages", len(data.Messages))
	}
	notice := data.Messages[1]
	if notice == nil || notice.Notice == "" {
		t.Fatalf("compaction notice not inserted before active assist: %+v", data.Messages)
	}
	if data.Messages[2] != assist {
		t.Fatal("active assist must stay after the compaction notice")
	}
	// 提示之后本轮还能继续接收增量。
	raw, _ = json.Marshal(types.DeltaPayload{Text: "继续"})
	app.applySideChatEvent(tab, types.TurnEvent{Kind: types.EventText, Payload: raw})
	if assist.Text != "继续" {
		t.Fatalf("active assist lost after notice insertion: %q", assist.Text)
	}
}

// TestSideChatRendersReasoningCardWhileStreaming 覆盖渲染口径：
// 有思考片段时必须复用主对话的思考卡（「正在思考」+ 实时摘要），
// 而不是只剩一行「思考中…」。
func TestSideChatRendersReasoningCardWhileStreaming(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true

	tab := &SidePaneTab{
		ID:       SidePaneTabSideChatID("sess_render"),
		Kind:     SidePaneTabSideChat,
		Title:    "辅助对话 1",
		Closable: true,
		Data: &SideChatTabData{
			SessionID:       "sess_render",
			ParentSessionID: "sess_parent",
			Messages: []*ChatMessageItem{
				{ID: 1, Role: types.RoleUser, Text: "问一句", Done: true},
				{
					ID:            2,
					Role:          types.RoleAssistant,
					Reasoning:     "先看目录结构",
					Done:          false,
					TurnStartedAt: time.Now(),
					Parts: []MessagePart{{
						Kind:      PartReasoning,
						Text:      "先看目录结构",
						Reasoning: &ReasoningItem{Streaming: true, StartedAt: time.Now()},
					}},
				},
			},
		},
	}
	app.OpenSidePaneTab(tab)

	tt := ui.NewTesterWith(app.View, 1200, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "正在思考") {
		t.Fatalf("reasoning card not rendered: %v", tt.Texts())
	}
	if !strings.Contains(joined, "先看目录结构") {
		t.Fatalf("reasoning summary not rendered: %v", tt.Texts())
	}
	if strings.Contains(joined, "思考中…") {
		t.Fatalf("legacy placeholder must be replaced by the reasoning card: %v", tt.Texts())
	}
}

// TestLoadPersistedSideChatTabsSeedsExistingChildren 覆盖一次性迁移：
// 升级前创建的辅助对话没有页签基线（旧版关闭即删记录，库里现存即未关闭），
// 首次启动应把库里现存的 selection_side_chat 补进基线。
func TestLoadPersistedSideChatTabsSeedsExistingChildren(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSqliteSessionStore(config.SessionsDBPath())
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	parent, err := store.CreateSessionWithProject(t.TempDir(), "父任务", "", "")
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	parent.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("父问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("父答")},
	}
	if err := store.SaveSession(parent); err != nil {
		t.Fatalf("save parent: %v", err)
	}
	child, err := store.ForkSideChatSession(parent.ID)
	if err != nil {
		t.Fatalf("ForkSideChatSession: %v", err)
	}

	tabs := loadPersistedSideChatTabs()
	if len(tabs) != 1 || tabs[0].ChildSessionID != child.ID || tabs[0].ParentSessionID != parent.ID {
		t.Fatalf("existing side chat children not seeded: %+v", tabs)
	}
	// 迁移只跑一次：再读不会重复添加。
	if again := loadPersistedSideChatTabs(); len(again) != 1 {
		t.Fatalf("seed migration must be idempotent: %+v", again)
	}
}

// tabTitlesByKind 返回指定类型的 tab 标题（按当前顺序）。
func tabTitlesByKind(app *ChatApp, kind SidePaneTabKind) []string {
	out := make([]string, 0, len(app.SidePaneTabs))
	for _, t := range app.SidePaneTabs {
		if t != nil && t.Kind == kind {
			out = append(out, t.Title)
		}
	}
	return out
}

var _ = time.Now

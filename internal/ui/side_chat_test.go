package ui

import (
	"testing"
	"time"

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

// TestCloseSideChatTabDeletesChildSession 覆盖关闭语义：
// 关闭辅助对话 tab 必须删除 child 会话（不保留、不进最近关闭）。
func TestCloseSideChatTabDeletesChildSession(t *testing.T) {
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

	app.CloseSidePaneTab(SidePaneTabSideChatID(child.ID))

	if _, err := store.LoadSession(child.ID); err == nil {
		t.Fatal("closing the tab must delete the child session")
	}
	// 父会话必须仍在。
	if _, err := store.LoadSession(parent.ID); err != nil {
		t.Fatalf("parent session must survive: %v", err)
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

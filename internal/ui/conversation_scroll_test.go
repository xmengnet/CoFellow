package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestConversationScrollRestoredOnSessionSwitch 覆盖阅读进度：
// 在会话中间翻看历史后切走再切回，列表应回到原来的首行，
// 而不是被无条件甩到最新消息；首次进入的会话仍默认到底部。
func TestConversationScrollRestoredOnSessionSwitch(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	var msgs []types.ModelMessage
	for i := 0; i < 20; i++ {
		msgs = append(msgs,
			types.ModelMessage{Role: types.RoleUser, Content: types.NewTextContent(fmt.Sprintf("问 %d", i))},
			types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent(fmt.Sprintf("答 %d", i))},
		)
	}
	sessA, err := store.CreateSessionWithProject(t.TempDir(), "会话 A", "", "")
	if err != nil {
		t.Fatalf("create A: %v", err)
	}
	sessA.Messages = append([]types.ModelMessage(nil), msgs...)
	if err := store.SaveSession(sessA); err != nil {
		t.Fatalf("save A: %v", err)
	}
	sessB, err := store.CreateSessionWithProject(t.TempDir(), "会话 B", "", "")
	if err != nil {
		t.Fatalf("create B: %v", err)
	}
	sessB.Messages = append([]types.ModelMessage(nil), msgs...)
	if err := store.SaveSession(sessB); err != nil {
		t.Fatalf("save B: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SelectSession(sessA.ID)
	tt := ui.NewTesterWith(app.View, 1200, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 滚到中间：切走前的首行。
	app.ListState.FollowEnd = false
	app.ListState.ScrollTo(10, ui.Start)
	tt.Frame()
	if first, _ := app.ListState.Visible(); first != 10 {
		t.Fatalf("setup scroll failed: first visible row = %d, want 10", first)
	}

	app.SelectSession(sessB.ID)
	tt.Frame()
	if first, _ := app.ListState.Visible(); first <= 10 {
		t.Fatalf("first visit to another session must start at the end, got row %d", first)
	}

	app.SelectSession(sessA.ID)
	tt.Frame()
	if first, _ := app.ListState.Visible(); first != 10 {
		t.Fatalf("session scroll progress lost after switch: first row = %d, want 10", first)
	}
}

// TestSidePaneScrollStateKeptPerSessionTab 覆盖右侧面板滚动位置：
// 「所有者会话 + 页签」共用一份滚动状态，重建内容后仍保留。
func TestSidePaneScrollStateKeptPerSessionTab(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	app.sidePaneOwnerKey = "sess_scroll"

	tab := &SidePaneTab{
		ID:       SidePaneTabSideChatID("sess_scroll_child"),
		Kind:     SidePaneTabSideChat,
		Title:    "辅助对话 1",
		Closable: true,
		Data: &SideChatTabData{
			SessionID:       "sess_scroll_child",
			ParentSessionID: "sess_scroll",
			Messages: func() []*ChatMessageItem {
				out := make([]*ChatMessageItem, 0, 30)
				for i := 0; i < 30; i++ {
					out = append(out, &ChatMessageItem{
						ID: i + 1, Role: types.RoleAssistant, Done: true,
						Text: fmt.Sprintf("第 %d 条消息", i),
					})
				}
				return out
			}(),
		},
	}
	app.OpenSidePaneTab(tab)

	tt := ui.NewTesterWith(app.View, 1200, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	key := app.sidePaneOwnerKey + "|" + tab.ID
	state := app.sidePaneScrolls[key]
	if state == nil {
		t.Fatalf("side pane scroll state not created: %+v", app.sidePaneScrolls)
	}
	state.Y = 200
	tt.Frame()

	if got := app.sidePaneScrolls[key]; got != state || got.Y != 200 {
		t.Fatalf("side pane scroll state not kept across frames: %+v", got)
	}
}

package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/types"
)

func TestChatApp_EmptyStateGreetsWithoutSuggestionChips(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = nil // 纯草稿态

	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1. 草稿态仍然居中问候与输入卡（问候语按渲染前的时间取样，避免跨小时抖动）。
	greeting := getGreetingByTime(time.Now())
	if _, ok := tt.Find(greeting); !ok {
		t.Fatalf("expected draft greeting %q to be rendered", greeting)
	}

	// 2. 快捷建议胶囊已移除：四个开发者视角的示例提示词都不应再出现。
	for _, title := range []string{"架构进展汇报", "探索代码库", "自动化工作流", "架构门禁检查"} {
		if _, ok := tt.Find(title); ok {
			t.Fatalf("suggestion chip %q must not render in draft mode", title)
		}
	}
	if app.Input != "" {
		t.Fatalf("draft must not prefill the composer, got: %q", app.Input)
	}
}

func TestChatApp_BackToBottomAndMessageActions(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "消息操作测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "测试用户消息内容"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "测试助手消息回复内容"}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)
	app.ShowBackToBottom = true

	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1. 验证存在回到底部按钮并能被点击
	if _, ok := tt.Find("Back to bottom"); !ok {
		t.Fatal("expected 'Back to bottom' button to be found")
	}
	tt.Click("Back to bottom")
	tt.Frame()

	if app.StatusMessage != "Scrolled to bottom" {
		t.Fatalf("expected status message 'Scrolled to bottom', got: %q", app.StatusMessage)
	}

	// 2. 复制助手回复
	if _, ok := tt.Find("Copy response"); !ok {
		t.Fatal("expected 'Copy response' button to be found")
	}
	tt.Click("Copy response")
	tt.Frame()

	if app.StatusMessage != "Copied response to clipboard" {
		t.Fatalf("expected status message to show copied, got: %q", app.StatusMessage)
	}

	// 3. 复制用户消息
	tt.Click("Copy user message")
	tt.Frame()
	if app.StatusMessage != "Copied user message" {
		t.Fatalf("expected copy-user status, got: %q", app.StatusMessage)
	}

	// 4. 编辑最后一条用户消息：进入气泡内联编辑，不能改写底部 Composer。
	if _, ok := tt.Find("Edit user message"); !ok {
		t.Fatal("expected 'Edit user message' button to be found")
	}
	tt.Click("Edit user message")
	tt.Frame()

	if !app.Messages[0].Editing {
		t.Fatal("expected user message to enter inline edit mode")
	}
	if app.Input != "" {
		t.Fatalf("inline edit must not fill composer, got: %q", app.Input)
	}
	if _, ok := tt.Find("Save and regenerate"); !ok {
		t.Fatal("expected inline edit save button")
	}

	// 5. 取消编辑不改变消息与历史。
	app.Messages[0].EditText = "临时修改"
	tt.Frame()
	tt.Click("Cancel edit")
	tt.Frame()
	if app.Messages[0].Editing || app.Messages[0].EditText != "" {
		t.Fatalf("cancel did not exit edit mode: %+v", app.Messages[0])
	}
	if app.Messages[0].Text != "测试用户消息内容" {
		t.Fatalf("cancel changed message text: %q", app.Messages[0].Text)
	}
	savedBefore, _ := store.LoadSession(sess.ID)
	if len(savedBefore.Messages) != 2 {
		t.Fatalf("cancel changed persisted history: %+v", savedBefore.Messages)
	}

	// Esc 也应取消编辑（输入框自动聚焦后直接按键）。
	tt.Click("Edit user message")
	tt.Frame()
	if !app.Messages[0].Editing {
		t.Fatal("expected inline edit mode before Esc")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.Messages[0].Editing {
		t.Fatal("Esc did not exit inline edit mode")
	}

	// 6. 保存后截断旧回复并按新文本重新提交。
	tt.Click("Edit user message")
	tt.Frame()
	app.Messages[0].EditText = "改写后的用户消息"
	tt.Frame()
	// 按钮可定位性与动作语义分开验证：tt.Click 会在内部 settle 一帧，
	// 与重新提交后的后台协程并发读写 assistMsg（无头测试无 Dispatcher 串行化）。
	if _, ok := tt.Find("Save and regenerate"); !ok {
		t.Fatal("expected inline edit save button")
	}
	app.commitMessageEdit(app.Messages[0])
	waitForTurnIdle(t, app)
	tt.Frame()

	if len(app.Messages) != 2 {
		t.Fatalf("expected user + assistant placeholder after resubmit, got %d", len(app.Messages))
	}
	if app.Messages[0].Role != types.RoleUser || app.Messages[0].Text != "改写后的用户消息" {
		t.Fatalf("unexpected user message after edit: %+v", app.Messages[0])
	}
	saved, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(saved.Messages) != 1 || saved.Messages[0].Content.Text != "改写后的用户消息" {
		t.Fatalf("edited history not persisted: %+v", saved.Messages)
	}
}

func TestChatApp_MultiAssistantTurnAggregation(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	// 模拟一轮中有 3 条连续 Assistant 消息（中间步骤）
	app.Messages = []*ChatMessageItem{
		{
			ID:   1,
			Role: types.RoleUser,
			Text: "用户输入",
			Done: true,
		},
		{
			ID:   2,
			Role: types.RoleAssistant,
			Text: "正在读取本地规范文件...",
			Done: true,
		},
		{
			ID:   3,
			Role: types.RoleAssistant,
			Text: "执行结果汇报：已为您成功执行操作！",
			Done: true,
		},
	}

	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 连续的 assistant 轮次只在最后一条上渲染一份操作栏。
	if got := countLabels(tt.Texts(), "Copy response"); got != 1 {
		t.Fatalf("expected exactly 1 'Copy response' action, got %d", got)
	}
	if _, ok := tt.Find("Copy response"); !ok {
		t.Fatal("expected 'Copy response' button to be found on last assistant message")
	}
}

// 用户消息正文必须参与 MyGo 的文本选区：可以拖选局部文本后用 Cmd/Ctrl+C
// 复制，而不是只能点操作栏的整条复制按钮。内联编辑仍由铅笔按钮触发。
func TestUserMessageTextIsSelectable(t *testing.T) {
	const text = "可拖选复制的用户消息正文"
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = []*ChatMessageItem{{
		ID:   1,
		Role: types.RoleUser,
		Text: text,
		Done: true,
	}}

	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	rect, ok := tt.Find(text)
	if !ok {
		t.Fatalf("user message text %q not found", text)
	}
	y := rect.Y + rect.H/2
	tt.Press(rect.X+1, y)
	tt.Move(rect.X+rect.W-1, y)
	tt.Release(rect.X+rect.W-1, y)
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != text {
		t.Fatalf("drag selection copied %q, want %q", got, text)
	}
	if app.Messages[0].Editing {
		t.Fatal("selecting message text must not enter inline edit mode")
	}

	// 右键菜单复制与全选同样可用。
	tt.SetClipboard("")
	tt.RightClickAt(rect.X+rect.W/2, y)
	menu := tt.Menu()
	hasCopy := slices.Contains(menu, "Copy") || slices.Contains(menu, "复制")
	hasSelectAll := slices.Contains(menu, "Select All") || slices.Contains(menu, "全选")
	if !hasCopy || !hasSelectAll {
		t.Fatalf("user message context menu = %v, want Copy/复制 and Select All/全选", menu)
	}
	selectAll := "Select All"
	if slices.Contains(menu, "全选") {
		selectAll = "全选"
	}
	if err := tt.ChooseMenuItem(selectAll); err != nil {
		t.Fatalf("choose %s: %v", selectAll, err)
	}
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != text {
		t.Fatalf("context menu select all + copy got %q, want %q", got, text)
	}

	// 操作栏快捷复制按钮同样有效。
	tt.SetClipboard("")
	if err := tt.Click("Copy user message"); err != nil {
		t.Fatalf("click copy button: %v", err)
	}
	if got := tt.Clipboard(); got != text {
		t.Fatalf("copy button copied %q, want %q", got, text)
	}
}

func countLabels(texts []string, label string) int {
	count := 0
	for _, text := range texts {
		if text == label {
			count++
		}
	}
	return count
}

func TestGetGreetingByTime(t *testing.T) {
	// 验证不同时间段问候语均非空
	times := []time.Time{
		time.Date(2026, 11, 18, 6, 0, 0, 0, time.Local),
		time.Date(2026, 11, 18, 10, 0, 0, 0, time.Local),
		time.Date(2026, 11, 18, 13, 0, 0, 0, time.Local),
		time.Date(2026, 11, 18, 16, 0, 0, 0, time.Local),
		time.Date(2026, 11, 18, 20, 0, 0, 0, time.Local),
		time.Date(2026, 11, 18, 23, 0, 0, 0, time.Local),
	}
	for _, tm := range times {
		greeting := getGreetingByTime(tm)
		if strings.TrimSpace(greeting) == "" {
			t.Fatalf("greeting for time %v was empty", tm)
		}
	}
}

func TestChatApp_SmartFollowEnd(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "hello", Done: true},
		{ID: 2, Role: types.RoleAssistant, Text: "streaming content", Done: false},
	}
	app.IsStreaming = true
	app.ShowBackToBottom = true

	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 验证回到底部按钮存在（带 "回到底部" 文案与 "Back to bottom" label）
	if _, ok := tt.Find("Back to bottom"); !ok {
		t.Fatal("expected 'Back to bottom' button")
	}
	if _, ok := tt.Find("回到底部"); !ok {
		t.Fatal("expected '回到底部' text on back-to-bottom button")
	}

	tt.Click("Back to bottom")
	tt.Frame()

	if !app.ListState.FollowEnd {
		t.Fatal("clicking back to bottom should enable FollowEnd")
	}
	if app.ShowBackToBottom {
		t.Fatal("ShowBackToBottom should be cleared")
	}
}

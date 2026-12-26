package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestSelectionQuoteText 覆盖选区拼接：按段保留区间与换行，超长截断。
func TestSelectionQuoteText(t *testing.T) {
	parts := []ui.SelectedText{
		{Text: "第一段文字", Start: 1, End: 4}, // 「一段文」
		{Text: "第二段", Start: 0, End: 3},   // 整段
		{Text: "越界", Start: 5, End: 9},    // 区间非法：跳过
	}
	got := selectionQuoteText(parts)
	want := "一段文\n第二段"
	if got != want {
		t.Fatalf("selectionQuoteText = %q, want %q", got, want)
	}

	long := strings.Repeat("字", selectionQuoteMaxRunes+10)
	got = selectionQuoteText([]ui.SelectedText{{Text: long, Start: 0, End: len([]rune(long))}})
	if !strings.Contains(got, "引用已截断") {
		t.Fatalf("超长选区应截断，got %q", got[:20])
	}
}

// TestSelectionAskMenu_PrefillsSideChat 覆盖端到端交互：
// 拖选助手正文 → 右键菜单出现「在辅助对话中提问」→ 选择后引用写进辅助对话草稿。
func TestSelectionAskMenu_PrefillsSideChat(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "选区提问测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("请解释一下这个概念")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("测试助手引用段落")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	// 预置一个辅助对话 tab：无 Service 的测试环境走「继续追加引用」路径，
	// 不触发内核建会话。
	child := &session.Session{ID: "sess_child", ParentSessionID: sess.ID}
	tab := app.registerSideChatTab(child)
	if tab == nil {
		t.Fatal("registerSideChatTab returned nil")
	}

	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	rect, ok := tt.Find("测试助手引用段落")
	if !ok {
		t.Fatal("assistant text not found")
	}
	// 在正文上拖选一行。
	y := rect.Y + rect.H/2
	tt.Press(rect.X+1, y)
	tt.Move(rect.X+rect.W-1, y)
	tt.Release(rect.X+rect.W-1, y)
	tt.Frame()

	if err := tt.RightClick("测试助手引用段落"); err != nil {
		t.Fatalf("RightClick: %v", err)
	}
	menu := tt.Menu()
	found := false
	for _, item := range menu {
		if item == "在辅助对话中提问" {
			found = true
		}
	}
	if !found {
		t.Fatalf("选区菜单缺少「在辅助对话中提问」: %v", menu)
	}
	if err := tt.ChooseMenuItem("在辅助对话中提问"); err != nil {
		t.Fatalf("ChooseMenuItem: %v", err)
	}
	tt.Frame()

	data := sideChatTabData(tab)
	if data == nil {
		t.Fatal("side chat tab data missing")
	}
	// 引用挂进输入卡上方的胶囊列表，不污染用户正在写的文本草稿（对齐原版 reference chip）。
	if len(data.Quotes) != 1 || !strings.Contains(data.Quotes[0].Text, "测试助手引用段落") {
		t.Fatalf("引用胶囊缺少选中文字: %+v", data.Quotes)
	}
	if data.Quotes[0].RoleLabel != "助手回复" {
		t.Fatalf("引用胶囊来源角色 = %q, want 助手回复", data.Quotes[0].RoleLabel)
	}
	// FocusInput 是「下一帧消费」的标记：上面那次 Frame 已经把它交给输入框，
	// 这里只验证面板被激活到该 tab。
	if !app.SidePaneOpen {
		t.Fatal("写入引用后应展开右侧辅助对话面板")
	}
	if app.ActiveSidePaneTabID != tab.ID {
		t.Fatalf("激活 tab = %q, want %q", app.ActiveSidePaneTabID, tab.ID)
	}
}

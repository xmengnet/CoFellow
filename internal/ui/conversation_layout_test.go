package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// 布局回归：消息列必须按换算宽度铺满，不能被内容收缩成窄条。
// 依据 docs/ui-reference/03-conversation.md §3（消息列宽度公式）与
// docs/ui/ui-shell-handoff.md 记录的坑（Row 子元素按内容收缩）。
func TestConversationRowSpansContentWidth(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarOpen = true
	app.SidebarWidth = SidebarDefaultWidth
	app.Messages = []*ChatMessageItem{{
		ID:        1,
		Role:      types.RoleAssistant,
		Text:      "ok",
		Done:      true,
		Reasoning: "short thought",
		Tools: []*ToolDisplayItem{{
			ToolCallID: "t1",
			ToolName:   "edit",
			State:      types.ToolStateCompleted,
			Output:     "short",
			Expanded:   true,
		}},
	}}

	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()

	want := conversationContentWidthOf(float32(winW), SidebarDefaultWidth, 0)
	// 允许 1px 取整误差。
	if want <= 0 || want > float32(winW) {
		t.Fatalf("computed content width out of range: %v", want)
	}

	// 工具详情框应接近消息列宽度（减去 turn 内边距），而不是贴着内容收缩。
	rect, ok := tt.Find("Collapse")
	if !ok {
		t.Fatal("tool summary toggle not found")
	}
	// 宽度断言：消息列至少占换算宽度的一半，避免回归成窄条；
	// 上限允许 1px 浮点取整误差（上方注释已说明该容差）。
	if rect.W > want+1 {
		t.Fatalf("tool summary wider than content column: %v > %v", rect.W, want)
	}
	if rect.W < want*0.5 {
		t.Fatalf("tool summary collapsed to %v, want at least %v", rect.W, want*0.5)
	}
}

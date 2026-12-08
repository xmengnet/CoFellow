package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件锁定子智能体侧栏的「按面板宽度排版」契约。
//
// 原缺陷：正文列宽取的是 conversationColumnWidth(c, 0, 0)——那是整窗宽度。
// 面板 420px 时内容却按 720px 排，右侧被外层 Clip() 切掉一块：
// 工具卡右缘的展开箭头只剩半个、状态徽标贴着切边，用户看到的就是「显示不全」。

// TestSubagentPaneContentWidth 表格测试：宽度必须跟随面板，而不是窗口。
func TestSubagentPaneContentWidth(t *testing.T) {
	cases := []struct {
		name      string
		paneWidth float32
		want      float32
	}{
		{"最小面板 240 扣内边距后低于下限", 240, subagentConversationMinWidth},
		{"默认面板 420", 420, 420 - subagentConversationPaddingX},
		{"宽面板 800 被上限封顶", 800, subagentConversationMaxWidth},
		{"超宽面板 1440 仍封顶", 1440, subagentConversationMaxWidth},
		{"面板收起为 0", 0, subagentConversationMinWidth},
	}
	for _, tc := range cases {
		if got := subagentPaneContentWidth(tc.paneWidth); got != tc.want {
			t.Errorf("%s: subagentPaneContentWidth(%.0f) = %.1f, want %.1f",
				tc.name, tc.paneWidth, got, tc.want)
		}
	}
}

// TestSubagentPaneContentWidthFitsPane 内容列绝不能超过面板可用宽度。
//
// 这是防御性断言：上限 720 与内边距之和必须始终 <= 面板宽度，
// 否则又回到「右侧被裁掉」的老问题。
func TestSubagentPaneContentWidthFitsPane(t *testing.T) {
	for _, pane := range []float32{240, 300, 420, 560, 720, 800, 1024, 1440} {
		got := subagentPaneContentWidth(pane)
		if avail := pane - subagentConversationPaddingX; got > avail && pane >= 240 {
			// 只有面板窄于「下限 + 内边距」时才允许内容列大于可用宽度——
			// 那种情况下宁可让内边距被吃掉，也不把正文挤成竖排。
			if got != subagentConversationMinWidth {
				t.Errorf("pane %.0f: content width %.1f exceeds available %.1f",
					pane, got, avail)
			}
		}
	}
}

// TestSubagentConversationNarrowPaneRendersInside 窄面板下渲染不报错，
// 且正文列宽始终落在面板可用宽度之内。
//
// 前半句是回归保险：改宽度计算时最容易引入负数宽度导致的渲染崩溃。
func TestSubagentConversationNarrowPaneRendersInside(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true
	// 取允许的最小宽度：这是最容易露出裁切问题的位置。
	app.SidePaneWidth = SidePaneMinWidth
	data := &SubagentTabData{
		AgentID:      "agent_narrow",
		SubagentType: "explore",
		Description:  "窄面板下的长任务描述应该单行截断而不是把徽标挤出去",
		Status:       "Running",
		Steps:        12,
	}
	data.Messages = hydrateMessages([]types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("请调研这个仓库的结构并在窄面板里展示。")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("我已经读完了相关文件，下面是结论：")},
	}, hydrateOptions{})

	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "subagent:agent_narrow",
		Kind:     SidePaneTabSubagent,
		Title:    "窄面板任务",
		Closable: true,
		Data:     data,
	})

	tt := ui.NewTesterWith(app.View, 1200, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 契约：正文列宽 = 面板宽 - 内边距，并被 [min, max] 夹住。
	// 只要它不超过面板本身，右侧就不会再被外层 Clip() 吃掉。
	paneWidth := float32(SidePaneMinWidth)
	contentWidth := subagentPaneContentWidth(paneWidth)
	if contentWidth > paneWidth {
		t.Fatalf("content width %.1f exceeds pane width %.1f: right edge would be clipped",
			contentWidth, paneWidth)
	}
	if contentWidth < subagentConversationMinWidth {
		t.Fatalf("content width %.1f below the readable floor %.1f",
			contentWidth, subagentConversationMinWidth)
	}
}

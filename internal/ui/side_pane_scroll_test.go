package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/tools/bash"
)

// 侧栏各视图「滚到底最后一行被裁掉」的回归用例。
//
// 病根与设置页同一个：滚动区在带固定高度标题行的 ui.Column 里用了
// Fill()。Fill 把宽高设成父容器的 100%，滚动区因此比真正可用的空间
// 高出「标题行」那么多，底部这一段落在裁剪区外——继续滚动也永远
// 滚不上来。修法是 Grow(1).Basis(0).MinHeight(0)。
//
// 断言口径：滚到上限后，最后一行文本的底边仍要落在窗口内且留出一点
// 余量。用「窗口高度 − 8」而不是「窗口高度」是因为裁剪恰好发生在窗口
// 底边时，Fill 版本的最后一行底边正好等于窗口高度（800.0），
// 用 <= 会漏判。
const sidePaneScrollBottomSlack float32 = 8

// scrollSidePaneToBottom 把指针放到面板中部并连续滚动，直到到达滚动上限。
func scrollSidePaneToBottom(tt *ui.Tester, w, h int, rounds int) {
	x, y := float32(w)-60, float32(h)/2
	for i := 0; i < rounds; i++ {
		tt.Move(x, y)
		tt.Scroll(x, y, 0, 300)
		tt.Frame()
	}
}

// findLabelContaining 按子串找标签并返回首个命中。
// 不能用 tt.Find：那是全等匹配，而代码高亮与摘要块把整段内容画成一个大标签。
func findLabelContaining(tt *ui.Tester, marker string) (ui.Rect, bool) {
	for _, s := range tt.Texts() {
		if strings.Contains(s, marker) {
			if r, ok := tt.Find(s); ok {
				return r, true
			}
		}
	}
	return ui.Rect{}, false
}

// assertLastLineVisible 断言 marker 文本已渲染且底边在窗口之内。
func assertLastLineVisible(t *testing.T, tt *ui.Tester, h int, marker string) {
	t.Helper()
	r, ok := findLabelContaining(tt, marker)
	if !ok {
		t.Fatalf("最后一行 %q 没渲染出来（滚到底后仍不可见）", marker)
	}
	bottom := r.Y + r.H
	if bottom > float32(h)-sidePaneScrollBottomSlack {
		t.Fatalf("最后一行被裁：%q 底边 %.1f，窗口高 %d（可用区应小于 %.1f）",
			marker, bottom, h, float32(h)-sidePaneScrollBottomSlack)
	}
}

// TestSidePaneViewsScrollReachesBottom 覆盖各家面板式视图。
func TestSidePaneViewsScrollReachesBottom(t *testing.T) {
	const w, h = 1180, 800

	cases := []struct {
		name   string
		marker string
		open   func(t *testing.T, app *ChatApp)
	}{
		{
			name:   "plan",
			marker: "MILE-END-PLAN",
			open: func(t *testing.T, app *ChatApp) {
				var b strings.Builder
				b.WriteString("## 计划\n\n")
				for i := 0; i < 60; i++ {
					fmt.Fprintf(&b, "- 第 %d 步：说明这一条步骤的内容\n\n", i)
				}
				b.WriteString("MILE-END-PLAN\n")
				app.OpenPlanTab(b.String(), "Pending")
			},
		},
		{
			name:   "diff",
			marker: "LAST-DIFF-LINE",
			open: func(t *testing.T, app *ChatApp) {
				var b strings.Builder
				b.WriteString("@@ -1 +1 @@\n")
				for i := 0; i < 160; i++ {
					fmt.Fprintf(&b, "+line-%03d-DIFF-CONTENT\n", i)
				}
				b.WriteString("+LAST-DIFF-LINE\n")
				app.OpenDiffTab("pkg/main.go", b.String())
			},
		},
		{
			name:   "file",
			marker: "LAST-FILE-LINE",
			open: func(t *testing.T, app *ChatApp) {
				var b strings.Builder
				for i := 0; i < 200; i++ {
					fmt.Fprintf(&b, "line-%03d-CONTENT\n", i)
				}
				b.WriteString("LAST-FILE-LINE\n")
				app.OpenFileTab("pkg/main.go", b.String())
			},
		},
		{
			name:   "terminal",
			marker: "LAST-TERMINAL-LINE",
			open: func(t *testing.T, app *ChatApp) {
				var b strings.Builder
				for i := 0; i < 200; i++ {
					fmt.Fprintf(&b, "term-%03d-LINE\n", i)
				}
				b.WriteString("LAST-TERMINAL-LINE\n")
				app.OpenTerminalTab("term-test", "make test", b.String(), "Exited", 0)
			},
		},
		{
			name:   "bash-output",
			marker: "LAST-BASH-LINE",
			open: func(t *testing.T, app *ChatApp) {
				var b strings.Builder
				for i := 0; i < 200; i++ {
					fmt.Fprintf(&b, "out-%03d-BASH-LINE\n", i)
				}
				b.WriteString("LAST-BASH-LINE\n")
				path := filepath.Join(t.TempDir(), "out.log")
				if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
					t.Fatal(err)
				}
				app.OpenBashOutputTab(bash.BackgroundTaskSnapshot{
					ID: "bg-scroll-test", Command: "echo", OutputPath: path,
				})
			},
		},
		{
			name:   "knowledge-chunks",
			marker: "LAST-KNOWLEDGE-CHUNK",
			open: func(t *testing.T, app *ChatApp) {
				chunks := make([]knowledge.Chunk, 0, 30)
				for i := 0; i < 30; i++ {
					text := fmt.Sprintf("第 %d 块正文：这是一段用来撑高分块卡片的内容。", i)
					if i == 29 {
						text = "LAST-KNOWLEDGE-CHUNK"
					}
					chunks = append(chunks, knowledge.Chunk{
						ID: fmt.Sprintf("chunk-%02d", i), Index: i, Text: text,
					})
				}
				app.OpenSidePaneTab(&SidePaneTab{
					ID:   "knowledge-chunks:kb-scroll-test",
					Kind: SidePaneTabKnowledgeChunks,
					Data: &KnowledgeChunksTabData{ItemTitle: "滚到底测试条目", Chunks: chunks},
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withTempHome(t)
			app := NewChatApp(nil, nil, nil, nil)
			app.ActiveTab = 0
			app.SidebarOpen = false
			app.OpenSidePane()
			tc.open(t, app)

			tt := ui.NewTesterWith(app.View, w, h, ui.TesterOptions{Dark: true})
			tt.Frame()
			scrollSidePaneToBottom(tt, w, h, 25)
			assertLastLineVisible(t, tt, h, tc.marker)
		})
	}
}

// TestTraceViewScrollReachesBottom 轨迹面板：最后一条调用的正文本身比视口还高，
// 必须能整段滚进可视区（只看行标题会漏判——标题早在窗口内，正文尾巴在裁剪区外）。
func TestTraceViewScrollReachesBottom(t *testing.T) {
	const w, h = 1280, 800
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "轨迹滚动测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	var msgs []types.ModelMessage
	for i := 0; i < 30; i++ {
		msgs = append(msgs,
			types.ModelMessage{Role: types.RoleUser, Content: types.NewTextContent(fmt.Sprintf("问题 %d", i))},
			types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent(fmt.Sprintf("回答 %d", i))},
		)
	}
	var tail strings.Builder
	tail.WriteString("正文开头\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&tail, "TAILLINE-%02d\n", i)
	}
	tail.WriteString("LAST-TRACE-LINE")
	msgs[len(msgs)-1].Content = types.NewTextContent(tail.String())
	sess.Messages = msgs
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)
	app.OpenTraceTab(sess.ID, sess.Title)

	tt := ui.NewTesterWith(app.View, w, h, ui.TesterOptions{Dark: true})
	tt.Frame()
	scrollSidePaneToBottom(tt, w, h, 40)

	var body string
	for _, s := range tt.Texts() {
		if strings.Contains(s, "TAILLINE") {
			body = s
		}
	}
	if body == "" {
		t.Fatalf("最后一条调用的正文没有渲染")
	}
	r, _ := tt.Find(body)
	if got := r.Y + r.H; got > float32(h)-sidePaneScrollBottomSlack {
		t.Fatalf("最后一条调用正文被裁：底边 %.1f，窗口高 %d", got, h)
	}
}

// TestSubagentViewScrollReachesBottom 子智能体面板的两条渲染路径都要能滚到底：
// 有子会话走完整对话，没有则退回摘要块。
func TestSubagentViewScrollReachesBottom(t *testing.T) {
	const w, h = 1180, 800

	t.Run("conversation", func(t *testing.T) {
		withTempHome(t)
		app := NewChatApp(nil, nil, nil, nil)
		app.ActiveTab = 0
		app.SidebarOpen = false

		var history []types.ModelMessage
		for i := 0; i < 40; i++ {
			history = append(history,
				types.ModelMessage{Role: types.RoleUser, Content: types.NewTextContent(fmt.Sprintf("第 %d 轮提问", i))},
				types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent(
					fmt.Sprintf("第 %d 轮回答。%s", i, strings.Repeat("这是一段用来撑高面板的说明文字。", 4)))},
			)
		}
		// 收尾用一个「用户气泡」：连续两条 assistant 会被合并进同一段正文，
		// 那样最后一行就落不到面板底部（测不到要测的东西）。
		history = append(history, types.ModelMessage{
			Role: types.RoleUser, Content: types.NewTextContent("LAST-SUBAGENT-LINE"),
		})
		data := &SubagentTabData{
			AgentID:      "agent_scroll",
			SubagentType: "explore",
			Description:  "滚到底测试",
			Status:       "Completed",
		}
		data.Messages = hydrateMessages(history, hydrateOptions{})
		app.OpenSidePaneTab(&SidePaneTab{
			ID: "subagent:agent_scroll", Kind: SidePaneTabSubagent, Title: "滚到底测试", Data: data,
		})

		tt := ui.NewTesterWith(app.View, w, h, ui.TesterOptions{Dark: true})
		tt.Frame()
		scrollSidePaneToBottom(tt, w, h, 40)
		assertLastLineVisible(t, tt, h, "LAST-SUBAGENT-LINE")
	})

	t.Run("fallback", func(t *testing.T) {
		withTempHome(t)
		app := NewChatApp(nil, nil, nil, nil)
		app.ActiveTab = 0
		app.SidebarOpen = false

		var report strings.Builder
		for i := 0; i < 120; i++ {
			fmt.Fprintf(&report, "第 %d 段报告内容，用来把摘要块撑得比视口还高。\n", i)
		}
		report.WriteString("LAST-SUBAGENT-REPORT")
		data := &SubagentTabData{
			AgentID:      "agent_fallback",
			SubagentType: "explore",
			Description:  "摘要兜底滚到底",
			Status:       "Completed",
			Prompt:       "调研任务",
			Report:       report.String(),
		}
		app.OpenSidePaneTab(&SidePaneTab{
			ID: "subagent:agent_fallback", Kind: SidePaneTabSubagent, Title: "摘要兜底滚到底", Data: data,
		})

		tt := ui.NewTesterWith(app.View, w, h, ui.TesterOptions{Dark: true})
		tt.Frame()
		scrollSidePaneToBottom(tt, w, h, 40)
		assertLastLineVisible(t, tt, h, "LAST-SUBAGENT-REPORT")
	})
}

package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/types"
)

// 过程分组区的视觉快照：轮级「已工作」→ 组级「已探索 N 项」→ 单条工具行。
// 纯展示用例，不做 golden image 对比，导出 PNG 便于人工核对排版层级。
func TestWorkFlowSnapshot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarOpen = true
	app.SidebarWidth = SidebarDefaultWidth

	reasoning := func(text string, d time.Duration) MessagePart {
		return MessagePart{
			Kind:      PartReasoning,
			Text:      text,
			Reasoning: &ReasoningItem{Duration: d},
		}
	}
	tool := func(name, input, output string) MessagePart {
		return MessagePart{
			Kind: PartTool,
			Tool: &ToolDisplayItem{
				ToolCallID: name + input,
				ToolName:   name,
				Input:      input,
				Output:     output,
				State:      types.ToolStateCompleted,
			},
		}
	}

	app.Messages = []*ChatMessageItem{
		{
			ID:   1,
			Role: types.RoleUser,
			Text: "这个多出来的空壳项目是哪来的？",
			Done: true,
		},
		{
			ID:             2,
			Role:           types.RoleAssistant,
			Done:           true,
			FoldOpen:       true,
			WorkGroupOpen:  map[int]bool{0: true},
			TurnDurationMs: 43 * time.Second,
			Parts: []MessagePart{
				tool("Grep", `{"pattern":"已导入的 ZCode 会话|已导入的ZCode会话"}`, "zcode_import.go:88: ..."),
				reasoning("the fallback project is created during import, unconditionally, even when the archive contains no sessions at all — so every import leaves an empty shell project behind.", 700*time.Millisecond),
				tool("Bash", `{"command":"git status","description":"Check repo状态"}`, "On branch main\nnothing to commit"),
				reasoning("let me inspect the import code...", 1*time.Second),
				tool("Read", `{"file_path":"/home/dev/.cofellow/worktrees/1afea775bdeff765/94b8/CoFellow/internal/ui/zcode_import.go"}`, "package ui\n"),
				reasoning("the fallback project is unconditional...", 1*time.Second),
				tool("Grep", `{"pattern":"ensureImportFallbackProject|importedSessionsProject"}`, "zcode_import.go:120: ..."),
				tool("Read", `{"file_path":"/home/dev/.cofellow/worktrees/1afea775bdeff765/94b8/CoFellow/internal/ui/chat.go"}`, "package ui\n"),
				reasoning("checking the projects state store...", 4*time.Second),
				tool("TodoWrite", `{"todos":[{"content":"确认兜底项目登记逻辑","status":"in_progress"}]}`, "ok"),
				{
					Kind: PartText,
					Text: "看完了代码和数据，结论很明确：这是导入功能自带的「兜底项目」，当前实现是**无条件登记**，所以多出来的其实是空壳项目。",
				},
			},
		},
	}

	tt := ui.NewTesterWith(app.View, 900, 780, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(50 * time.Millisecond)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil image")
	}
	outPath := filepath.Join(os.TempDir(), "cofellow_work_flow_snapshot.png")
	savePNG(t, outPath, img)
	t.Logf("✨ Work flow snapshot exported to: %s", outPath)

	// 悬停态：行骨架的浅底只有鼠标扫过才出现，单看静态图无法核对。
	if rect, ok := tt.Find("思考 · 持续不到 1 秒"); ok {
		tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
		hoverPath := filepath.Join(os.TempDir(), "cofellow_work_flow_hover.png")
		savePNG(t, hoverPath, tt.Image())
		t.Logf("✨ Work flow hover snapshot exported to: %s", hoverPath)
	}

	// 展开动效：点开第一段思考，分别在 100ms（动画中）与 250ms（完成）各截一帧，
	// 核对裁高是否与箭头同步、中途有无布局跳变。
	if err := tt.Click("思考 · 持续不到 1 秒"); err != nil {
		t.Fatalf("click reasoning row: %v", err)
	}
	tt.Advance(30 * time.Millisecond)
	tt.Frame()
	midPath := filepath.Join(os.TempDir(), "cofellow_work_flow_expand_mid.png")
	savePNG(t, midPath, tt.Image())
	t.Logf("✨ Work flow expand mid snapshot exported to: %s", midPath)

	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	openPath := filepath.Join(os.TempDir(), "cofellow_work_flow_expand_open.png")
	savePNG(t, openPath, tt.Image())
	t.Logf("✨ Work flow expand open snapshot exported to: %s", openPath)

	// 浅色主题：行骨架的颜色全部走主题令牌，浅色下要单独核对一次对比度。
	light := ui.NewTesterWith(app.View, 900, 780, ui.TesterOptions{Dark: false})
	light.Frame()
	time.Sleep(50 * time.Millisecond)
	light.Frame()
	lightPath := filepath.Join(os.TempDir(), "cofellow_work_flow_light.png")
	savePNG(t, lightPath, light.Image())
	t.Logf("✨ Work flow light snapshot exported to: %s", lightPath)

	// 窄窗口：右槽固定 56px，标题必须让位而不是把行撑破。
	narrow := ui.NewTesterWith(app.View, 720, 780, ui.TesterOptions{Dark: true})
	narrow.Frame()
	narrow.Frame()
	narrowPath := filepath.Join(os.TempDir(), "cofellow_work_flow_narrow.png")
	savePNG(t, narrowPath, narrow.Image())
	t.Logf("✨ Work flow narrow snapshot exported to: %s", narrowPath)
}

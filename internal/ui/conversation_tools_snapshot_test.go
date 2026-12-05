package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/types"
)

// 专门测试并导出对齐用户截图的高保真全景工具调用视图
func TestChatApp_ExportRichToolCardsSnapshot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarOpen = true
	app.SidebarWidth = SidebarDefaultWidth

	// 构造用户发问
	app.Messages = []*ChatMessageItem{
		{
			ID:   1,
			Role: types.RoleUser,
			Text: "请按 ZCode 原版规范重构工具调用与思考过程展示",
			Done: true,
		},
		{
			ID:            2,
			Role:          types.RoleAssistant,
			Text:          "已为您完成工具卡片专属高保真渲染与思考过程优化，完全对齐 ZCode 原版桌面规范。",
			Reasoning:     "the edit button, the message text will populate the input field and changes the UI status message to indicate editing mode. It appears that the recent context contains a user-initiated edit, along with a 'copy' button.\n\nThe visual representation in the image suggests a session with multiple 'copy' buttons and an uncompleted task. It seems like the visual representation has a task that has finished the processing step.",
			ReasoningOpen: true, // 展开思考过程
			Done:          true,
			Tools: []*ToolDisplayItem{
				// 1. 待办卡片 (TodoWrite)
				{
					ToolCallID: "todo-1",
					ToolName:   "TodoWrite",
					Input: `{"todos":[
						{"content":"修复回到底部悬浮圆钮水平居中对齐 (对齐输入卡片轴线)", "status":"in_progress", "priority":"high"},
						{"content":"给用户气泡操作栏补充「编辑」按钮 (填回输入框修改)", "status":"pending", "priority":"high"},
						{"content":"重构助手轮次聚合：TurnHeader 与操作栏仅在整轮首尾渲染一次", "status":"pending", "priority":"high"},
						{"content":"运行测试与视觉快照验证修复结果", "status":"pending", "priority":"medium"}
					]}`,
					State:    types.ToolStateCompleted,
					Expanded: true, // 展开待办清单
				},
				// 2. 查阅文件 (Read)
				{
					ToolCallID: "read-1",
					ToolName:   "Read",
					Input:      `{"file_path":"apps/zcode-go/internal/ui/chat.go"}`,
					Output:     "package ui\n\nimport (\n\t\"github.com/egoist/mygo/ui\"\n)\n",
					State:      types.ToolStateCompleted,
					Expanded:   false,
				},
				// 3. 编辑文件 Diff 卡 (Edit)
				{
					ToolCallID: "edit-1",
					ToolName:   "Edit",
					Input:      `{"file_path":"apps/zcode-go/internal/ui/chat.go"}`,
					Output: `--- chat.go
+++ chat.go
@@ -1,5 +1,6 @@
+	// 回到底部悬浮小圆钮 (原版 ConversationBackToBottomButton)
-	app.renderBackToBottomButton(c, contentWidth)
+	app.renderBackToBottomButton(c)`,
					State:    types.ToolStateCompleted,
					Expanded: true, // 展开 Diff
				},
				// 4. 终端执行卡 (Bash)
				{
					ToolCallID: "bash-1",
					ToolName:   "Bash",
					Input:      `{"command":"go -C apps/zcode-go test -v ./internal/ui/ -run TestChatApp_BackToBottom"}`,
					Output: `=== RUN   TestChatApp_BackToBottomAndMessageActions
--- PASS: TestChatApp_BackToBottomAndMessageActions (0.10s)
PASS
ok  	liyp.cc/cofellow/internal/ui	0.157s`,
					State:    types.ToolStateCompleted,
					Expanded: true, // 展开终端
				},
			},
		},
	}

	const winW, winH = 1180, 1360
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(50 * time.Millisecond)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil image")
	}

	outPath := filepath.Join(os.TempDir(), "cofellow_rich_tools_snapshot.png")
	savePNG(t, outPath, img)
	t.Logf("✨ Rich tool cards snapshot exported successfully to: %s", outPath)
}

// TestExportExpandedTerminalAndDiffSnapshot 导出组内展开的终端块与差异块，
// 用于核对命令/输出分块、导线关联与 diff 行号槽。
func TestExportExpandedTerminalAndDiffSnapshot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "看下 store 层并改一下错误处理", Done: true},
		{
			ID:             2,
			Role:           types.RoleAssistant,
			Done:           true,
			FoldOpen:       true,
			WorkGroupOpen:  map[int]bool{0: true},
			TurnDurationMs: 12 * time.Second,
			Parts: []MessagePart{
				{Kind: PartTool, Tool: &ToolDisplayItem{
					ToolCallID: "bash-1",
					ToolName:   "Bash",
					Input:      `{"command":"cd /home/dev/VSCode/relaywatch && grep -n \"type Channel struct\" -A 15 internal/store/models.go && grep -n \"func (h *ChannelHandler) List\" -A 20 internal/http/handlers.go | head -40","description":"Read Channel model and list handler"}`,
					Output:     "210:type Channel struct {\n211-\tID      int64\n212-\tOwnerID *int64 // NULL = 全局共享渠道（admin 建，所有用户可引用）\n213-\tName    string\n214-\tType    string // telegram | webhook | ...\n215-\tConfig  string // JSON, 敏感字段（M4 加密）\n216-\tTemplate string // 自定义模板，空则用默认\n217-\tEnabled bool\n218-\tCreatedAt time.Time\n219-\tUpdatedAt time.Time\n220-}\n--\n// error handling: warn on missing owner\n",
					State:      types.ToolStateCompleted,
					Expanded:   true,
				}},
				{Kind: PartTool, Tool: &ToolDisplayItem{
					ToolCallID: "edit-1",
					ToolName:   "Edit",
					Input:      `{"file_path":"internal/store/models.go"}`,
					Output:     "--- internal/store/models.go\n+++ internal/store/models.go\n@@ -208,7 +208,9 @@\n type Channel struct {\n \tID      int64\n-\tOwnerID *int64\n+\tOwnerID *int64 // NULL = 全局共享渠道（admin 建，所有用户可引用）\n+\tCreatedBy string\n \tName    string\n \tType    string\n \tConfig  string\n",
					State:      types.ToolStateCompleted,
					Expanded:   true,
				}},
				{Kind: PartText, Text: "看完了，字段含义已经补上注释。"},
			},
		},
	}

	tt := ui.NewTesterWith(app.View, 1000, 980, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(50 * time.Millisecond)
	tt.Frame()
	out := filepath.Join(os.TempDir(), "cofellow_expanded_terminal_diff.png")
	savePNG(t, out, tt.Image())
	t.Logf("✨ Expanded terminal/diff snapshot: %s", out)

	light := ui.NewTesterWith(app.View, 1000, 980, ui.TesterOptions{Dark: false})
	light.Frame()
	time.Sleep(50 * time.Millisecond)
	light.Frame()
	lightOut := filepath.Join(os.TempDir(), "cofellow_expanded_terminal_diff_light.png")
	savePNG(t, lightOut, light.Image())
	t.Logf("✨ Expanded terminal/diff light snapshot: %s", lightOut)
}

// 验证在超长命令场景下，终端卡片标题保持完整水平展示，展开后具备顶栏复制按钮与等宽输出
func TestTerminalCardLongCommandLayoutAndStyle(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	longCmd := "cd /home/dev/VSCode/ZCode/apps/zcode-go && grep -n \"machine.Transition\\|machine.Reset\\|\\.Phase\" internal/core/loop/loop.go | head -30 && echo 'DONE'"

	app.Messages = []*ChatMessageItem{
		{
			ID:   1,
			Role: types.RoleUser,
			Text: "执行命令",
			Done: true,
		},
		{
			ID:   2,
			Role: types.RoleAssistant,
			Done: true,
			Tools: []*ToolDisplayItem{
				{
					ToolCallID: "bash-long",
					ToolName:   "Bash",
					Input:      `{"command":"` + longCmd + `"}`,
					Output:     "184: l.machine.Reset()\n475: if phase == machine.PhaseError\n--- PASS\n",
					State:      types.ToolStateCompleted,
					Expanded:   true,
				},
			},
		},
	}

	tt := ui.NewTesterWith(app.View, 800, 600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("终端") {
		t.Fatalf("expected '终端' title to be present horizontally")
	}
	if !tt.HasText("复制") {
		t.Fatalf("expected terminal header copy button to be present")
	}
	if !tt.HasText("184: l.machine.Reset()") {
		t.Fatalf("expected terminal output line to be present")
	}
}

// 验证侧栏超长项目名称在悬停时启动平滑跑马灯滚动
func TestProjectNameMarqueeScrollOnHover(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarOpen = true
	app.SidebarWidth = 240
	app.ProjectsExpanded = true
	longName := "LobeHub Redesign Project Extremely Long Name"
	app.Projects = []*ProjectItem{
		{ID: "p1", Name: longName, Path: "/workspace/lobe"},
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 初始未悬停：标题已渲染
	if !tt.HasText(longName) {
		t.Fatalf("expected project name to be rendered")
	}

	rect, ok := tt.Find(longName)
	if !ok {
		rect = ui.Rect{X: 20, Y: 100, W: 200, H: 28}
	}

	// 鼠标悬停到项目行上，推进时间触发跑马灯
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Advance(800 * time.Millisecond)
	tt.Frame()

	app.mu.Lock()
	st := app.TitleMarquees["proj_p1"]
	var offset float32
	if st != nil {
		offset = st.offset
	}
	app.mu.Unlock()
	if offset <= 0 {
		t.Fatalf("expected marquee offset > 0 when hovering a long project name, got %v", offset)
	}
}

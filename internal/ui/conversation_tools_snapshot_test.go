package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/core/types"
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
ok  	zcode-go/internal/ui	0.157s`,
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

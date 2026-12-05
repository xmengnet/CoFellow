package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// TestChatApp_ExportMessageActionsSnapshot 导出消息操作栏与内联编辑的视觉快照，
// 便于在改动 conversation.go 的布局后人工核对（项目没有 golden image 对比）。
func TestChatApp_ExportMessageActionsSnapshot(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "消息操作视觉验收")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.ModelMessageContent{IsText: true, Text: "system prompt"}},
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "请帮我创建 main.go 并验证测试脚本"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "我会先写入文件，然后执行测试脚本。"},
			ToolCalls: []types.ModelToolCall{
				{ID: "call_1", Name: "write", Input: []byte(`{"file_path":"/tmp/main.go"}`)},
			},
		},
		{Role: types.RoleTool, ToolCallID: "call_1", Content: types.ModelMessageContent{IsText: true, Text: "File successfully written to /tmp/main.go (47 bytes)"}},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "### ✅ 全部任务完成\n\n1. 创建了 `main.go`\n2. 创建并运行了测试脚本，输出 `e2e-success`。"}},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	savePNG(t, "/tmp/cofellow_message_actions.png", tt.Image())

	// 内联编辑态：气泡原地变输入框，底部 Composer 不受影响。
	if len(app.Messages) == 0 {
		t.Fatal("expected hydrated messages")
	}
	app.Messages[0].Editing = true
	app.Messages[0].EditText = "请帮我创建 main.go，并把测试脚本改成检查退出码"
	tt.Frame()
	tt.Frame()
	savePNG(t, "/tmp/cofellow_message_edit.png", tt.Image())
}

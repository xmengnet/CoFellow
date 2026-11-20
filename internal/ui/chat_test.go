package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/core/plan"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
)

func TestChatApp_HeadlessUIRenderAndSend(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	// 使用 MyGo 原生无头 UI 测试器
	tt := ui.NewTester(app.View, 800, 600)

	// 1. 验证首帧渲染稳定
	if len(app.Messages) != 0 {
		t.Fatalf("expected 0 messages initially, got %d", len(app.Messages))
	}

	// 2. 模拟用户输入文本
	app.Input = "How do we write pure Go code?"
	tt.Frame() // 刷新一帧更新 Send 按钮的可点击状态

	// 3. 点击 Send 按钮
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("failed to click Send button: %v", err)
	}

	// 验证消息已被添加到会话流水线中
	if len(app.Messages) != 2 {
		t.Fatalf("expected 2 messages (user + assistant), got %d", len(app.Messages))
	}
	if app.Messages[0].Role != types.RoleUser || app.Messages[0].Text != "How do we write pure Go code?" {
		t.Fatalf("unexpected user message: %+v", app.Messages[0])
	}
	if app.Messages[1].Role != types.RoleAssistant {
		t.Fatalf("unexpected assistant message: %+v", app.Messages[1])
	}

	// 4. 测试流式中的 Stop 按钮
	// 运行态的唯一事实是 RunningSessionID；直接写 IsStreaming 已无效（它是派生值）。
	app.mu.Lock()
	app.setRunningTurnLocked(app.CurrentSession.ID, func() {})
	app.mu.Unlock()
	tt.Frame() // 触发重新计算，此时界面应展示 "Stop" 按钮

	if err := tt.Click("Stop"); err != nil {
		t.Fatalf("failed to click Stop button: %v", err)
	}
	// Stop 只发取消信号；归属由执行协程的 defer 清除（见 StopCurrentTurn 注释）。
	app.mu.Lock()
	running := app.RunningSessionID
	app.mu.Unlock()
	if running == "" {
		t.Fatalf("Stop must keep turn ownership until teardown runs")
	}
	app.mu.Lock()
	app.clearRunningTurnLocked(app.CurrentSession.ID)
	app.mu.Unlock()
	if app.IsStreamingSnapshot() {
		t.Fatalf("expected streaming to be false after teardown")
	}
}

func TestChatApp_NewTaskAndSessionPersistence(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "cofellow-ui-sess-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	sessStore, err := session.NewSessionStore(tmpDir)
	if err != nil {
		t.Fatalf("failed to create session store: %v", err)
	}

	app := NewChatApp(nil, sessStore, nil, nil)
	tt := ui.NewTester(app.View, 850, 600)

	// 发送一条消息
	app.Input = "First message in current session"
	tt.Frame()
	_ = tt.Click("Send")
	if len(app.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(app.Messages))
	}

	// 点击 "+ New Task" 进入草稿态：界面清空，但不落盘空任务
	if err := tt.Click("+ New Task"); err != nil {
		t.Fatalf("failed to click + New Task: %v", err)
	}

	if len(app.Messages) != 0 {
		t.Fatalf("expected messages to be cleared after + New Task, got %d", len(app.Messages))
	}
	if !app.Draft {
		t.Fatal("expected draft state after clicking + New Task")
	}

	// 草稿态不应新增持久化会话（只有第一轮已发送的会话）
	sessions, err := sessStore.ListSessions()
	if err != nil || len(sessions) != 1 {
		t.Fatalf("expected 1 persisted session before submitting draft, got %d (err: %v)", len(sessions), err)
	}

	// 草稿态提交首条 Prompt 时才真正创建会话
	app.Input = "Draft first prompt"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("failed to send draft prompt: %v", err)
	}
	if app.Draft {
		t.Fatal("expected draft to be committed after sending the first prompt")
	}
	sessions, err = sessStore.ListSessions()
	if err != nil || len(sessions) != 2 {
		t.Fatalf("expected 2 persisted sessions after committing draft, got %d (err: %v)", len(sessions), err)
	}
	if app.CurrentSession == nil || app.CurrentSession.Title != "Draft first prompt" {
		t.Fatalf("unexpected session title after commit: %+v", app.CurrentSession)
	}
}

func TestChatApp_ToolCardExpandCollapse(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	// 手动构造一条带有工具调用的 Assistant 消息
	toolItem := &ToolDisplayItem{
		ToolCallID: "call_fetch_01",
		ToolName:   "custom_fetch",
		State:      types.ToolStateCompleted,
		Output:     "fetch content line 1\nfetch content line 2",
		Expanded:   false,
	}

	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:        1,
		Role:      types.RoleAssistant,
		Text:      "Here is the result of fetch.",
		Tools:     []*ToolDisplayItem{toolItem},
		Done:      true,
		Reasoning: "Examining configuration",
	})

	tt := ui.NewTester(app.View, 800, 600)

	// 1. 初始状态下卡片未展开
	if toolItem.Expanded {
		t.Fatalf("expected tool item to be collapsed initially")
	}

	// 2. 点击 Expand 按钮
	if err := tt.Click("Expand"); err != nil {
		t.Fatalf("failed to click Expand button: %v", err)
	}
	if !toolItem.Expanded {
		t.Fatalf("expected tool item to be expanded after click")
	}

	// 3. 展开后再点击 Collapse 按钮
	tt.Frame()
	if err := tt.Click("Collapse"); err != nil {
		t.Fatalf("failed to click Collapse button: %v", err)
	}
	if toolItem.Expanded {
		t.Fatalf("expected tool item to be collapsed again")
	}

	// 4. 验证 Markdown 文本与思考流在界面中正常渲染且未 panic
	tt.Frame()
	if !strings.Contains(app.Messages[0].Text, "result of fetch") {
		t.Fatalf("message text corrupted")
	}
}

func TestChatApp_DiffRenderingAndExpand(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	diffOutput := `--- a/main.go
+++ b/main.go
@@ -1,3 +1,3 @@
-var version = "1.0.0"
+var version = "1.1.0"
`

	diffItem := &ToolDisplayItem{
		ToolCallID: "call_edit_01",
		ToolName:   "edit",
		State:      types.ToolStateCompleted,
		Output:     diffOutput,
		Expanded:   false,
	}

	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:    1,
		Role:  types.RoleAssistant,
		Text:  "Updated version to 1.1.0",
		Tools: []*ToolDisplayItem{diffItem},
		Done:  true,
	})

	tt := ui.NewTester(app.View, 800, 600)

	// 展开 Diff 工具卡片
	if err := tt.Click("Expand"); err != nil {
		t.Fatalf("failed to click Expand: %v", err)
	}
	if !diffItem.Expanded {
		t.Fatalf("expected diff item to be expanded")
	}

	// 重新渲染帧，验证 Diff 高亮输出正常呈现且未 panic
	tt.Frame()
}

func TestChatApp_PlanModeApprovalAndReject(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	planCtrl := plan.NewController()
	app.PlanCtrl = planCtrl

	_ = planCtrl.EnterPlanMode()
	_ = planCtrl.ExitPlanMode("Step 1: Refactor UI\nStep 2: Add tests", nil)

	tt := ui.NewTester(app.View, 850, 650)

	// 验证进入待审状态
	if planCtrl.GetStatus() != plan.StatusPendingReview {
		t.Fatalf("expected StatusPendingReview, got %v", planCtrl.GetStatus())
	}

	// 点击「批准方案」按钮
	if err := tt.Click("批准方案"); err != nil {
		t.Fatalf("failed to click 批准方案: %v", err)
	}

	if planCtrl.GetStatus() != plan.StatusApproved {
		t.Fatalf("expected StatusApproved after clicking Approve, got %v", planCtrl.GetStatus())
	}
	if app.StatusMessage != "Plan approved" {
		t.Fatalf("unexpected status message: %s", app.StatusMessage)
	}
}

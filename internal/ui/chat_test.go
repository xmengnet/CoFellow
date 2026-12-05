package ui

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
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
	app.setRunningTurnLocked(app.CurrentSession.ID, func(error) {})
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

// TestChatApp_SendButtonReturnsFocusToComposer 验证发送后焦点回到输入框。
//
// 回归背景：发送按钮与停止按钮在同一个树位置渲染。鼠标点发送会把焦点
// 留在按钮上；流式开始后按钮变成停止按钮，此时按 Enter/Space 会被
// mygo 当成「点击聚焦按钮」直接停掉本轮，用户看到的是「没插手却被中断」
// （TurnUsageRecord.InterruptReason=desktop-stop）。
func TestChatApp_SendButtonReturnsFocusToComposer(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTester(app.View, 800, 600)

	// 先发一条进入会话态：草稿→会话会重建输入框，焦点本来就会丢，
	// 这里验证的是稳定会话态下的发送。
	app.Input = "first"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("failed to click Send button: %v", err)
	}
	tt.Frame()

	app.Input = "second"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("failed to click Send button: %v", err)
	}
	tt.Frame() // 消费 focusComposerFrames

	if !tt.Focused("消息输入") {
		t.Fatal("发送后焦点应回到输入框，否则流式中的 Enter/Space 会停掉本轮")
	}
}

// TestChatApp_SendThenEnterDoesNotStopTurn 验证焦点留在发送按钮上时，
// 流式中的 Enter 不会误触停止按钮。
//
// 发送按钮与停止按钮必须使用不同的元素 id：共用 id 时，点过发送留下的
// 焦点会直接落到停止按钮上，用户习惯性再按一次 Enter 就停掉了刚起跑的本轮
// （TurnUsageRecord.InterruptReason=desktop-stop，steps=0）。
func TestChatApp_SendThenEnterDoesNotStopTurn(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTester(app.View, 800, 600)

	// 先发一条进入会话态。
	app.Input = "first"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("failed to click Send button: %v", err)
	}
	tt.Frame()

	app.Input = "second"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("failed to click Send button: %v", err)
	}
	tt.Frame()

	// 输入已清空，发送按钮不可发送但仍可聚焦：按一下把焦点移到按钮上，
	// 复现「点过发送、焦点留在按钮上」的状态。
	rect, ok := tt.Find("Send")
	if !ok {
		t.Fatal("Send button not found")
	}
	cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
	tt.Press(cx, cy)
	tt.Release(cx, cy)
	tt.Frame()
	if !tt.Focused("Send") {
		t.Fatal("前置条件不成立：焦点应停在发送按钮上")
	}

	// 流式开始：同一位置变成停止按钮。
	app.mu.Lock()
	app.setRunningTurnLocked(app.CurrentSession.ID, func(error) {})
	app.StatusMessage = ""
	app.mu.Unlock()
	tt.Frame()

	// 用户习惯性再按一次 Enter：不能停掉本轮。
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	app.mu.Lock()
	status := app.StatusMessage
	app.mu.Unlock()
	if status == "Stopped" {
		t.Fatal("Enter 误触了停止按钮：发送按钮与停止按钮必须使用不同的元素 id")
	}
	app.mu.Lock()
	app.clearRunningTurnLocked(app.CurrentSession.ID)
	app.mu.Unlock()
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

// TestChatApp_ToolCardShowsArtifactChip 工具卡要把产物（截图/文件）渲染成可点条目，
// 不再只有一段文本输出。
func TestChatApp_ToolCardShowsArtifactChip(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	toolItem := &ToolDisplayItem{
		ToolCallID: "call_artifact_01",
		ToolName:   "screenshot",
		State:      types.ToolStateCompleted,
		Output:     "saved screenshot",
		Artifacts: []types.ToolArtifact{{
			ID:    "a1",
			Kind:  "file",
			Path:  "/tmp/report.pdf",
			Name:  "report.pdf",
			MIME:  "application/pdf",
			Bytes: 2048,
			Label: "验收报告",
		}},
	}
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:    1,
		Role:  types.RoleAssistant,
		Text:  "已完成。",
		Tools: []*ToolDisplayItem{toolItem},
		Done:  true,
	})

	tt := ui.NewTester(app.View, 900, 700)
	tt.Frame()
	if !tt.HasText("验收报告") {
		t.Fatal("artifact label must be visible in the tool card")
	}
	if !tt.HasText("2.0 KB") {
		t.Fatal("artifact size must be visible in the tool card")
	}
}

// TestChatApp_ToolCardRendersImageArtifactThumbnail 图片产物要能解码出缩略图，
// 不能因为坏文件/解码失败把整张卡片打崩。
func TestChatApp_ToolCardRendersImageArtifactThumbnail(t *testing.T) {
	dir := t.TempDir()
	// 1x1 PNG（透明像素）。
	pngBytes, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	path := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(path, pngBytes, 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:   1,
		Role: types.RoleAssistant,
		Text: "截图完成",
		Tools: []*ToolDisplayItem{{
			ToolCallID: "call_shot",
			ToolName:   "browser",
			State:      types.ToolStateCompleted,
			Output:     "saved",
			Artifacts: []types.ToolArtifact{{
				ID: "a1", Kind: "image", Path: path, Name: "shot.png",
				MIME: "image/png", Bytes: int64(len(pngBytes)), Label: "页面截图",
			}},
		}},
		Done: true,
	})

	tt := ui.NewTester(app.View, 900, 700)
	tt.Frame()
	if !tt.HasText("页面截图") {
		t.Fatal("image artifact label must be visible")
	}
}

// TestChatApp_TurnMediaGalleryShowsToolImages 轮末图片汇总：
// 本轮工具产生的图片必须固定显示在消息最下面，即使工具卡所在的折叠区收起。
func TestChatApp_TurnMediaGalleryShowsToolImages(t *testing.T) {
	dir := t.TempDir()
	pngBytes, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	var artifacts []types.ToolArtifact
	for _, name := range []string{"shot-a.png", "shot-b.png"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pngBytes, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		artifacts = append(artifacts, types.ToolArtifact{
			ID: name, Kind: "image", Path: path, Name: name,
			MIME: "image/png", Bytes: int64(len(pngBytes)), Label: name,
		})
	}
	// 非图片产物不应进入图片汇总。
	artifacts = append(artifacts, types.ToolArtifact{
		ID: "report", Kind: "file", Path: filepath.Join(dir, "report.pdf"),
		Name: "report.pdf", MIME: "application/pdf", Bytes: 10,
	})

	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:   1,
		Role: types.RoleAssistant,
		Text: "两轮截图完成",
		Tools: []*ToolDisplayItem{{
			ToolCallID: "call_shot", ToolName: "browser",
			State: types.ToolStateCompleted, Artifacts: artifacts,
		}},
		Done: true,
	})

	tt := ui.NewTester(app.View, 1100, 900)
	tt.Frame()
	if !tt.HasText("本轮图片") {
		t.Fatal("turn media gallery header missing")
	}
	if !tt.HasText("shot-a.png") || !tt.HasText("shot-b.png") {
		t.Fatal("image labels missing from the turn gallery")
	}
}

// TestChatApp_TurnMediaHiddenWhileRunning 验证执行中不渲染轮末图片汇总：
// 工具图片随结算增量出现会把正文不断顶走，轮次结束后再统一展示。
func TestChatApp_TurnMediaHiddenWhileRunning(t *testing.T) {
	dir := t.TempDir()
	pngBytes, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	path := filepath.Join(dir, "shot-running.png")
	if err := os.WriteFile(path, pngBytes, 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:   1,
		Role: types.RoleAssistant,
		Text: "还在跑",
		Tools: []*ToolDisplayItem{{
			ToolCallID: "call_shot", ToolName: "browser", State: types.ToolStateCompleted,
			Artifacts: []types.ToolArtifact{{
				ID: "shot", Kind: "image", Path: path, Name: "shot-running.png",
				MIME: "image/png", Bytes: int64(len(pngBytes)),
			}},
		}},
		Done: false,
	})

	tt := ui.NewTester(app.View, 1100, 900)
	tt.Frame()
	if tt.HasText("本轮图片") {
		t.Fatal("turn media gallery must stay hidden while the turn is still running")
	}
}

// TestChatApp_GeneratedImagesShownInline 验证模型直出图片渲染在正文之后，
// 并且不混入「本轮图片」工具汇总。
func TestChatApp_GeneratedImagesShownInline(t *testing.T) {
	dir := t.TempDir()
	pngBytes, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	path := filepath.Join(dir, "generated-1.png")
	if err := os.WriteFile(path, pngBytes, 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:   1,
		Role: types.RoleAssistant,
		Text: "画好了",
		GeneratedImages: []types.ToolArtifact{{
			ID: "gen-1", Kind: "image", Path: path, Name: "generated-1.png",
			MIME: "image/png", Bytes: int64(len(pngBytes)), Label: "模型生成图片",
		}},
		Done: true,
	})

	tt := ui.NewTester(app.View, 900, 700)
	tt.Frame()
	if !tt.HasText("生成图片") {
		t.Fatal("generated image section missing from the assistant message")
	}
	if tt.HasText("本轮图片") {
		t.Fatal("generated images must not be aggregated into the tool turn gallery")
	}
}

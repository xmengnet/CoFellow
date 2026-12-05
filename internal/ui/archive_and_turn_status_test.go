package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/types"
)

// TestArchiveInlineConfirmDismissOnClickOutside 验证点击外部区域时，行内「确认」按钮自动取消
func TestArchiveInlineConfirmDismissOnClickOutside(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	s1, err := store.CreateSession(".", "任务一")
	if err != nil {
		t.Fatalf("CreateSession s1: %v", err)
	}
	_, err = store.CreateSession(".", "任务二")
	if err != nil {
		t.Fatalf("CreateSession s2: %v", err)
	}
	app.SelectSession(s1.ID)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 模拟点击悬停归档图标进入确认态
	app.mu.Lock()
	app.ArchiveConfirmID = s1.ID
	app.mu.Unlock()

	tt.Frame()
	if !tt.HasText("确认归档") {
		t.Fatalf("expected '确认' button to appear, texts: %v", tt.Texts())
	}

	// 点击侧栏外部区域（如主内容区 (600, 400)）
	tt.ClickAt(600, 400)
	tt.Frame()

	app.mu.Lock()
	confirmID := app.ArchiveConfirmID
	app.mu.Unlock()
	if confirmID != "" {
		t.Fatalf("expected ArchiveConfirmID to be cleared after click outside, got %q", confirmID)
	}
	if tt.HasText("确认归档") {
		t.Fatalf("expected '确认' button to disappear after click outside, texts: %v", tt.Texts())
	}
}

// TestArchiveInlineConfirmDismissOnEscape 验证按 Escape 键退出行内确认态
func TestArchiveInlineConfirmDismissOnEscape(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	s1, err := store.CreateSession(".", "待归档任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	app.SelectSession(s1.ID)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	app.mu.Lock()
	app.ArchiveConfirmID = s1.ID
	app.mu.Unlock()

	tt.Frame()
	if !tt.HasText("确认归档") {
		t.Fatalf("expected '确认' button to appear")
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	app.mu.Lock()
	confirmID := app.ArchiveConfirmID
	app.mu.Unlock()
	if confirmID != "" {
		t.Fatalf("expected ArchiveConfirmID to be cleared after Escape, got %q", confirmID)
	}
}

// TestTaskContextMenuDirectlyArchives 验证右键菜单点击「归档任务」直接归档，不出现行内确认按钮
func TestTaskContextMenuDirectlyArchives(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	s1, err := store.CreateSession(".", "右键归档测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	app.SetTasksExpanded(true)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if err := tt.RightClick("右键归档测试"); err != nil {
		t.Fatalf("right click failed: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("归档任务") {
		t.Fatalf("context menu missing '归档任务', texts: %v", tt.Texts())
	}

	if err := tt.Click("归档任务"); err != nil {
		t.Fatalf("click '归档任务' failed: %v", err)
	}
	tt.Frame()

	// 确认直接被归档，而不是进入二次确认态
	app.mu.Lock()
	confirmID := app.ArchiveConfirmID
	app.mu.Unlock()
	if confirmID != "" {
		t.Fatalf("context menu archive should NOT set ArchiveConfirmID, got %q", confirmID)
	}

	loaded, err := store.LoadSession(s1.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if !loaded.Archived {
		t.Fatalf("expected session to be archived, got archived=%v", loaded.Archived)
	}
}

// TestAssistantWorkingStatusAndNoCompletedHeader 验证进行中展示「工作中 X 秒」，完成后折叠为「已工作」且无「已完成本轮工作」
func TestAssistantWorkingStatusAndNoCompletedHeader(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false

	// 场景 1：流式运行中，尚未产出正文（图三场景：刚发起或正在思考）
	runningMsg := &ChatMessageItem{
		ID:            101,
		Role:          types.RoleAssistant,
		Done:          false,
		TurnStartedAt: time.Now().Add(-9 * time.Second),
	}
	appendReasoning(runningMsg, "正在分析 Astro 主题的配置")
	rebuildDerived(runningMsg)

	app.Messages = []*ChatMessageItem{
		{ID: 100, Role: types.RoleUser, Text: "你查下为什么这个主题锁定了astro版本", Done: true},
		runningMsg,
	}
	markSessionRunning(app, nil)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")

	// 必须无「已完成本轮工作」
	if strings.Contains(joined, "已完成本轮工作") {
		t.Fatalf("'已完成本轮工作' should not appear in running turn: %q", joined)
	}
	// 思考块可见（图四）
	if !strings.Contains(joined, "思考") {
		t.Fatalf("reasoning block should be visible: %q", joined)
	}
	// 底部工作状态行可见（图三/图四：工作中 9 秒）
	if !strings.Contains(joined, "工作中 9 秒") && !strings.Contains(joined, "工作中") {
		t.Fatalf("working status row missing: %q", joined)
	}

	// 场景 2：回答完成（图二场景）
	runningMsg.Done = true
	appendText(runningMsg, "一句话结论：该主题依赖特定的 Astro API。")
	rebuildDerived(runningMsg)

	tt.Frame()
	joinedDone := strings.Join(tt.Texts(), "\n")

	// 完成后绝不出现「已完成本轮工作」
	if strings.Contains(joinedDone, "已完成本轮工作") {
		t.Fatalf("'已完成本轮工作' should be removed when done: %q", joinedDone)
	}
	// 工作中状态行应该已退场
	if strings.Contains(joinedDone, "工作中") {
		t.Fatalf("'工作中' row should disappear when done: %q", joinedDone)
	}
	// 思考过程自动收折为「已工作」
	if !strings.Contains(joinedDone, "已工作") {
		t.Fatalf("process should collapse into '已工作', texts: %q", joinedDone)
	}
	// 正文回答常驻展示
	if !strings.Contains(joinedDone, "一句话结论") {
		t.Fatalf("final answer should be visible: %q", joinedDone)
	}
}

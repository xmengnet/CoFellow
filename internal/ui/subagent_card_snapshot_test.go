package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
)

// TestExportSubagentCardSnapshot 导出子代理卡与侧栏视图的实拍图，
// 供人工确认展示效果（运行态 / 完成态各一张）。
func TestExportSubagentCardSnapshot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarOpen = true
	app.SidebarWidth = SidebarDefaultWidth

	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "重构一下工具卡展示", Done: true},
		{
			ID:   2,
			Role: types.RoleAssistant,
			Text: "我先派两个子代理并行摸清现状。",
			Done: true,
			Tools: []*ToolDisplayItem{
				{
					ToolCallID: "call_explore",
					ToolName:   "Agent",
					Input:      `{"description":"扫描工具卡渲染路径","subagent_type":"explore","prompt":"找出 conversation.go 里 toolCard 的分支与专属卡片注册点，报告文件与行号。"}`,
					State:      types.ToolStateRunning,
				},
				{
					ToolCallID: "call_bg",
					ToolName:   "Agent",
					Input:      `{"description":"后台跑测试","subagent_type":"general-purpose","run_in_background":true,"prompt":"go test ./internal/ui/ 并汇总失败项。"}`,
					State:      types.ToolStateCompleted,
					Output:     "Subagent [agent_bg] (general-purpose) launched in background.\nUse TaskOutput with agent_id \"agent_bg\" to read progress, or SendMessage to interact.",
				},
				{
					ToolCallID: "call_done",
					ToolName:   "Agent",
					Input:      `{"description":"核对权限继承","subagent_type":"code-search","prompt":"确认子代理是否继承权限判定。"}`,
					State:      types.ToolStateCompleted,
					Output:     "=== Subagent [agent_3f] Report ===\n子代理在 childOptions 里继承父级 Permission 与 Broker；explore 只放行 read/diff。",
					Expanded:   true,
				},
			},
		},
	}

	// 运行中：有步数与最近工具。
	app.ApplySubagentEvent(subagent.SubagentEvent{
		Kind:         subagent.EventToolStart,
		AgentID:      "agent_1a",
		ParentCallID: "call_explore",
		Subagent:     subagent.TypeExplore,
		Description:  "扫描工具卡渲染路径",
		Step:         2,
		Tool:         "read",
		Input:        `{"file_path":"internal/ui/tool_cards.go"}`,
	})
	// 后台：父卡已完成但子代理仍在跑。
	app.ApplySubagentEvent(subagent.SubagentEvent{
		Kind:         subagent.EventToolStart,
		AgentID:      "agent_bg",
		ParentCallID: "call_bg",
		Subagent:     subagent.TypeGeneralPurpose,
		Description:  "后台跑测试",
		Step:         4,
		Tool:         "bash",
		Input:        `{"command":"go test ./internal/ui/ ..."}`,
	})
	app.ApplySubagentEvent(subagent.SubagentEvent{
		Kind:         subagent.EventFinished,
		AgentID:      "agent_3f",
		ParentCallID: "call_done",
		Subagent:     subagent.TypeCodeSearch,
		Description:  "核对权限继承",
		Status:       subagent.StatusCompleted,
	})

	tt := ui.NewTester(app.View, 1180, 820)
	tt.Frame()

	path := filepath.Join(os.TempDir(), "cofellow_subagent_cards.png")
	savePNG(t, path, tt.Image())
	t.Logf("✨ subagent cards snapshot: %s", path)

	if !tt.HasText("扫描工具卡渲染路径") {
		t.Fatalf("card should show the task description; texts=%v", tt.Texts())
	}
	if !tt.HasText("Running") {
		t.Fatalf("running subagent card should show Running badge")
	}
	if !tt.HasText("Success") {
		t.Fatalf("finished subagent card should show Success badge")
	}

	// 侧栏视图。
	app.mu.Lock()
	tool := app.Messages[1].Tools[2]
	app.mu.Unlock()
	app.OpenSubagentTab(tool)
	app.SidePaneOpen = true
	app.SidePaneWidth = 460
	tt.Frame()

	panePath := filepath.Join(os.TempDir(), "cofellow_subagent_side_pane.png")
	savePNG(t, panePath, tt.Image())
	t.Logf("✨ subagent side pane snapshot: %s", panePath)

	// 设置页与弹窗视图
	app.OpenSettings(SettingsSectionSubagents)
	tt.Frame()
	settingsPath := filepath.Join(os.TempDir(), "cofellow_subagent_settings.png")
	savePNG(t, settingsPath, tt.Image())
	t.Logf("✨ subagent settings snapshot: %s", settingsPath)

	// 模型覆盖弹窗
	subagentModelModalOpen = true
	subagentModelTargetType = "general-purpose"
	subagentModelTargetName = "general-purpose"
	tt.Frame()
	modelModalPath := filepath.Join(os.TempDir(), "cofellow_subagent_model_modal.png")
	savePNG(t, modelModalPath, tt.Image())
	t.Logf("✨ subagent model modal snapshot: %s", modelModalPath)
	subagentModelModalOpen = false

	// 提示词弹窗
	subagentViewPromptOpen = true
	subagentViewPromptTitle = "code-search"
	subagentViewPromptBody = "You are a code search subagent. Locate the target symbols, definitions, and references, and report exact file paths and line numbers."
	tt.Frame()
	promptModalPath := filepath.Join(os.TempDir(), "cofellow_subagent_prompt_modal.png")
	savePNG(t, promptModalPath, tt.Image())
	t.Logf("✨ subagent prompt modal snapshot: %s", promptModalPath)
	subagentViewPromptOpen = false
}

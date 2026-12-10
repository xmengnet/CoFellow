package subagent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

func TestManagerInjectsWorkspaceAgentsMd(t *testing.T) {
	tempWs := t.TempDir()
	agentsMdPath := filepath.Join(tempWs, "AGENTS.md")
	if err := os.WriteFile(agentsMdPath, []byte("- 本项目必须使用中文日志"), 0644); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	mock := &mockModelClient{
		chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			return &loop.ModelStepResponse{Text: "done"}, nil
		},
	}
	mgr := NewManager(tools.NewRegistry(), mock)
	mgr.SetWorkspacePath(tempWs)
	mgr.SetUserInstructions("- 用户全局指令")

	spec := SubagentSpec{
		Type:         "test-inject",
		Description:  "测试注入",
		SystemPrompt: "基础提示词",
		Enabled:      true,
	}
	mgr.RegisterSpec(spec)

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "test",
		Prompt:       "hi",
		SubagentType: "test-inject",
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	sysText := inst.History[0].Content.Text
	if !strings.Contains(sysText, "基础提示词") {
		t.Errorf("expected base prompt: %q", sysText)
	}
	if !strings.Contains(sysText, "本项目必须使用中文日志") {
		t.Errorf("expected workspace AGENTS.md instructions: %q", sysText)
	}
	if !strings.Contains(sysText, "用户全局指令") {
		t.Errorf("expected user instructions: %q", sysText)
	}
}

func TestManagerSpawnRejectsUnknownAndDisabledType(t *testing.T) {
	mock := &mockModelClient{
		chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			return &loop.ModelStepResponse{Text: "done"}, nil
		},
	}
	mgr := NewManager(tools.NewRegistry(), mock)

	// 未知类型明确报错
	_, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "test",
		Prompt:       "hi",
		SubagentType: "non-existent-type",
	})
	if err == nil || !strings.Contains(err.Error(), "unknown subagent type") {
		t.Fatalf("expected unknown subagent type error, got: %v", err)
	}

	// 停用类型明确报错
	spec := SubagentSpec{
		Type:        "disabled-agent",
		Description: "已停用代理",
		Enabled:     false,
	}
	mgr.RegisterSpec(spec)

	_, err = mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "test",
		Prompt:       "hi",
		SubagentType: "disabled-agent",
	})
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled error, got: %v", err)
	}
}

// TestManagerSpawnUsesCallerWorkspace: 子代理的工作目录跟随发起它的那一轮，
// 而不是管理器最近一次 SetWorkspacePath 的全局绑定。
//
// 并发项目时全局绑定可能是另一个会话的工作区：用它会让子代理读到别的
// 项目的 AGENTS.md、把相对路径写到别的目录。
func TestManagerSpawnUsesCallerWorkspace(t *testing.T) {
	globalWs := t.TempDir()
	turnWs := t.TempDir()
	if err := os.WriteFile(filepath.Join(globalWs, "AGENTS.md"), []byte("AGENTS-GLOBAL-OTHER-PROJECT"), 0644); err != nil {
		t.Fatalf("write global AGENTS.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(turnWs, "AGENTS.md"), []byte("AGENTS-THIS-TURN"), 0644); err != nil {
		t.Fatalf("write turn AGENTS.md: %v", err)
	}

	mock := &mockModelClient{
		chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			return &loop.ModelStepResponse{Text: "done"}, nil
		},
	}
	mgr := NewManager(tools.NewRegistry(), mock)
	mgr.SetWorkspacePath(globalWs)
	mgr.RegisterSpec(SubagentSpec{
		Type:         "test-caller-ws",
		Description:  "跟随父轮工作区",
		SystemPrompt: "基础提示词",
		Enabled:      true,
	})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:   "test",
		Prompt:        "hi",
		SubagentType:  "test-caller-ws",
		WorkspacePath: turnWs,
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sysText := inst.History[0].Content.Text
	if !strings.Contains(sysText, "AGENTS-THIS-TURN") {
		t.Errorf("subagent should read the caller's AGENTS.md: %q", sysText)
	}
	if strings.Contains(sysText, "AGENTS-GLOBAL-OTHER-PROJECT") {
		t.Errorf("subagent leaked the manager's global workspace AGENTS.md: %q", sysText)
	}
}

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

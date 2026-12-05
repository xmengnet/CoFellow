package subagent

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

func TestManagerComposeSystemPromptIncludesUserInstructions(t *testing.T) {
	m := NewManager(nil, nil)

	if got := m.composeSystemPrompt("base"); got != "base" {
		t.Fatalf("without user instructions composeSystemPrompt = %q, want base", got)
	}

	m.SetUserInstructions("  - 始终使用中文回复  ")
	got := m.composeSystemPrompt("base")
	if !strings.HasPrefix(got, "base\n\n## User Instructions\n\n") {
		t.Fatalf("user instructions must be appended after the base prompt: %q", got)
	}
	if !strings.Contains(got, "始终使用中文回复") {
		t.Fatalf("trimmed instructions missing: %q", got)
	}

	// 清空后必须回到纯基础提示词，不能让旧指令残留。
	m.SetUserInstructions("   ")
	if got := m.composeSystemPrompt("base"); got != "base" {
		t.Fatalf("cleared instructions must not remain: %q", got)
	}
}

func TestSpawnInjectsUserInstructionsIntoHistory(t *testing.T) {
	mock := &mockModelClient{
		chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			return &loop.ModelStepResponse{Text: "done"}, nil
		},
	}
	mgr := NewManager(tools.NewRegistry(), mock)
	mgr.SetUserInstructions("- 回答前先给结论")

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description: "test",
		Prompt:      "hi",
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if len(inst.History) == 0 || inst.History[0].Role != types.RoleSystem {
		t.Fatalf("expected system message in subagent history: %+v", inst.History)
	}
	if !strings.Contains(inst.History[0].Content.Text, "回答前先给结论") {
		t.Fatalf("subagent system message missing user instructions: %q", inst.History[0].Content.Text)
	}
}

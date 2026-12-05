package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/hooks"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

type hookTestTool struct {
	name string
}

func (t *hookTestTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: t.name, ReadOnly: true, ConcurrentSafe: true}
}

func (t *hookTestTool) Execute(_ context.Context, input json.RawMessage) (string, error) {
	return "tool-ok:" + string(input), nil
}

type hookCaptureModel struct {
	calls    int
	toolName string
	requests [][]types.ModelMessage
}

func (m *hookCaptureModel) Chat(_ context.Context, messages []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	m.calls++
	copied := append([]types.ModelMessage(nil), messages...)
	m.requests = append(m.requests, copied)
	if m.toolName != "" && m.calls == 1 {
		return &ModelStepResponse{
			ToolCalls: []types.ModelToolCall{
				{ID: "call_1", Name: m.toolName, Input: json.RawMessage(`{"k":"v"}`)},
			},
		}, nil
	}
	return &ModelStepResponse{Text: "done"}, nil
}

func TestLifecycleHooks_SessionStartUserPromptStopAndToolContext(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	logPath := filepath.Join(dir, "hooks.jsonl")

	cfg := &hooks.HooksConfig{
		Hooks: map[string][]hooks.HookDefinition{
			hooks.EventSessionStart: {
				{
					ID:         "ss",
					Event:      hooks.EventSessionStart,
					Matcher:    "*",
					Command:    fmt.Sprintf(`cat >> %q; printf '\n' >> %q; echo '{"additionalContext":"session-bootstrapped"}'`, logPath, logPath),
					TimeoutSec: 5,
				},
			},
			hooks.EventUserPromptSubmit: {
				{
					ID:         "ups",
					Event:      hooks.EventUserPromptSubmit,
					Matcher:    "*",
					Command:    fmt.Sprintf(`cat >> %q; printf '\n' >> %q; echo '{"additionalContext":"prompt-checked"}'`, logPath, logPath),
					TimeoutSec: 5,
				},
			},
			hooks.EventPreToolUse: {
				{
					ID:         "pre",
					Event:      hooks.EventPreToolUse,
					Matcher:    "demo_tool",
					Command:    fmt.Sprintf(`cat >> %q; printf '\n' >> %q; echo '{"decision":"continue"}'`, logPath, logPath),
					TimeoutSec: 5,
				},
			},
			hooks.EventPostToolUse: {
				{
					ID:         "post",
					Event:      hooks.EventPostToolUse,
					Matcher:    "demo_tool",
					Command:    fmt.Sprintf(`cat >> %q; printf '\n' >> %q; echo '{"additionalContext":"post-note"}'`, logPath, logPath),
					TimeoutSec: 5,
				},
			},
			hooks.EventStop: {
				{
					ID:         "stop",
					Event:      hooks.EventStop,
					Matcher:    "*",
					Command:    fmt.Sprintf(`cat >> %q; printf '\n' >> %q`, logPath, logPath),
					TimeoutSec: 5,
				},
			},
		},
	}

	reg := tools.NewRegistry()
	if err := reg.Register(&hookTestTool{name: "demo_tool"}); err != nil {
		t.Fatalf("register tool: %v", err)
	}
	model := &hookCaptureModel{toolName: "demo_tool"}
	tl := NewTurnLoop(reg, model, TurnLoopOptions{
		MaxSteps:      5,
		WorkspacePath: ws,
		Hooks:         hooks.NewRunner(cfg),
	})

	ctx := tools.ContextWithSession(context.Background(), "sess_hook_1")
	history, err := tl.ExecuteTurn(ctx, "first prompt", nil)
	if err != nil {
		t.Fatalf("first ExecuteTurn failed: %v", err)
	}

	// 验证 SessionStart + UserPromptSubmit 注入的上下文到达了模型第一轮请求
	if len(model.requests) == 0 {
		t.Fatal("expected model requests recorded")
	}
	joinedFirst := ""
	for _, msg := range model.requests[0] {
		joinedFirst += msg.Content.PlainText() + "\n"
	}
	if !strings.Contains(joinedFirst, "session-bootstrapped") || !strings.Contains(joinedFirst, "prompt-checked") {
		t.Fatalf("expected hook additionalContext in model input, got: %q", joinedFirst)
	}

	// 验证第二轮不再触发 SessionStart
	model.toolName = ""
	if _, err := tl.ExecuteTurn(ctx, "second prompt", history); err != nil {
		t.Fatalf("second ExecuteTurn failed: %v", err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read hook log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	counts := map[string]int{}
	for _, line := range lines {
		var p hooks.HookPayload
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			t.Fatalf("unmarshal logged payload %q: %v", line, err)
		}
		if p.SessionID != "sess_hook_1" {
			t.Errorf("event %s missing SessionID: got %q", p.Event, p.SessionID)
		}
		if p.CWD != ws {
			t.Errorf("event %s CWD = %q, want %q", p.Event, p.CWD, ws)
		}
		if p.Event == hooks.EventUserPromptSubmit && p.Prompt == "" {
			t.Errorf("UserPromptSubmit should carry Prompt")
		}
		if p.Event == hooks.EventStop && p.StopReason != "completed" {
			t.Errorf("Stop StopReason = %q, want completed", p.StopReason)
		}
		counts[p.Event]++
	}

	if counts[hooks.EventSessionStart] != 1 {
		t.Errorf("SessionStart count = %d, want 1", counts[hooks.EventSessionStart])
	}
	if counts[hooks.EventUserPromptSubmit] != 2 {
		t.Errorf("UserPromptSubmit count = %d, want 2", counts[hooks.EventUserPromptSubmit])
	}
	if counts[hooks.EventPreToolUse] != 1 {
		t.Errorf("PreToolUse count = %d, want 1", counts[hooks.EventPreToolUse])
	}
	if counts[hooks.EventPostToolUse] != 1 {
		t.Errorf("PostToolUse count = %d, want 1", counts[hooks.EventPostToolUse])
	}
	if counts[hooks.EventStop] != 2 {
		t.Errorf("Stop count = %d, want 2", counts[hooks.EventStop])
	}
}

func TestUserPromptSubmitHookDenyBlocksTurn(t *testing.T) {
	cfg := &hooks.HooksConfig{
		Hooks: map[string][]hooks.HookDefinition{
			hooks.EventUserPromptSubmit: {
				{
					ID:         "block-secret",
					Event:      hooks.EventUserPromptSubmit,
					Matcher:    "*",
					Command:    `echo '{"decision":"deny","reason":"contains secret token"}'`,
					TimeoutSec: 5,
				},
			},
		},
	}

	model := &hookCaptureModel{}
	tl := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{
		MaxSteps:      3,
		WorkspacePath: t.TempDir(),
		Hooks:         hooks.NewRunner(cfg),
	})

	_, err := tl.ExecuteTurn(context.Background(), "secret", nil)
	if err == nil || !strings.Contains(err.Error(), "contains secret token") {
		t.Fatalf("expected UserPromptSubmit deny error, got: %v", err)
	}
	if model.calls != 0 {
		t.Fatalf("model should not be called when UserPromptSubmit denies, calls=%d", model.calls)
	}
}

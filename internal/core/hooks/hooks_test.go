package hooks

import (
	"context"
	"path/filepath"
	"testing"
)

func TestHooksSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "hooks.json")

	cfg := &HooksConfig{
		Hooks: map[string][]HookDefinition{
			EventPreToolUse: {
				{
					ID:         "hook-1",
					Event:      EventPreToolUse,
					Matcher:    "bash|write",
					Command:    "echo '{\"decision\":\"allow\"}'",
					TimeoutSec: 5,
				},
			},
		},
	}

	if err := SaveHooks(cfg, p); err != nil {
		t.Fatalf("save hooks failed: %v", err)
	}

	loaded, err := LoadHooks(p)
	if err != nil {
		t.Fatalf("load hooks failed: %v", err)
	}

	list := loaded.Hooks[EventPreToolUse]
	if len(list) != 1 || list[0].Matcher != "bash|write" {
		t.Fatalf("unexpected loaded hooks: %+v", loaded)
	}
}

func TestMatchesTool(t *testing.T) {
	if !matchesTool("bash", "bash|write") {
		t.Errorf("expected bash to match bash|write")
	}
	if !matchesTool("write", "bash|write") {
		t.Errorf("expected write to match bash|write")
	}
	if matchesTool("read", "bash|write") {
		t.Errorf("expected read not to match bash|write")
	}
	if !matchesTool("any_tool", "*") {
		t.Errorf("expected * to match any_tool")
	}
}

func TestRunnerPreToolUseDeny(t *testing.T) {
	cfg := &HooksConfig{
		Hooks: map[string][]HookDefinition{
			EventPreToolUse: {
				{
					ID:         "guard",
					Event:      EventPreToolUse,
					Matcher:    "bash",
					Command:    `echo '{"decision":"deny","reason":"blocked by safety hook"}'`,
					TimeoutSec: 5,
				},
			},
		},
	}

	runner := NewRunner(cfg)
	ctx := context.Background()

	// 1. 匹配到 bash: 应该拦截并返回 deny
	dec, err := runner.Run(ctx, EventPreToolUse, HookPayload{
		ToolName:  "bash",
		ToolInput: `{"command":"rm -rf /"}`,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dec == nil || dec.Decision != "deny" || dec.Reason != "blocked by safety hook" {
		t.Fatalf("expected deny decision, got %+v", dec)
	}

	// 2. 未匹配到的 read: 应该跳过 (dec == nil)
	dec, err = runner.Run(ctx, EventPreToolUse, HookPayload{
		ToolName:  "read",
		ToolInput: `{"path":"main.go"}`,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dec != nil {
		t.Fatalf("expected nil decision for unmatched tool, got %+v", dec)
	}
}

package agent

// 覆盖层是「伙伴 / 委派任务」在会话级改装配的唯一入口；台前 runner 与
// 后台（定时/闲时）runner 共用这段，避免同一条会话因触发方式不同换人格。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/tools"
)

type stubBuddyTool struct{ name string }

func (t *stubBuddyTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: t.name, Parameters: map[string]any{"type": "object"}}
}

func (t *stubBuddyTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "ok", nil
}

func TestApplySessionOverlayOverride(t *testing.T) {
	opts := loop.TurnLoopOptions{SystemPrompt: "base", SkillsPrompt: "base-skills"}
	reg := tools.NewRegistry()
	out := applySessionOverlay(SessionOverlay{
		SystemPromptOverride: "buddy soul",
		SkillsPromptOverride: "buddy-skills",
		Tools:                []tools.Tool{&stubBuddyTool{name: "SendToSession"}},
	}, &opts, reg)

	if opts.SystemPrompt != "buddy soul" {
		t.Fatalf("system prompt should be replaced, got %q", opts.SystemPrompt)
	}
	if opts.SkillsPrompt != "buddy-skills" {
		t.Fatalf("skills prompt should be replaced, got %q", opts.SkillsPrompt)
	}
	if _, ok := out.Get("SendToSession"); !ok {
		t.Fatal("overlay tool should be registered")
	}
	if _, ok := reg.Get("SendToSession"); ok {
		t.Fatal("base registry must not be mutated")
	}
}

func TestApplySessionOverlayExtra(t *testing.T) {
	opts := loop.TurnLoopOptions{SystemPrompt: "base"}
	applySessionOverlay(SessionOverlay{SystemPromptExtra: "report back"}, &opts, nil)
	if !strings.Contains(opts.SystemPrompt, "base") || !strings.Contains(opts.SystemPrompt, "report back") {
		t.Fatalf("extra should be appended, got %q", opts.SystemPrompt)
	}

	empty := loop.TurnLoopOptions{}
	applySessionOverlay(SessionOverlay{SystemPromptExtra: "only extra"}, &empty, nil)
	if empty.SystemPrompt != "only extra" {
		t.Fatalf("extra should become the whole prompt when base is empty, got %q", empty.SystemPrompt)
	}
}

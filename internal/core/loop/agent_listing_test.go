package loop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/hooks"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// TestAgentListingIsPerRequestOnly: 子代理类型清单像原版一样作为本轮 ambient
// 上下文进入请求，但不写入 transcript。
func TestAgentListingIsPerRequestOnly(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{
		AgentListing: func() string { return "Available agent types: probe-agent" },
	})
	if _, err := l.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	if len(model.seen) == 0 {
		t.Fatal("model saw no request")
	}
	seen := false
	for _, msg := range model.seen[0] {
		if strings.Contains(msg.Content.PlainText(), "probe-agent") {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("agent listing missing from the request: %+v", model.seen[0])
	}
	for _, msg := range l.TurnAddedMessages() {
		if strings.Contains(msg.Content.PlainText(), "probe-agent") {
			t.Fatal("agent listing must not be recorded as transcript history")
		}
	}
}

// TestAgentListingDoesNotDuplicateUserMessage: 宿主已经把本轮用户消息放进
// history（seat 的正常路径）时，ambient listing 必须排在幂等追加之后，
// 否则 needAppend 会失配，同一份用户内容在请求里出现两遍（图片双倍计费）。
func TestAgentListingDoesNotDuplicateUserMessage(t *testing.T) {
	model := &recordingModel{steps: []*ModelStepResponse{{Text: "done"}}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{
		AgentListing: func() string { return "Available agent types: probe-agent" },
	})
	history := []types.ModelMessage{{
		Role:    types.RoleUser,
		Content: types.NewTextContent("hi"),
	}}
	if _, err := l.ExecuteTurnWithContent(context.Background(), types.NewTextContent("hi"), history); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	count := 0
	for _, msg := range model.seen[0] {
		if msg.Role == types.RoleUser && !msg.Synthetic && msg.Content.PlainText() == "hi" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("user message appears %d times in the request, want 1: %+v", count, model.seen[0])
	}
}

// TestAgentListingKeepsSessionStartHook: ambient listing 不能先于 pre-turn
// hooks 注入。原版 agent_listing 是用户消息之后的 attachment；这里若插在
// isFirstSessionTurn 之前，首轮判定会把 listing 当成历史，SessionStart 静默失效。
func TestAgentListingKeepsSessionStartHook(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "hooks.jsonl")
	cfg := &hooks.HooksConfig{Hooks: map[string][]hooks.HookDefinition{
		hooks.EventSessionStart: {{
			ID:         "ss",
			Event:      hooks.EventSessionStart,
			Matcher:    "*",
			Command:    fmt.Sprintf(`echo fired >> %q`, logPath),
			TimeoutSec: 5,
		}},
	}}
	l := NewTurnLoop(tools.NewRegistry(), &hookCaptureModel{}, TurnLoopOptions{
		MaxSteps:      2,
		WorkspacePath: dir,
		Hooks:         hooks.NewRunner(cfg),
		AgentListing:  func() string { return "Available agent types: probe-agent" },
	})
	ctx := tools.ContextWithSession(context.Background(), "sess_agent_listing")
	if _, err := l.ExecuteTurn(ctx, "first prompt", nil); err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		t.Fatalf("SessionStart hook did not fire with AgentListing configured (err=%v, log=%q)", err, string(data))
	}
}

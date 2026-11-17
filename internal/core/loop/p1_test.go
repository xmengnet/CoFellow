package loop

import (
	"context"
	"testing"
	"time"

	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
)

type captureClient struct {
	seen []types.ModelMessage
	step *ModelStepResponse
}

func (c *captureClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*ModelStepResponse, error) {
	c.seen = append([]types.ModelMessage(nil), messages...)
	if c.step != nil {
		return c.step, nil
	}
	return &ModelStepResponse{Text: "ok"}, nil
}

// TestExecuteTurnWithContentAndUsage 确认内容块会原样进入历史，usage 会累计。
func TestExecuteTurnWithContentAndUsage(t *testing.T) {
	client := &captureClient{step: &ModelStepResponse{
		Text: "done",
		Usage: &types.TokenUsage{
			PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15,
		},
	}}
	tl := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{SystemPrompt: "sys"})

	content := types.ModelMessageContent{IsText: false, Blocks: []types.ContentBlock{
		{Type: types.BlockText, Text: "look"},
		{Type: types.BlockImage, MediaType: "image/png", DataURL: "data:image/png;base64,AAAA"},
	}}
	history, err := tl.ExecuteTurnWithContent(context.Background(), content, nil)
	if err != nil {
		t.Fatalf("execute turn: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("expected system+user+assistant, got %d", len(history))
	}
	if history[1].Role != types.RoleUser || !types.EqualContent(history[1].Content, content) {
		t.Fatalf("user content was not preserved: %+v", history[1].Content)
	}
	usage := tl.LastTurnUsage()
	if usage.PromptTokens != 10 || usage.CompletionTokens != 5 || usage.TotalTokens != 15 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
	if tl.LastPromptTokens() != 10 {
		t.Fatalf("unexpected prompt tokens: %d", tl.LastPromptTokens())
	}
}

// TestContextBreakdown 确认分类占用覆盖消息/系统提示词/工具，并补齐 Other。
func TestContextBreakdown(t *testing.T) {
	client := &captureClient{step: &ModelStepResponse{
		Text:  "done",
		Usage: &types.TokenUsage{PromptTokens: 10000, CompletionTokens: 10, TotalTokens: 10010},
	}}
	tl := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{SystemPrompt: "system instructions", SkillsPrompt: "- skill: do things"})
	if _, err := tl.ExecuteTurn(context.Background(), "hello", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}
	b := tl.LastContextBreakdown()
	if b.Total != 10000 {
		t.Fatalf("total = %d, want 10000", b.Total)
	}
	if b.Messages == 0 || b.SystemPrompt == 0 || b.Skills == 0 {
		t.Fatalf("expected message/system/skill buckets, got %+v", b)
	}
	if b.Other == 0 || b.Sum() != b.Total {
		t.Fatalf("other bucket should absorb the delta: %+v", b)
	}
}

// TestExecuteTurnContentIdempotent 确认同一内容不会被重复追加。
func TestExecuteTurnContentIdempotent(t *testing.T) {
	client := &captureClient{}
	tl := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{})
	content := types.NewTextContent("hello")
	history := []types.ModelMessage{{Role: types.RoleUser, Content: content}}
	if _, err := tl.ExecuteTurnWithContent(context.Background(), content, history); err != nil {
		t.Fatalf("execute turn: %v", err)
	}
	// 模型调用时 history 里只应有一条 user 消息。
	var users int
	for _, m := range client.seen {
		if m.Role == types.RoleUser {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("expected 1 user message, got %d", users)
	}
}

type blockingClient struct {
	entered chan struct{}
	release chan struct{}
}

func (b *blockingClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*ModelStepResponse, error) {
	close(b.entered)
	<-b.release
	return &ModelStepResponse{Text: "done"}, nil
}

// TestSetModelDoesNotBlockDuringTurn 确认流式期间切换模型不会卡住调用方。
func TestSetModelDoesNotBlockDuringTurn(t *testing.T) {
	blocking := &blockingClient{entered: make(chan struct{}), release: make(chan struct{})}
	tl := NewTurnLoop(tools.NewRegistry(), blocking, TurnLoopOptions{})

	turnDone := make(chan struct{})
	go func() {
		defer close(turnDone)
		_, _ = tl.ExecuteTurn(context.Background(), "hi", nil)
	}()

	select {
	case <-blocking.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("turn did not reach model call")
	}

	setDone := make(chan struct{})
	go func() {
		tl.SetModel(&captureClient{})
		close(setDone)
	}()
	select {
	case <-setDone:
	case <-time.After(time.Second):
		t.Fatal("SetModel blocked while a turn was streaming")
	}

	close(blocking.release)
	select {
	case <-turnDone:
	case <-time.After(2 * time.Second):
		t.Fatal("turn did not finish")
	}
}

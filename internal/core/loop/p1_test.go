package loop

import (
	"context"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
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
	// 动态上下文（日期等）以 synthetic 公告追加，先滤掉再按原结构断言。
	history = nonSyntheticMessages(history)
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

// TestContextBreakdown 确认分类占用覆盖消息/系统提示词/工具/上下文注入，
// 且不再有残差类「其他」：供应商真实 prompt tokens 与字符估算之差按比例
// 收敛到各来源（对齐原版 ZCode 的分段条口径）。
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
	if b.Other != 0 || b.Sum() != b.Total {
		t.Fatalf("no residual bucket, percentages must converge to total: %+v", b)
	}
	// 项目指令 / 技能清单 / 日期都是合成注记，归「上下文注入」。
	if b.MetaUserContext == 0 {
		t.Fatalf("ambient notes should land in meta user context: %+v", b)
	}
}

// TestContextBreakdownNormalizesOvershoot 钉住真实故障：
// 历史字符估算可能大于供应商真实 prompt tokens，旧实现会留下
// messages > total；归一后必须满足 Sum==Total 且 Messages 不越界。
func TestContextBreakdownNormalizesOvershoot(t *testing.T) {
	capture := &captureClient{step: &ModelStepResponse{
		Text:  "done",
		Usage: &types.TokenUsage{PromptTokens: 1000, CompletionTokens: 10, TotalTokens: 1010},
	}}
	tl := NewTurnLoop(tools.NewRegistry(), capture, TurnLoopOptions{})
	long := strings.Repeat("历史内容约占 4000 token ", 800)
	history := []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{Role: types.RoleUser, Content: types.NewTextContent(long)},
	}
	if _, err := tl.ExecuteTurnWithContent(context.Background(), types.NewTextContent("下一问"), history); err != nil {
		t.Fatalf("execute turn: %v", err)
	}
	b := tl.LastContextBreakdown()
	if b.Total != 1000 {
		t.Fatalf("total = %d, want real prompt 1000", b.Total)
	}
	if b.Sum() != b.Total {
		t.Fatalf("sum = %d, want total %d: %+v", b.Sum(), b.Total, b)
	}
	if b.Messages > b.Total {
		t.Fatalf("messages must not exceed total: %+v", b)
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
	// 模型调用时 history 里只应有一条真实用户消息；日期等 synthetic 公告不算。
	var users int
	for _, m := range client.seen {
		if m.Role == types.RoleUser && !m.Synthetic {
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

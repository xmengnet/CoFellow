package loop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// overflowThenOKClient 第一次返回超窗错误，压缩后第二次返回正常回复。
type overflowThenOKClient struct {
	mu       sync.Mutex
	calls    int
	overflow bool
}

func (c *overflowThenOKClient) Chat(_ context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.calls == 1 && c.overflow {
		return nil, errors.New("context_length_exceeded: prompt is too long")
	}
	return &ModelStepResponse{Text: "recovered"}, nil
}

type fixedSummarizer struct {
	mu    sync.Mutex
	calls int
	out   string
	err   error
	// got 记录最近一次摘要输入；lastInstructions 记录透传的自定义指令。
	got              []types.ModelMessage
	lastInstructions string
}

func (s *fixedSummarizer) Summarize(_ context.Context, messages []types.ModelMessage, instructions string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.got = messages
	s.lastInstructions = instructions
	return s.out, s.err
}

func historyOfRounds(rounds int) []types.ModelMessage {
	out := []types.ModelMessage{{ID: "sys", Role: types.RoleSystem, Content: types.NewTextContent("sys")}}
	for i := 0; i < rounds; i++ {
		out = append(out,
			types.ModelMessage{ID: fmt.Sprintf("u%d", i), Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("x", 200))},
			types.ModelMessage{ID: fmt.Sprintf("a%d", i), Role: types.RoleAssistant, Content: types.NewTextContent("ok")},
		)
	}
	return out
}

// TestReactiveCompactRetriesCurrentStep：超窗后压缩一次，并重放当前 step 成功。
func TestReactiveCompactRetriesCurrentStep(t *testing.T) {
	client := &overflowThenOKClient{overflow: true}
	sum := &fixedSummarizer{out: "<summary>summary</summary>"}
	loop := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:   5,
		BudgetOpts: corecontext.BudgetOptions{MaxTokens: 100, KeepRecentGroups: 1},
		Summarizer: sum,
	})

	// 造一段「模型认为超窗」的历史：内容足够大，压缩后必须真的变小。
	history, err := loop.ExecuteTurn(context.Background(), "continue", historyOfRounds(12))
	if err != nil {
		t.Fatalf("reactive compact should recover, got %v", err)
	}
	// 预压缩一次 + reactive 一次；两次都基于不同的历史，属于预期行为。
	if sum.calls != 2 {
		t.Fatalf("expected pre-compact + reactive summarizations, got %d", sum.calls)
	}
	if client.calls != 2 {
		t.Fatalf("model should be retried exactly once, got %d calls", client.calls)
	}
	if len(loop.TurnAddedMessages()) == 0 {
		t.Fatalf("recovered turn should record its new assistant message")
	}
	if len(history) < 2 || !strings.Contains(history[0].Content.Text, "sys") {
		t.Fatalf("compacted history must keep system prefix: %+v", history)
	}
}

// TestReactiveCompactFallsBackWithoutSummarizer：没有摘要器时用本地裁剪恢复。
func TestReactiveCompactFallsBackWithoutSummarizer(t *testing.T) {
	client := &overflowThenOKClient{overflow: true}
	loop := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:   5,
		BudgetOpts: corecontext.BudgetOptions{MaxTokens: 100},
	})
	history, err := loop.ExecuteTurn(context.Background(), "continue", historyOfRounds(12))
	if err != nil {
		t.Fatalf("local fallback should recover, got %v", err)
	}
	if client.calls != 2 {
		t.Fatalf("expected retry once, got %d", client.calls)
	}
	if len(history) > 8 {
		t.Fatalf("local fallback did not trim history: %d", len(history))
	}
}

// TestReactiveCompactOnlyOncePerStep：压缩后仍超窗，不得无限重试。
func TestReactiveCompactOnlyOncePerStep(t *testing.T) {
	client := &alwaysOverflowClient{}
	loop := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:   5,
		BudgetOpts: corecontext.BudgetOptions{MaxTokens: 100, KeepRecentGroups: 1},
		Summarizer: &fixedSummarizer{out: "<summary>s</summary>"},
	})
	_, err := loop.ExecuteTurn(context.Background(), "continue", historyOfRounds(12))
	if err == nil {
		t.Fatalf("expected overflow error after single retry")
	}
	if client.calls != 2 {
		t.Fatalf("must retry at most once per step, got %d calls", client.calls)
	}
}

type alwaysOverflowClient struct{ calls int }

func (c *alwaysOverflowClient) Chat(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*ModelStepResponse, error) {
	c.calls++
	return nil, errors.New("context_length_exceeded")
}

// TestOutputLengthIsNotCompaction：max_tokens 截断不是输入超窗，不能触发压缩。
func TestOutputLengthIsNotCompaction(t *testing.T) {
	if isContextOverflowError(errors.New("max_tokens exceeded: output token limit")) {
		t.Fatalf("output truncation must not be classified as context overflow")
	}
	if !isContextOverflowError(errors.New("prompt is too long: 130000 tokens > 128000")) {
		t.Fatalf("prompt-too-long must be classified as overflow")
	}
}

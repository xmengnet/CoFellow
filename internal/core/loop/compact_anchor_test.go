package loop

import (
	"strings"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// TestEstimatedInputTokens_UsesProviderAnchor 钉住 provider usage 锚点口径：
// 有真实 usage 时只对锚点之后的新消息做估算，而不是整段历史重新字符估算。
func TestEstimatedInputTokens_UsesProviderAnchor(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{})
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("first")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("answer")},
		{Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("x", 3000))},
	}
	l.setCompactAnchor(1000, 2, "p/m")

	got, source := l.estimatedInputTokens(history, "p", "m")
	want := 1000 + corecontext.EstimateTokens(history[2:])
	if got != want {
		t.Fatalf("estimated tokens = %d, want %d", got, want)
	}
	if source != "provider_usage" {
		t.Fatalf("token source = %q, want provider_usage", source)
	}
}

// TestEstimatedInputTokens_FallsBackWithoutAnchor：没有真实 usage 时回退纯估算。
func TestEstimatedInputTokens_FallsBackWithoutAnchor(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{})
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("x", 3000))},
	}

	got, source := l.estimatedInputTokens(history, "p", "m")
	if got != corecontext.EstimateTokens(history) {
		t.Fatalf("estimated tokens = %d, want pure estimate", got)
	}
	if source != "estimate" {
		t.Fatalf("token source = %q, want estimate", source)
	}
}

// TestEstimatedInputTokens_InvalidatesOnModelChange：切模型后旧锚点不能复用。
func TestEstimatedInputTokens_InvalidatesOnModelChange(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{})
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("first")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("answer")},
	}
	l.setCompactAnchor(1000, 2, "p/m")

	if _, source := l.estimatedInputTokens(history, "p", "other"); source != "estimate" {
		t.Fatalf("token source = %q, want estimate after model change", source)
	}
}

// TestEstimatedInputTokens_InvalidatesWhenHistoryShorter：历史被截断后锚点越界，
// 必须回退纯估算，不能拿旧锚点 + 空增量冒充当前占用。
func TestEstimatedInputTokens_InvalidatesWhenHistoryShorter(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{})
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("only")},
	}
	l.setCompactAnchor(1000, 5, "p/m")

	if _, source := l.estimatedInputTokens(history, "p", "m"); source != "estimate" {
		t.Fatalf("token source = %q, want estimate when anchor is out of range", source)
	}
}

// TestResetCompactAnchor：轮次开始/压缩成功后锚点必须清空。
func TestResetCompactAnchor(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{})
	l.setCompactAnchor(1000, 2, "p/m")
	l.resetCompactAnchor()
	if anchor := l.compactAnchorSnapshot(); anchor.tokens != 0 || anchor.length != 0 || anchor.model != "" {
		t.Fatalf("anchor not cleared: %+v", anchor)
	}
}

package loop

// transcript_id_test.go：消息 ID 必须从「追加进 transcript」那一刻就存在。
//
// 压缩边界按消息 ID 定位保留段（CompactBoundary.PreservedFromID）。
// 如果模型请求历史里的消息还没有 ID（宿主机追加用户消息时不赋 ID，
// 只靠落盘时按位置补），压缩算出的边界就会带上空锚点：
//   - PreservedFromID 为空 → 投影重建时整段保留段被丢弃；
//   - CoverToID 为空 → 下次加载 NormalizeCompaction 判定失效，压缩被静默作废。
// 两种结果都会让模型在压缩后丢掉最近的对话现场。

import (
	"context"
	"strings"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本轮用户消息在进入请求历史时就必须有 ID。
func TestTurnLoop_RequestHistoryMessagesCarryIDs(t *testing.T) {
	var seen []types.ModelMessage
	client := &capturingClient{onChat: func(msgs []types.ModelMessage) { seen = msgs }}
	l := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:     2,
		SystemPrompt: "sys",
		BudgetOpts:   corecontext.BudgetOptions{MaxTokens: 100000},
	})
	if _, err := l.ExecuteTurn(context.Background(), "question", nil); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if len(seen) == 0 {
		t.Fatalf("model was never called")
	}
	for i, m := range seen {
		if m.ID == "" {
			t.Errorf("request message %d (role=%s, text=%.30q) has empty ID", i, m.Role, m.Content.Text)
		}
	}
}

// 自动压缩产出的边界必须能用 transcript 里的 ID 定位到两个锚点。
func TestTurnLoop_AutoCompactBoundaryAnchorsResolve(t *testing.T) {
	history := []types.ModelMessage{
		{ID: "u0", Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("x", 600))},
		{ID: "a0", Role: types.RoleAssistant, Content: types.NewTextContent("a0")},
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("y", 600))},
		{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
	}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:     2,
		SystemPrompt: "sys",
		BudgetOpts:   corecontext.BudgetOptions{MaxTokens: 200, KeepRecentGroups: 1},
		Summarizer:   &fixedSummarizer{out: "<summary>s</summary>"},
	})
	added, err := l.ExecuteTurn(context.Background(), "CURRENT QUESTION", history)
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	b := l.TurnCompactBoundary()
	if b == nil {
		t.Fatalf("expected an auto compact boundary")
	}
	// 组装一份与落盘形态一致的 transcript：传入历史 + 本轮新增。
	transcript := append(append([]types.ModelMessage(nil), history...), l.TurnAddedMessages()...)
	if b.CoverFromID == "" || b.CoverToID == "" || b.PreservedFromID == "" {
		t.Fatalf("boundary has empty anchors (would be dropped on reload): %+v", b)
	}
	ids := make(map[string]bool, len(transcript))
	for _, m := range transcript {
		ids[m.ID] = true
	}
	for _, anchor := range []string{b.CoverFromID, b.CoverToID, b.PreservedFromID} {
		if !ids[anchor] {
			t.Fatalf("boundary anchor %q not present in transcript %v", anchor, keysOf(ids))
		}
	}
	_ = added
}

type capturingClient struct {
	onChat func([]types.ModelMessage)
}

func (c *capturingClient) Chat(_ context.Context, msgs []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	if c.onChat != nil {
		c.onChat(append([]types.ModelMessage(nil), msgs...))
	}
	return &ModelStepResponse{Text: "ok"}, nil
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

package loop

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// TestLastTurnDetailRecordsStepsAndIdentity 确认一轮内的每个模型步骤都留下
// 用量记录，并且带上当时生效的模型身份。
func TestLastTurnDetailRecordsStepsAndIdentity(t *testing.T) {
	client := &captureClient{step: &ModelStepResponse{
		Text:  "done",
		Usage: &types.TokenUsage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120, CachedTokens: 40},
	}}
	tl := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{SystemPrompt: "sys"})
	tl.SetModelInfo("deepseek", "deepseek-chat")

	if _, err := tl.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	rec := tl.LastTurnDetail(types.TurnUsageCompleted)
	if rec.Status != types.TurnUsageCompleted {
		t.Fatalf("status = %q", rec.Status)
	}
	if len(rec.Steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(rec.Steps))
	}
	step := rec.Steps[0]
	if step.ProviderID != "deepseek" || step.ModelID != "deepseek-chat" {
		t.Fatalf("step identity = %q/%q, want deepseek/deepseek-chat", step.ProviderID, step.ModelID)
	}
	if step.InputTokens != 100 || step.OutputTokens != 20 || step.TotalTokens != 120 || step.CachedTokens != 40 {
		t.Fatalf("step usage = %+v", step)
	}
	if step.Estimated {
		t.Fatal("step with real provider usage must not be marked estimated")
	}
	if step.DurationMs < 0 {
		t.Fatalf("duration = %d", step.DurationMs)
	}

	// 轮次汇总必须等于步骤之和。
	if rec.InputTokens != 100 || rec.OutputTokens != 20 || rec.TotalTokens != 120 || rec.CachedTokens != 40 {
		t.Fatalf("record totals = %+v", rec)
	}
	if rec.TurnID == "" || rec.StartedAt.IsZero() || rec.CompletedAt.Before(rec.StartedAt) {
		t.Fatalf("record time fields invalid: %+v", rec)
	}
}

// TestLastTurnDetailMarksEstimatedUsage 供应商不返回 usage 时按估算补齐，
// 并显式标记 Estimated，供统计页区分真实值与估算值。
func TestLastTurnDetailMarksEstimatedUsage(t *testing.T) {
	client := &captureClient{step: &ModelStepResponse{Text: "ok"}} // 无 Usage
	tl := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{SystemPrompt: "sys"})

	if _, err := tl.ExecuteTurn(context.Background(), "一段足够长的输入文本", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	rec := tl.LastTurnDetail(types.TurnUsageCompleted)
	if len(rec.Steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(rec.Steps))
	}
	if !rec.Steps[0].Estimated {
		t.Fatal("step without provider usage must be marked estimated")
	}
	if !rec.Estimated {
		t.Fatal("turn containing estimated step must flag Estimated")
	}
	if rec.Steps[0].InputTokens <= 0 {
		t.Fatalf("estimated input tokens = %d, want > 0", rec.Steps[0].InputTokens)
	}
}

// TestLastTurnDetailRecordedOnError 失败轮次也要能取到明细：
// 失败前消耗的 token 必须计入统计。
// 用真实模型错误制造失败轮（旧实现靠 MaxSteps 硬停，现已改为软提醒，
// 不再有「步数耗尽导致失败」这条路径）。
func TestLastTurnDetailRecordedOnError(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&builtin.WriteTool{})

	// 第二步让模型直接报错，确保失败发生在消耗 token 之后。
	tl := NewTurnLoop(reg, &failAfterFirstModel{ok: &ModelStepResponse{
		ToolCalls: []types.ModelToolCall{{
			ID:    "call_write",
			Name:  "write",
			Input: RawJSON(map[string]string{"file_path": t.TempDir() + "/note.txt", "content": "hi"}),
		}},
		Usage: &types.TokenUsage{PromptTokens: 50, CompletionTokens: 10, TotalTokens: 60},
	}}, TurnLoopOptions{SystemPrompt: "sys"})

	if _, err := tl.ExecuteTurn(context.Background(), "hi", nil); err == nil {
		t.Fatal("expected model error to fail the turn")
	}
	rec := tl.LastTurnDetail(types.TurnUsageError)
	if len(rec.Steps) == 0 {
		t.Fatal("failed turn should still have recorded steps")
	}
	if rec.Status != types.TurnUsageError {
		t.Fatalf("status = %q, want error", rec.Status)
	}
	if rec.TotalTokens != 60 {
		t.Fatalf("failed turn tokens = %d, want 60 (consumed before failure)", rec.TotalTokens)
	}
}

// failAfterFirstModel 第一步正常返回，之后固定报错。
// 用于制造「消耗了 token 之后才失败」的轮次。
type failAfterFirstModel struct {
	ok    *ModelStepResponse
	calls int
}

func (m *failAfterFirstModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	m.calls++
	if m.calls == 1 {
		return m.ok, nil
	}
	return nil, errors.New("provider exploded")
}

// TestLastTurnDetailMultiStepSums 多步骤轮次的 token 与工具计数按步骤累加。
func TestLastTurnDetailMultiStepSums(t *testing.T) {
	tmpDir := t.TempDir()
	target := filepath.Join(tmpDir, "note.txt")

	reg := tools.NewRegistry()
	_ = reg.Register(&builtin.WriteTool{})

	client := &mockModelClient{steps: []*ModelStepResponse{
		{
			ToolCalls: []types.ModelToolCall{{
				ID:    "call_write",
				Name:  "write",
				Input: RawJSON(map[string]string{"file_path": target, "content": "hi"}),
			}},
			Usage: &types.TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		},
		{
			Text:  "done",
			Usage: &types.TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		},
	}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{MaxSteps: 5, SystemPrompt: "sys"})
	tl.SetModelInfo("prov", "model-x")

	if _, err := tl.ExecuteTurn(context.Background(), "run", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	rec := tl.LastTurnDetail(types.TurnUsageCompleted)
	if len(rec.Steps) != 2 {
		t.Fatalf("steps = %d, want 2 (tool step + final step)", len(rec.Steps))
	}
	if rec.TotalTokens != 30 {
		t.Fatalf("total tokens = %d, want 30 (15 per step)", rec.TotalTokens)
	}
	if rec.ToolCalls != 1 {
		t.Fatalf("tool calls = %d, want 1", rec.ToolCalls)
	}
	if rec.ToolErrors != 0 {
		t.Fatalf("tool errors = %d, want 0", rec.ToolErrors)
	}
	if len(rec.Tools) != 1 || rec.Tools[0].Name != "write" {
		t.Fatalf("tool stats = %+v, want one write entry", rec.Tools)
	}
	for _, step := range rec.Steps {
		if step.ProviderID != "prov" || step.ModelID != "model-x" {
			t.Fatalf("step identity = %q/%q", step.ProviderID, step.ModelID)
		}
	}
}

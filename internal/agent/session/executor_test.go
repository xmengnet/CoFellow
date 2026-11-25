package session

import (
	"context"
	"errors"
	"testing"

	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
)

type mockRunner struct {
	history   []types.ModelMessage
	added     []types.ModelMessage
	err       error
	calledCtx context.Context
}

func (m *mockRunner) ExecuteTurnWithContent(ctx context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	m.calledCtx = ctx
	if m.err != nil {
		return history, m.err
	}
	out := append(history, types.ModelMessage{
		Role:    types.RoleAssistant,
		Content: types.NewTextContent("reply"),
	})
	m.added = []types.ModelMessage{out[len(out)-1]}
	return out, nil
}

func (m *mockRunner) TurnAddedMessages() []types.ModelMessage     { return m.added }
func (m *mockRunner) TurnCompactBoundary() *types.CompactBoundary { return nil }

func (m *mockRunner) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	return types.TurnUsageRecord{Status: status}
}
func (m *mockRunner) LastContextBreakdown() types.ContextBreakdown         { return types.ContextBreakdown{} }
func (m *mockRunner) LastTurnUsage() types.TokenUsage                      { return types.TokenUsage{} }
func (m *mockRunner) LastPromptTokens() int                                { return 10 }
func (m *mockRunner) Steer(types.ModelMessageContent) error                { return nil }
func (m *mockRunner) SetModel(loop.ModelClient)                            {}
func (m *mockRunner) SetModelInfo(p, mName string)                         {}
func (m *mockRunner) UpdateOptions(func(*loop.TurnLoopOptions))            {}
func (m *mockRunner) SetMemory(loop.MemoryRetriever, loop.MemoryExtractor) {}
func (m *mockRunner) HasMemory() bool                                      { return false }
func (m *mockRunner) ModelIdentity() (string, string)                      { return "mock", "mock-model" }
func (m *mockRunner) ResetMachine()                                        {}

func TestSeatExecuteTurnSuccess(t *testing.T) {
	seat := NewSeat("sess_exec_1")
	_, _ = seat.Submit(Submission{SessionID: "sess_exec_1"})

	runner := &mockRunner{}
	repo := &fakeRepo{}
	rec := &SessionRecord{ID: "sess_exec_1"}

	out, err := seat.ExecuteTurn(context.Background(), TurnExecutionInput{
		Runner:  runner,
		Repo:    repo,
		Record:  rec,
		Content: types.NewTextContent("hello"),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 验证 sessionID 注入进了 ctx
	if sessID := tools.SessionFromContext(runner.calledCtx); sessID != "sess_exec_1" {
		t.Fatalf("expected sessionID in ctx %q, got %q", "sess_exec_1", sessID)
	}

	// 验证先 save 后 usage 的落盘顺序
	if len(repo.calls) != 2 || repo.calls[0] != "save" || repo.calls[1] != "usage" {
		t.Fatalf("expected [save, usage], got %v", repo.calls)
	}
	if len(rec.Messages) != 1 || rec.Messages[0].Content.Text != "reply" {
		t.Fatalf("unexpected history in rec: %+v", rec.Messages)
	}
	if seat.State() != SeatIdle {
		t.Fatalf("expected seat to be idle, got %v", seat.State())
	}
	if out.Err != nil {
		t.Fatalf("unexpected out err: %v", out.Err)
	}
}

func TestSeatExecuteTurnInterrupted(t *testing.T) {
	seat := NewSeat("sess_exec_2")
	_, _ = seat.Submit(Submission{SessionID: "sess_exec_2"})

	runner := &mockRunner{err: errors.New("turn interrupted by user")}
	repo := &fakeRepo{}
	rec := &SessionRecord{ID: "sess_exec_2", Messages: []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q")},
	}}

	out, err := seat.ExecuteTurn(context.Background(), TurnExecutionInput{
		Runner:  runner,
		Repo:    repo,
		Record:  rec,
		Content: types.NewTextContent("q"),
	})
	if err == nil {
		t.Fatalf("expected interrupted err")
	}

	// 中断仍落盘半轮历史 + 中断标记
	if len(repo.calls) != 2 || repo.calls[0] != "save" || repo.calls[1] != "usage" {
		t.Fatalf("expected [save, usage] for interrupted turn, got %v", repo.calls)
	}
	if len(rec.Messages) != 2 || rec.Messages[1].Content.Text != InterruptNotice {
		t.Fatalf("expected InterruptNotice in rec messages, got %+v", rec.Messages)
	}
	if out.Detail.Status != types.TurnUsageCancelled {
		t.Fatalf("expected cancelled status, got %s", out.Detail.Status)
	}
	if seat.State() != SeatIdle {
		t.Fatalf("expected seat to return to idle after interrupted turn")
	}
}

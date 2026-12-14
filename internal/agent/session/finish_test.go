package session

import (
	"context"
	"errors"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件锁定「一轮收尾」的三条不变量（docs/kernel/p1-session-seat-steps.md S4）：
//  1. 先 SaveSession 再 RecordTurnUsage；
//  2. 中断同样落盘并追加 interruptNotice；
//  3. 其它错误同样写回已产生的历史（保留用户问题与半轮输出，避免重启后内容丢失）。

// fakeRepo 记录调用顺序，用来断言落盘顺序。
type fakeRepo struct {
	calls   []string
	saved   *SessionRecord
	usage   types.TurnUsageRecord
	failErr error
}

func (r *fakeRepo) SaveSession(rec *SessionRecord) error {
	r.calls = append(r.calls, "save")
	r.saved = rec
	return r.failErr
}

func (r *fakeRepo) RecordTurnUsage(sessionID string, rec types.TurnUsageRecord) error {
	r.calls = append(r.calls, "usage")
	r.usage = rec
	return nil
}

func historyOf(n int) []types.ModelMessage {
	out := make([]types.ModelMessage, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, types.ModelMessage{Role: types.RoleUser, Content: types.NewTextContent("m")})
	}
	return out
}

// 落盘顺序：SaveSession 必须先于 RecordTurnUsage。
// 反过来会让 RecordTurnUsage 刚追加的 TurnUsages 被旧内存副本覆盖。
func TestFinishTurnSavesBeforeUsage(t *testing.T) {
	seat := NewSeat("sess_a")
	turnID, _ := seat.Submit(Submission{SessionID: "sess_a"})
	seat.SetCancel(func(error) {})

	repo := &fakeRepo{}
	rec := &SessionRecord{ID: "sess_a"}
	out := TurnOutcome{
		SessionID: "sess_a",
		TurnID:    turnID,
		History:   historyOf(2),
		Detail:    types.TurnUsageRecord{TurnID: turnID, TotalTokens: 10},
	}
	seat.FinishTurnWith(out, rec, repo)

	if len(repo.calls) != 2 || repo.calls[0] != "save" || repo.calls[1] != "usage" {
		t.Fatalf("wrong persist order: %v", repo.calls)
	}
	if seat.State() != SeatIdle {
		t.Fatalf("seat should be idle after finish, got %q", seat.State())
	}
}

// 中断：半轮历史保留 + 追加中断标记。
func TestFinishTurnKeepsHalfTurnOnInterrupt(t *testing.T) {
	seat := NewSeat("sess_a")
	turnID, _ := seat.Submit(Submission{SessionID: "sess_a"})

	rec := &SessionRecord{ID: "sess_a", Messages: historyOf(1)}
	out := TurnOutcome{
		SessionID: "sess_a",
		TurnID:    turnID,
		History:   historyOf(3),
		Err:       context.Canceled,
	}
	seat.FinishTurnWith(out, rec, &fakeRepo{})

	if len(rec.Messages) != 4 {
		t.Fatalf("interrupt should keep half turn + notice, got %d messages", len(rec.Messages))
	}
	last := rec.Messages[len(rec.Messages)-1]
	if last.Content.Text != InterruptNotice {
		t.Fatalf("last message = %q, want interrupt notice", last.Content.Text)
	}
	if out.UsageStatus() != types.TurnUsageCancelled {
		t.Fatalf("interrupt should be recorded as cancelled, got %q", out.UsageStatus())
	}
}

// 其它错误：半轮历史与异常仍保留写回，避免丢失用户问题与部分回答。
func TestFinishTurnPersistsHistoryOnError(t *testing.T) {
	seat := NewSeat("sess_a")
	turnID, _ := seat.Submit(Submission{SessionID: "sess_a"})

	original := historyOf(2)
	rec := &SessionRecord{ID: "sess_a", Messages: original}
	out := TurnOutcome{
		SessionID: "sess_a",
		TurnID:    turnID,
		History:   historyOf(9),
		Err:       errors.New("model exploded"),
	}
	seat.FinishTurnWith(out, rec, &fakeRepo{})

	if len(rec.Messages) != 9 {
		t.Fatalf("error must persist generated history, got %d messages", len(rec.Messages))
	}
	if out.UsageStatus() != types.TurnUsageError {
		t.Fatalf("status = %q, want error", out.UsageStatus())
	}
}

// TestApplyToSessionAppendsWithoutDroppingCompactedHistory 是方案 B 的核心回归：
// runner 返回的 History 可能已被预算裁剪，落盘只能追加本轮新增消息，
// 绝不能拿它覆盖 transcript，否则压缩就等于永久删除原文。
func TestApplyToSessionAppendsWithoutDroppingCompactedHistory(t *testing.T) {
	rec := &SessionRecord{ID: "sess_a", Messages: historyOf(3)}
	out := TurnOutcome{
		History: []types.ModelMessage{historyOf(1)[0]}, // 模拟被裁剪后的投影
		Added: []types.ModelMessage{
			{Role: types.RoleAssistant, Content: types.NewTextContent("new-reply")},
		},
	}
	if !out.ApplyToSession(rec) {
		t.Fatalf("expected transcript append")
	}
	if len(rec.Messages) != 4 {
		t.Fatalf("transcript must keep prior history, got %d", len(rec.Messages))
	}
	if rec.Messages[3].Content.Text != "new-reply" {
		t.Fatalf("new message not appended: %+v", rec.Messages[3])
	}
}

// TestApplyToSessionFallsBackWhenRunnerHasNoAdded 兼容旧 runner / 测试桩。
func TestApplyToSessionFallsBackWhenRunnerHasNoAdded(t *testing.T) {
	rec := &SessionRecord{ID: "sess_b", Messages: historyOf(1)}
	out := TurnOutcome{History: historyOf(2)}
	out.ApplyToSession(rec)
	if len(rec.Messages) != 2 {
		t.Fatalf("legacy fallback should replace history, got %d", len(rec.Messages))
	}
}

// 上下文分类随会话落盘（否则切回只能退化成字符估算）。
func TestFinishTurnPersistsBreakdown(t *testing.T) {
	seat := NewSeat("sess_a")
	turnID, _ := seat.Submit(Submission{SessionID: "sess_a"})

	rec := &SessionRecord{ID: "sess_a"}
	out := TurnOutcome{
		SessionID: "sess_a",
		TurnID:    turnID,
		History:   historyOf(1),
		Breakdown: types.ContextBreakdown{Messages: 100, Total: 120},
	}
	seat.FinishTurnWith(out, rec, &fakeRepo{})

	if rec.LastBreakdown == nil || rec.LastBreakdown.Total != 120 {
		t.Fatalf("breakdown not persisted: %+v", rec.LastBreakdown)
	}
}

// 无存储时退化为内存累加（无头测试路径）。
func TestFinishTurnWithoutRepoAccumulatesUsage(t *testing.T) {
	seat := NewSeat("sess_a")
	turnID, _ := seat.Submit(Submission{SessionID: "sess_a"})

	rec := &SessionRecord{ID: "sess_a"}
	out := TurnOutcome{
		SessionID: "sess_a",
		TurnID:    turnID,
		History:   historyOf(1),
		Detail:    types.TurnUsageRecord{TurnID: turnID, TotalTokens: 42, InputTokens: 20, OutputTokens: 22},
	}
	seat.FinishTurnWith(out, rec, nil)

	if rec.Usage == nil || rec.Usage.TotalTokens != 42 {
		t.Fatalf("usage should accumulate in memory, got %+v", rec.Usage)
	}
}

// 压缩后投影必须带回持久化的已批准方案引用（冷恢复/切回会话同一口径）。
func TestUpdateActiveContextRestoresPlanReference(t *testing.T) {
	rec := &SessionRecord{
		ID: "sess_a",
		Messages: []types.ModelMessage{
			{ID: "m1", Role: types.RoleUser, Content: types.NewTextContent("old")},
			{ID: "m2", Role: types.RoleUser, Content: types.NewTextContent("recent")},
		},
	}
	reference := "A plan file exists from plan mode at: /p/.cofellow/plans/plan-sess_a.md\n\nPlan contents:\n\n1. Continue"
	out := TurnOutcome{CompactBoundary: &types.CompactBoundary{
		Summary:           "summary",
		PreservedFromID:   "m2",
		PlanFileReference: reference,
	}}
	out.UpdateActiveContext(rec)

	if len(rec.ActiveContext) != 3 {
		t.Fatalf("expected summary + plan reference + preserved, got %d", len(rec.ActiveContext))
	}
	ref := rec.ActiveContext[1]
	if !ref.Synthetic || ref.Role != types.RoleUser || ref.Content.Text != reference {
		t.Fatalf("plan reference not restored in active context: %+v", ref)
	}
	if rec.ActiveContext[2].Content.Text != "recent" {
		t.Fatalf("preserved tail must follow the plan reference: %+v", rec.ActiveContext[2])
	}
}

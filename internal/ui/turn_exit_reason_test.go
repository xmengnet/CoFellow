package ui

import (
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件锁定「退出原因水合」：重开会话后，失败/中断轮必须还原成错误卡，
// 而不是退化成普通的「已工作 N 秒」。

// TestApplyTurnExitReason_RestoresErrorCard error 轮次还原完整错误卡。
func TestApplyTurnExitReason_RestoresErrorCard(t *testing.T) {
	item := &ChatMessageItem{Role: types.RoleAssistant, Done: true}
	applyTurnExitReason(item, types.TurnUsageRecord{
		Status:       types.TurnUsageError,
		ErrorTitle:   "密钥无效或无权限",
		ErrorSummary: "invalid api key",
		ErrorDetail:  "HTTP 401: invalid api key",
		Retryable:    false,
	})

	if !item.Failed {
		t.Fatal("error 轮次必须标记 Failed")
	}
	if item.Stopped {
		t.Fatal("error 轮次不是用户停止")
	}
	if item.ErrorTitle != "密钥无效或无权限" {
		t.Fatalf("title = %q", item.ErrorTitle)
	}
	if item.ErrorDetail != "HTTP 401: invalid api key" {
		t.Fatalf("detail = %q", item.ErrorDetail)
	}
	if !item.ErrorOpen {
		t.Fatal("错误详情默认展开")
	}
}

// TestApplyTurnExitReason_MarksStoppedForCancelled 用户停止与失败分开。
func TestApplyTurnExitReason_MarksStoppedForCancelled(t *testing.T) {
	item := &ChatMessageItem{Role: types.RoleAssistant, Done: true}
	applyTurnExitReason(item, types.TurnUsageRecord{
		Status:     types.TurnUsageCancelled,
		ErrorTitle: "已停止本轮响应",
	})

	if !item.Failed || !item.Stopped {
		t.Fatalf("cancelled 轮次应同时置 Failed 与 Stopped: %+v", item)
	}
	if got := resolveAssistantFold(item).Label; got != "已停止" {
		t.Fatalf("折叠标题 = %q, want 已停止", got)
	}
}

// TestApplyTurnExitReason_FailedFoldLabel 执行失败显示「本轮失败」。
func TestApplyTurnExitReason_FailedFoldLabel(t *testing.T) {
	item := &ChatMessageItem{Role: types.RoleAssistant, Done: true}
	applyTurnExitReason(item, types.TurnUsageRecord{Status: types.TurnUsageError})

	if got := resolveAssistantFold(item).Label; got != "本轮失败" {
		t.Fatalf("折叠标题 = %q, want 本轮失败", got)
	}
}

// TestApplyTurnExitReason_CompletedLeavesClean completed 轮次不受影响，
// 即使记录里残留了旧错误字段（例如用户重试成功后复用同一条记录）。
func TestApplyTurnExitReason_CompletedLeavesClean(t *testing.T) {
	item := &ChatMessageItem{Role: types.RoleAssistant, Done: true}
	applyTurnExitReason(item, types.TurnUsageRecord{
		Status:     types.TurnUsageCompleted,
		ErrorTitle: "stale",
	})

	if item.Failed || item.ErrorTitle != "" {
		t.Fatalf("completed 轮次不应显示错误: %+v", item)
	}
}

// TestApplyTurnUsages_AppendsPlaceholderForOrphanFailure
// 失败轮没有任何 assistant 消息可绑（模型首步即失败）时，补一条失败占位。
func TestApplyTurnUsages_AppendsPlaceholderForOrphanFailure(t *testing.T) {
	userMsg := &ChatMessageItem{ID: 1, Role: types.RoleUser, Text: "hi", Done: true}
	msgs := []*ChatMessageItem{userMsg}

	out := applyTurnUsagesToMessages(msgs, []types.TurnUsageRecord{{
		TurnID:      "t1",
		Status:      types.TurnUsageError,
		StartedAt:   time.Now().Add(-2 * time.Second),
		CompletedAt: time.Now(),
		DurationMs:  2000,
		ErrorTitle:  "密钥无效或无权限",
		ErrorDetail: "HTTP 401",
	}}, 0, nil)

	if len(out) != 2 {
		t.Fatalf("expected placeholder assistant row, got %d rows", len(out))
	}
	placeholder := out[1]
	if placeholder.Role != types.RoleAssistant {
		t.Fatalf("placeholder role = %q", placeholder.Role)
	}
	if !placeholder.Failed || placeholder.ErrorTitle != "密钥无效或无权限" {
		t.Fatalf("placeholder should carry the persisted exit reason: %+v", placeholder)
	}
}

// TestApplyTurnUsages_DoesNotAppendForSuccess 成功轮次不补占位消息。
func TestApplyTurnUsages_DoesNotAppendForSuccess(t *testing.T) {
	msgs := []*ChatMessageItem{{ID: 1, Role: types.RoleUser, Text: "hi", Done: true}}
	out := applyTurnUsagesToMessages(msgs, []types.TurnUsageRecord{{
		TurnID:      "t1",
		Status:      types.TurnUsageCompleted,
		StartedAt:   time.Now().Add(-2 * time.Second),
		CompletedAt: time.Now(),
	}}, 0, nil)

	if len(out) != 1 {
		t.Fatalf("success turns must not create placeholder rows, got %d", len(out))
	}
}

// TestApplyTurnUsages_RestoresReasonOnMatchedTurn 能匹配到 assistant 消息时，
// 原因还原到那条消息上，不额外造占位。
func TestApplyTurnUsages_RestoresReasonOnMatchedTurn(t *testing.T) {
	start := time.Now().Add(-5 * time.Second)
	end := start.Add(3 * time.Second)
	msgs := []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "hi", Done: true, CreatedAt: start},
		{ID: 2, Role: types.RoleAssistant, Done: true, CreatedAt: end},
	}
	out := applyTurnUsagesToMessages(msgs, []types.TurnUsageRecord{{
		TurnID:       "t1",
		Status:       types.TurnUsageError,
		StartedAt:    start,
		CompletedAt:  end,
		DurationMs:   3000,
		ErrorTitle:   "请求过于频繁",
		ErrorDetail:  "HTTP 429",
		ErrorSummary: "rate limited",
		Retryable:    true,
	}}, 0, nil)

	if len(out) != 2 {
		t.Fatalf("must not append a placeholder when a turn matched, got %d rows", len(out))
	}
	assist := out[1]
	if !assist.Failed || assist.ErrorTitle != "请求过于频繁" {
		t.Fatalf("matched assistant must carry the exit reason: %+v", assist)
	}
	if !assist.ErrorRetryable {
		t.Fatal("429 应保留可重试标记")
	}
	if !strings.Contains(assist.ErrorDetail, "429") {
		t.Fatalf("detail = %q", assist.ErrorDetail)
	}
}

// TestApplyTurnExitReason_ShowsInterruptReason cancelled 轮次展示落盘的取消来源，
// 让「没打断却被中断」在折叠区能直接看出是谁触发的。
func TestApplyTurnExitReason_ShowsInterruptReason(t *testing.T) {
	item := &ChatMessageItem{Role: types.RoleAssistant, Done: true}
	applyTurnExitReason(item, types.TurnUsageRecord{
		Status:          types.TurnUsageCancelled,
		InterruptReason: "mobile-stop",
	})

	if !item.Stopped {
		t.Fatal("cancelled 轮次必须标记 Stopped")
	}
	if !strings.Contains(item.ErrorSummary, "mobile-stop") {
		t.Fatalf("summary = %q, want interrupt reason", item.ErrorSummary)
	}
}

// TestApplyTurnUsages_StoppedTurnStaysInPlace 回归用户报障：
// 手动停止的轮次没有 assistant 消息（模型还没产出就被打断），它的 cancelled
// 用量必须插回「该轮用户气泡之后、下一轮用户气泡之前」，而不是消失或被追加到
// 列表末尾（「已停止没进正常会话队列 / 跑到正常轮次上面」）。
//
// 时间线（示意）：
//
//	t0 user 「更新文档」       16:47:12   ← 停止轮的提问，下面没有 assistant
//	t1 interrupted(无 assistant 落盘)    16:47:22   ← cancelled 用量在这里收尾
//	t2 user 「直接继续吧」     16:47:45
//	t3 assistant 本轮回答      16:57:02
func TestApplyTurnUsages_StoppedTurnStaysInPlace(t *testing.T) {
	u1Start := time.Date(2026, 12, 9, 16, 47, 12, 0, time.Local)
	stopDone := time.Date(2026, 12, 9, 16, 47, 22, 0, time.Local)
	u2Start := time.Date(2026, 12, 9, 16, 47, 45, 0, time.Local)
	u2Done := time.Date(2026, 12, 9, 16, 57, 2, 0, time.Local)

	msgs := []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "更新文档，我准备换一个会话继续", Done: true, CreatedAt: u1Start},
		{ID: 2, Role: types.RoleUser, Text: "直接继续吧，我看你快搞完了", Done: true, CreatedAt: u2Start},
		{ID: 3, Role: types.RoleAssistant, Text: "明白。我先把 S9…", Done: true, CreatedAt: u2Done},
	}
	usages := []types.TurnUsageRecord{
		{TurnID: "t1", Status: types.TurnUsageCancelled, StartedAt: u1Start, CompletedAt: stopDone, DurationMs: 10000, ErrorTitle: "已停止本轮响应"},
		{TurnID: "t2", Status: types.TurnUsageCompleted, StartedAt: u2Start, CompletedAt: u2Done},
	}

	out := applyTurnUsagesToMessages(msgs, usages, 0, nil)

	// 期望：user、已停止占位、user、assistant。
	if len(out) != 4 {
		t.Fatalf("want 4 rows, got %d: %+v", len(out), out)
	}
	if out[0].Role != types.RoleUser || !strings.Contains(out[0].Text, "更新文档") {
		t.Fatalf("row0 should be the stopped turn's user bubble: %+v", out[0])
	}
	stopped := out[1]
	if stopped.Role != types.RoleAssistant {
		t.Fatalf("row1 should be the stopped placeholder, got role %q", stopped.Role)
	}
	if !stopped.Failed || !stopped.Stopped {
		t.Fatalf("row1 must be Failed+Stopped: %+v", stopped)
	}
	if got := resolveAssistantFold(stopped).Label; got != "已停止" {
		t.Fatalf("row1 fold = %q, want 已停止", got)
	}
	if out[2].Role != types.RoleUser || !strings.Contains(out[2].Text, "直接继续吧") {
		t.Fatalf("row2 should be the next user bubble: %+v", out[2])
	}
	if out[3].Role != types.RoleAssistant || out[3].Stopped {
		t.Fatalf("row3 should be the normal answer: %+v", out[3])
	}
}

// TestApplyTurnUsages_StoppedTurnBeforeNextUserNotAtTail 锁定「不追加到末尾」：
// 停止轮后面还有更多轮次时，占位仍要落在停止轮原位，而不是浮动到整个列表末尾。
func TestApplyTurnUsages_StoppedTurnBeforeNextUserNotAtTail(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 16, 47, 12, 0, time.Local)
	stopDone := t0.Add(10 * time.Second)
	t2 := t0.Add(33 * time.Second)
	t2Done := t2.Add(60 * time.Second)
	t3 := t0.Add(2 * time.Minute)
	t3Done := t3.Add(60 * time.Second)

	msgs := []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "A 提问", Done: true, CreatedAt: t0},
		{ID: 2, Role: types.RoleUser, Text: "B 提问", Done: true, CreatedAt: t2},
		{ID: 3, Role: types.RoleAssistant, Text: "B 回答", Done: true, CreatedAt: t2Done},
		{ID: 4, Role: types.RoleUser, Text: "C 提问", Done: true, CreatedAt: t3},
		{ID: 5, Role: types.RoleAssistant, Text: "C 回答", Done: true, CreatedAt: t3Done},
	}
	usages := []types.TurnUsageRecord{
		{TurnID: "a", Status: types.TurnUsageCancelled, StartedAt: t0, CompletedAt: stopDone, DurationMs: 10000},
		{TurnID: "b", Status: types.TurnUsageCompleted, StartedAt: t2, CompletedAt: t2Done},
		{TurnID: "c", Status: types.TurnUsageCompleted, StartedAt: t3, CompletedAt: t3Done},
	}

	out := applyTurnUsagesToMessages(msgs, usages, 0, nil)

	// 期望：A、已停止、B提问、B回答、C提问、C回答 ≈ 6 行，且已停止在第 2 位。
	if len(out) != 6 {
		t.Fatalf("want 6 rows, got %d", len(out))
	}
	if !(out[1].Role == types.RoleAssistant && out[1].Stopped) {
		t.Fatalf("stopped placeholder should sit right after A, got %+v", out[1])
	}
	if out[len(out)-1].Stopped {
		t.Fatal("stopped placeholder must NOT float to the tail")
	}
}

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

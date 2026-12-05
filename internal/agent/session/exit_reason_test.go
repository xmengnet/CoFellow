package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/model"
)

// 本文件锁定「退出原因落盘」：
// 失败/中断轮的 TurnUsageRecord 必须带可读原因，否则重开会话只剩
// 「已工作 N 秒」，用户看不出为什么停。

// TestApplyTurnError_FillsClassifiedFields 分类信息完整写进记录。
func TestApplyTurnError_FillsClassifiedFields(t *testing.T) {
	rec := &types.TurnUsageRecord{Status: types.TurnUsageError}
	ApplyTurnError(rec, &model.APIError{StatusCode: 401, Body: `{"error":{"message":"invalid api key"}}`})

	if rec.ErrorTitle != "密钥无效或无权限" {
		t.Fatalf("title = %q, want 密钥无效或无权限", rec.ErrorTitle)
	}
	if !strings.Contains(rec.ErrorSummary, "invalid api key") {
		t.Fatalf("summary should carry provider message, got %q", rec.ErrorSummary)
	}
	if rec.ErrorDetail == "" {
		t.Fatal("detail must not be empty")
	}
	if rec.Retryable {
		t.Fatal("401 must not be marked retryable")
	}
}

// TestApplyTurnError_NilErrorLeavesRecordUntouched 成功轮次不写退出原因。
func TestApplyTurnError_NilErrorLeavesRecordUntouched(t *testing.T) {
	rec := &types.TurnUsageRecord{
		Status:     types.TurnUsageCompleted,
		ErrorTitle: "leftover",
	}
	ApplyTurnError(rec, nil)
	if rec.ErrorTitle != "leftover" {
		t.Fatalf("nil error must not modify the record, got %q", rec.ErrorTitle)
	}
	if rec.ErrorDetail != "" {
		t.Fatalf("nil error must not fill detail, got %q", rec.ErrorDetail)
	}
}

// TestApplyTurnError_DetailFallsBackToRawError 分类拿不到详情时退回原始错误。
func TestApplyTurnError_DetailFallsBackToRawError(t *testing.T) {
	rec := &types.TurnUsageRecord{Status: types.TurnUsageError}
	ApplyTurnError(rec, errors.New("provider exploded at step 7"))

	if rec.ErrorTitle != "本轮执行失败" {
		t.Fatalf("title = %q, want 本轮执行失败", rec.ErrorTitle)
	}
	if !strings.Contains(rec.ErrorDetail, "provider exploded at step 7") {
		t.Fatalf("detail should fall back to raw error, got %q", rec.ErrorDetail)
	}
}

// TestExecuteTurn_RecordsExitReasonOnFailure 真实执行路径把原因写进落盘的记录。
func TestExecuteTurn_RecordsExitReasonOnFailure(t *testing.T) {
	repo := &fakeRepo{}
	seat := NewSeat("sess_exit_reason")
	runner := &mockRunner{err: errors.New("provider exploded")}

	_, err := seat.ExecuteTurn(context.Background(), TurnExecutionInput{
		Runner:  runner,
		Repo:    repo,
		Record:  &SessionRecord{ID: "sess_exit_reason"},
		Content: types.NewTextContent("hi"),
	})
	if err == nil {
		t.Fatal("expected failure")
	}
	if repo.usage.Status != types.TurnUsageError {
		t.Fatalf("status = %q, want error", repo.usage.Status)
	}
	if repo.usage.ErrorTitle == "" {
		t.Fatal("落盘记录必须带退出原因标题")
	}
	if !strings.Contains(repo.usage.ErrorDetail, "provider exploded") {
		t.Fatalf("落盘记录必须带退出详情，got %q", repo.usage.ErrorDetail)
	}
}

// TestExecuteTurn_RecordsCancelledReasonOnInterrupt 中断轮记为 cancelled 并带原因。
func TestExecuteTurn_RecordsCancelledReasonOnInterrupt(t *testing.T) {
	repo := &fakeRepo{}
	seat := NewSeat("sess_cancel")
	// loop 把 ctx 取消包成 ErrInterrupted，同时保留 context.Canceled。
	runner := &mockRunner{err: errors.Join(errors.New("turn interrupted by user"), context.Canceled)}

	_, err := seat.ExecuteTurn(context.Background(), TurnExecutionInput{
		Runner:  runner,
		Repo:    repo,
		Record:  &SessionRecord{ID: "sess_cancel"},
		Content: types.NewTextContent("hi"),
	})
	if err == nil {
		t.Fatal("expected interrupt error")
	}
	if repo.usage.Status != types.TurnUsageCancelled {
		t.Fatalf("status = %q, want cancelled", repo.usage.Status)
	}
	if repo.usage.ErrorTitle == "" {
		t.Fatal("中断轮也要有可读原因")
	}
}

// provider 在流内主动停止（循环保护/内容策略）不是可重试的网络抖动：
// 错误卡不能给重试按钮，否则用户一点就把同一段失败上下文再发一遍。
func TestApplyTurnError_ProviderStreamBusinessIsNotRetryable(t *testing.T) {
	rec := &types.TurnUsageRecord{Status: types.TurnUsageError}
	ApplyTurnError(rec, &model.ProviderStreamError{
		Provider:  "model",
		ErrorType: "api_error",
		ErrorCode: "502",
		Message:   "模型的推理陷入了循环，最近 180 行和句子在重复同一段 45 行的内容",
	})
	if rec.ErrorTitle != "模型流被上游停止" {
		t.Fatalf("title = %q, want 模型流被上游停止", rec.ErrorTitle)
	}
	if rec.Retryable {
		t.Fatal("provider business stop must not be retryable")
	}
	if !strings.Contains(rec.ErrorSummary, "推理陷入了循环") {
		t.Fatalf("summary should carry provider message, got %q", rec.ErrorSummary)
	}
}

// 显式可恢复的流内错误（限流/过载）才保留重试入口。
func TestApplyTurnError_ProviderStreamTransientIsRetryable(t *testing.T) {
	rec := &types.TurnUsageRecord{Status: types.TurnUsageError}
	ApplyTurnError(rec, &model.ProviderStreamError{
		Provider:  "model",
		ErrorType: "overloaded_error",
		Message:   "provider overloaded",
		Retryable: true,
	})
	if rec.ErrorTitle != "模型流暂时中断" {
		t.Fatalf("title = %q, want 模型流暂时中断", rec.ErrorTitle)
	}
	if !rec.Retryable {
		t.Fatal("transient provider stream error should stay retryable")
	}
}

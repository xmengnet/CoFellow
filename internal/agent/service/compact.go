package service

// compact.go：/clear 与 /compact 的内核入口。
//
// 两者都只影响「模型下一轮看到的上下文」，不新建会话、不动 transcript 之外的
// 状态：/clear 清空历史与投影；/compact 用现有摘要器把历史压成
// summary + 最近一轮，transcript 仍完整保留（方案 B，见 context-compaction-spec）。

import (
	"context"
	"errors"
	"fmt"

	"zcode-go/internal/core/types"
	sessionstore "zcode-go/internal/session"
)

// CompactResult 是手动压缩的回执。
type CompactResult struct {
	SessionID  string
	PreTokens  int
	PostTokens int
	Trigger    string
	// ActiveContext 是压缩后的模型可见投影（UI 可立即替换内存副本）。
	ActiveContext []types.ModelMessage
	Boundary      *types.CompactBoundary
}

// manualCompactor 是 TurnLoop 的可选能力：用当前摘要器手动压一次。
type manualCompactor interface {
	CompactNow(ctx context.Context, history []types.ModelMessage) ([]types.ModelMessage, *types.CompactBoundary, error)
}

// ClearSession 原地清空会话上下文（/clear）。
//
// 保留会话本身：ID、标题、工作区、项目归属、累计用量都不变；清掉消息、
// 逐轮用量、投影与压缩边界。编辑/重试的截断语义复用 TruncateAt。
func (s *Service) ClearSession(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return fmt.Errorf("session id is required")
	}
	if err := s.TruncateAt(sessionID, 0); err != nil {
		return err
	}
	sess := s.loadSession(sessionID)
	if sess == nil {
		return fmt.Errorf("session %q not found", sessionID)
	}
	sess.ActiveContext = nil
	sess.CompactBoundary = nil
	sess.LastBreakdown = nil
	if s.deps.Store != nil {
		if err := s.deps.Store.SaveSession(sess); err != nil {
			return fmt.Errorf("save cleared session %q: %w", sessionID, err)
		}
	}
	return nil
}

// CompactSession 手动压缩一次（/compact）。
//
// 只在会话空闲时执行；摘要调用可能几十秒，调用方应放在后台协程。
// 压缩只改 ActiveContext/CompactBoundary，transcript（Messages）保持完整。
func (s *Service) CompactSession(ctx context.Context, sessionID string) (CompactResult, error) {
	if sessionID == "" {
		return CompactResult{}, fmt.Errorf("session id is required")
	}
	if seat := s.deps.Seats.Get(sessionID); seat != nil && seat.TurnID() != "" {
		return CompactResult{}, fmt.Errorf("请先停止当前响应再压缩上下文")
	}
	sess := s.loadSession(sessionID)
	if sess == nil {
		return CompactResult{}, fmt.Errorf("session %q not found", sessionID)
	}
	history := sessionstore.ProjectActiveContext(sess)
	if len(history) == 0 {
		return CompactResult{}, errors.New("会话为空，无需压缩")
	}
	if s.deps.Runners == nil {
		return CompactResult{}, errors.New("当前宿主没有可用的执行器")
	}
	runner := s.deps.Runners(sessionID, sess.WorkspacePath)
	compactor, ok := runner.(manualCompactor)
	if !ok {
		return CompactResult{}, errors.New("当前会话不支持手动压缩")
	}
	projected, boundary, err := compactor.CompactNow(ctx, history)
	if err != nil {
		return CompactResult{}, fmt.Errorf("压缩失败：%w", err)
	}
	if boundary == nil {
		return CompactResult{}, errors.New("历史太短，无需压缩")
	}
	sess.ActiveContext = projected
	sess.CompactBoundary = boundary
	// 投影变了，上一轮的分类占用不再代表新上下文；下一轮重新计算。
	sess.LastBreakdown = nil
	if s.deps.Store != nil {
		if err := s.deps.Store.SaveSession(sess); err != nil {
			return CompactResult{}, fmt.Errorf("save compacted session %q: %w", sessionID, err)
		}
	}
	if resetter, ok := runner.(interface{ ResetContextAnnouncements() }); ok {
		resetter.ResetContextAnnouncements()
	}
	return CompactResult{
		SessionID:     sessionID,
		PreTokens:     boundary.PreTokens,
		PostTokens:    boundary.PostTokens,
		Trigger:       boundary.Trigger,
		ActiveContext: projected,
		Boundary:      boundary,
	}, nil
}

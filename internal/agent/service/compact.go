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

	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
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

// ErrSessionBusy 标记会话正在执行一轮；/clear 与 /compact 都必须等它停下。
//
// 消息以「请先停止当前响应」开头，桌面 toast、Web/手机接口可以直接展示。
var ErrSessionBusy = errors.New("请先停止当前响应")

// manualCompactor 是 TurnLoop 的可选能力：用当前摘要器手动压一次。
type manualCompactor interface {
	CompactNow(ctx context.Context, history []types.ModelMessage, instructions string) ([]types.ModelMessage, *types.CompactBoundary, error)
}

// ClearSession 原地清空会话上下文（/clear）。
//
// 保留会话本身：ID、标题、工作区、项目归属、累计用量都不变；清掉消息、
// 逐轮用量、投影与压缩边界。编辑/重试的截断语义复用 TruncateAt。
func (s *Service) ClearSession(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return fmt.Errorf("session id is required")
	}
	// 桌面 UI 会在 streaming 时提前拦住；Web/手机直接调服务层，必须在这里兜底，
	// 否则截断会插进正在执行的轮次中间，模型与本机历史同时被改坏。
	if s.isRunning(sessionID) {
		return fmt.Errorf("%w再清空会话", ErrSessionBusy)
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
//
// instructions 是 /compact 后面用户写的自定义摘要要求（原版
// customInstructions），为空表示按默认结构总结。
func (s *Service) CompactSession(ctx context.Context, sessionID string, instructions string) (CompactResult, error) {
	if sessionID == "" {
		return CompactResult{}, fmt.Errorf("session id is required")
	}
	// Seat.TurnID 在轮次结束后仍保留「最近一轮」的 id，不能用它判断忙碌；
	// 只看 seat 当前是否真的处于 running。
	if s.isRunning(sessionID) {
		return CompactResult{}, fmt.Errorf("%w再压缩上下文", ErrSessionBusy)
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
	// 手动压缩由宿主直接调用，ctx 可能没有会话身份；注入后
	// plan_file_reference 回注才能定位当前会话的已批准方案文件。
	projected, boundary, err := compactor.CompactNow(tools.ContextWithSession(ctx, sessionID), history, instructions)
	if err != nil {
		return CompactResult{}, fmt.Errorf("压缩失败：%w", err)
	}
	if boundary == nil {
		return CompactResult{}, errors.New("历史太短，无需压缩")
	}
	// 投影里的历史摘要必须带 CompactSummary 标记（由 TurnLoop 的
	// corecontext.CompactWithSummary 保证）：标记缺失会让 TurnLoop 把摘要
	// 当成系统提示词，压缩之后基础提示词与记忆索引永久停止注入。
	// 这里只做契约校验，不猜测改写——投影形态是内核的职责。
	if !hasMarkedCompactSummary(projected) {
		return CompactResult{}, errors.New("压缩结果缺少摘要标记，已放弃本次压缩")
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

// hasMarkedCompactSummary 判断投影里是否存在带标记的压缩摘要消息。
//
// 契约由内核保证（corecontext.CompactWithSummary 用
// types.NewCompactSummaryMessage 构造）。这里只校验，不改写：
// 投影形态一旦由两个包各自猜测，就会出现「摘要 + 摘要前缀」双份
// 或前缀顺序错乱这类只有线上才看得见的问题。
func hasMarkedCompactSummary(projected []types.ModelMessage) bool {
	for _, m := range projected {
		if m.Role == types.RoleSystem && m.CompactSummary {
			return true
		}
	}
	return false
}

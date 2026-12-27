package service

// compact.go：/clear 与 /compact 的内核入口。
//
// 两者都只影响「模型下一轮看到的上下文」，不新建会话、不动 transcript 之外的
// 状态：/clear 清空历史与投影；/compact 用现有摘要器把历史压成
// summary + 最近一轮，transcript 仍完整保留（方案 B，见 context-compaction-spec）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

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
	// 压缩期间新提交排队、队列续发暂停：否则用户点 /compact 后立刻发消息，
	// 轮次会带着压缩前的旧上下文起跑（实测压缩完成与轮次起跑只差 4ms）。
	if s.deps.Seats != nil {
		if seat := s.deps.Seats.Get(sessionID); seat != nil {
			if seat.Compacting() {
				return CompactResult{}, errors.New("正在压缩上下文，请稍候")
			}
			seat.SetCompacting(true)
			defer func() {
				seat.SetCompacting(false)
				s.kickDrain(seat)
			}()
		}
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
	// 手动压缩不是 turn，但 UI/远端需要与自动压缩同一条生命周期时间线：
	// 用合成 turnID + SeqSink 发 context.compacting，started 立即出现，
	// completed/failed 原地替换，与自动压缩共用同一条生命周期语义。
	turnID := fmt.Sprintf("compact_%d", time.Now().UnixNano())
	sink := s.compactEventSink(sessionID)
	startedAt := time.Now().UnixMilli()
	emitCompactLifecycle(sink, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
		OperationID: turnID,
		Status:      types.ContextCompactingStarted,
		Trigger:     "manual",
		Phase:       "standalone_turn",
		Reason:      "user_requested",
		StartedAt:   startedAt,
	})
	// 手动压缩由宿主直接调用，ctx 可能没有会话身份；注入后
	// plan_file_reference 回注才能定位当前会话的已批准方案文件。
	projected, boundary, err := compactor.CompactNow(tools.ContextWithSession(ctx, sessionID), history, instructions)
	if err != nil {
		emitCompactLifecycle(sink, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
			OperationID: turnID,
			Status:      types.ContextCompactingFailed,
			Trigger:     "manual",
			Phase:       "standalone_turn",
			Reason:      "user_requested",
			StartedAt:   startedAt,
			EndedAt:     time.Now().UnixMilli(),
			Error:       err.Error(),
		})
		return CompactResult{}, fmt.Errorf("压缩失败：%w", err)
	}
	if boundary == nil {
		emitCompactLifecycle(sink, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
			OperationID: turnID,
			Status:      types.ContextCompactingSkipped,
			Trigger:     "manual",
			Phase:       "standalone_turn",
			Reason:      "not_enough_messages",
			StartedAt:   startedAt,
			EndedAt:     time.Now().UnixMilli(),
		})
		return CompactResult{}, errors.New("历史太短，无需压缩")
	}
	// 投影里的历史摘要必须带 CompactSummary 标记（由 TurnLoop 的
	// corecontext.CompactWithSummary 保证）：标记缺失会让 TurnLoop 把摘要
	// 当成系统提示词，压缩之后基础提示词与记忆索引永久停止注入。
	// 这里只做契约校验，不猜测改写——投影形态是内核的职责。
	fail := func(err error) (CompactResult, error) {
		emitCompactLifecycle(sink, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
			OperationID: turnID,
			Status:      types.ContextCompactingFailed,
			Trigger:     "manual",
			Phase:       "standalone_turn",
			Reason:      "user_requested",
			StartedAt:   startedAt,
			EndedAt:     time.Now().UnixMilli(),
			Error:       err.Error(),
		})
		return CompactResult{}, err
	}
	if !hasMarkedCompactSummary(projected) {
		return fail(errors.New("压缩结果缺少摘要标记，已放弃本次压缩"))
	}
	sess.ActiveContext = projected
	sess.CompactBoundary = boundary
	// 投影变了，上一轮的分类占用不再代表新上下文；下一轮重新计算。
	sess.LastBreakdown = nil
	if s.deps.Store != nil {
		if err := s.deps.Store.SaveSession(sess); err != nil {
			return fail(fmt.Errorf("save compacted session %q: %w", sessionID, err))
		}
	}
	if resetter, ok := runner.(interface{ ResetContextAnnouncements() }); ok {
		resetter.ResetContextAnnouncements()
	}
	emitCompactLifecycle(sink, turnID, types.EventContextCompacting, types.ContextCompactingPayload{
		OperationID: turnID,
		Status:      types.ContextCompactingCompleted,
		Trigger:     "manual",
		Phase:       "standalone_turn",
		Reason:      "user_requested",
		PreTokens:   boundary.PreTokens,
		PostTokens:  boundary.PostTokens,
		BoundaryID:  boundary.ID,
		StartedAt:   startedAt,
		EndedAt:     time.Now().UnixMilli(),
	})
	// 兼容事件：现有 UI/Web 的「已压缩」提示与水位回落都消费它。
	emitCompactLifecycle(sink, turnID, types.EventContextCompacted, types.ContextCompactedPayload{
		Trigger:    boundary.Trigger,
		PreTokens:  boundary.PreTokens,
		PostTokens: boundary.PostTokens,
	})
	return CompactResult{
		SessionID:     sessionID,
		PreTokens:     boundary.PreTokens,
		PostTokens:    boundary.PostTokens,
		Trigger:       boundary.Trigger,
		ActiveContext: projected,
		Boundary:      boundary,
	}, nil
}

// compactEventSink 构造手动压缩的事件出口：hub 入环（远端订阅）+
// 宿主 OnEvent 快路径（桌面直渲染），与 runTurn 的 sink 同一套语义。
func (s *Service) compactEventSink(sessionID string) *types.SeqSink {
	onEvent := s.hub.emit
	if s.deps.OnEvent != nil {
		host := s.deps.OnEvent
		onEvent = func(ev types.TurnEvent) {
			s.hub.emit(ev)
			host(ev)
		}
	}
	return &types.SeqSink{SessionID: sessionID, OnEvent: onEvent}
}

// emitCompactLifecycle 发一条压缩生命周期事件（context.compacting 或兼容的
// context.compacted）。payload 序列化失败时静默丢弃：事件是观测面，
// 不能因为 UI 负载序列化失败而中断压缩本身。
func emitCompactLifecycle(sink *types.SeqSink, turnID string, kind types.EventKind, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	sink.Emit(types.TurnEvent{TurnID: turnID, Kind: kind, Payload: raw})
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

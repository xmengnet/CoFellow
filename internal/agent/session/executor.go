package session

import (
	"context"
	"errors"
	"fmt"

	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
)

// TurnExecutionInput 描述一次轮次执行的完整输入。
type TurnExecutionInput struct {
	Runner       TurnRunner
	Repo         SessionRepo
	Record       *SessionRecord
	Content      types.ModelMessageContent
	History      []types.ModelMessage
	AutomationID string
	OffPeakID    string
}

// ExecuteTurn 在当前 Seat 上执行一轮完整交互，由 Seat 作为唯一编排者与持久化写者：
//  1. 状态流转与身份注入（注入 tools.ContextWithSession）；
//  2. 调度底层 TurnRunner 执行模型/工具循环；
//  3. 按照不变量规则执行收尾（先落盘后记用量、中断半轮保护、追加中断标记）；
//  4. 触发 FinishTurnWith 完成落盘与用量持久化；
//  5. 返回 TurnOutcome 与错误。
//
// 任何 Adapter（桌面 UI、CLI、Telegram/飞书 Bot、手机远控）均统一调用此入口，
// 不再各自编写协程调度、取消、落盘与中断逻辑。
func (s *Seat) ExecuteTurn(
	ctx context.Context,
	in TurnExecutionInput,
) (TurnOutcome, error) {
	if s == nil {
		return TurnOutcome{}, fmt.Errorf("execute turn on nil seat")
	}
	if in.Runner == nil {
		return TurnOutcome{}, fmt.Errorf("execute turn without runner on seat %q", s.sessionID)
	}

	s.SetActiveRunner(in.Runner)
	defer s.SetActiveRunner(nil)

	// 注入会话与后台执行身份进工具执行上下文（定时任务回投、防递归工具隔离等均依赖 ctx）
	ctx = tools.ContextWithSession(ctx, s.sessionID)
	if in.AutomationID != "" {
		ctx = tools.ContextWithAutomationID(ctx, in.AutomationID)
	}
	if in.OffPeakID != "" {
		ctx = tools.ContextWithOffPeakID(ctx, in.OffPeakID)
	}

	s.mu.Lock()
	turnID := s.turnID
	s.mu.Unlock()

	// 轮次身份由 seat 注入：TurnLoop 的 turn.started/finished 必须与
	// SubmitResult.TurnID、落盘用量用同一个 id（此前两处各自生成，事件对不上号）。
	ctx = types.ContextWithTurnID(ctx, turnID)

	// 准备会话历史
	history := in.History
	if history == nil && in.Record != nil {
		history = in.Record.Messages
	}

	// 调度底层执行循环
	newHistory, err := in.Runner.ExecuteTurnWithContent(ctx, in.Content, history)

	status := types.TurnUsageCompleted
	if err != nil {
		status = types.TurnUsageError
		if errors.Is(err, context.Canceled) || isInterruptErr(err) {
			status = types.TurnUsageCancelled
		}
	}

	out := TurnOutcome{
		SessionID:        s.sessionID,
		TurnID:           turnID,
		History:          newHistory,
		Added:            in.Runner.TurnAddedMessages(),
		CompactBoundary:  in.Runner.TurnCompactBoundary(),
		Err:              err,
		Detail:           in.Runner.LastTurnDetail(status),
		Breakdown:        in.Runner.LastContextBreakdown(),
		LastPromptTokens: in.Runner.LastPromptTokens(),
	}
	// 退出原因在落盘前写进明细：FinishTurnWith 里的 RecordTurnUsage 是
	// 这份记录唯一的持久化机会，事后再补就丢了一次写入。
	ApplyTurnError(&out.Detail, err)

	// 统一走 Seat 收尾：先写回会话、再落盘、再追加用量、最后置 Idle
	s.FinishTurnWith(out, in.Record, in.Repo)

	return out, err
}

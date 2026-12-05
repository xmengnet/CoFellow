package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/tools"
)

// sessionLog 记录轮次收尾的关键事实（取消来源、异常收尾）。
// 与 core.loop 的日志分开命名模块，便于按层排查。
var sessionLog = logging.New("agent.session")

// TurnExecutionInput 描述一次轮次执行的完整输入。
type TurnExecutionInput struct {
	Runner       TurnRunner
	Repo         SessionRepo
	Record       *SessionRecord
	Content      types.ModelMessageContent
	History      []types.ModelMessage
	AutomationID string
	OffPeakID    string
	// CheckpointInterval 是轮次进行中的中途落盘间隔；<= 0 时关闭。
	//
	// 有它，进程被强杀时只丢最近一个间隔内的输出；没有它，整轮输出只在
	// 收尾时落盘，异常退出即整轮丢失（见 checkpoint.go 的说明）。
	CheckpointInterval time.Duration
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

	// 写前镜像通道：配置了接收器时，写文件工具会把原内容存起来供轮次撤销。
	s.mu.Lock()
	sink := s.preImages
	s.mu.Unlock()
	if sink != nil {
		ctx = tools.WithPreImageSink(ctx, sink)
	}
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

	// 中途检查点：轮次进行中周期性把已产生的稳定前缀落盘。
	// 必须在 FinishTurnWith 之前停掉并等在途写入结束，否则检查点可能
	// 在终态覆盖写之后又写回一份不含 InterruptNotice 的旧快照。
	stopCheckpoint, waitCheckpoint := checkpointLoop(in.CheckpointInterval, in.Record, in.Runner, in.Repo)

	// 调度底层执行循环
	newHistory, err := in.Runner.ExecuteTurnWithContent(ctx, in.Content, history)

	stopCheckpoint()
	waitCheckpoint()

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
	// 取消来源（谁触发了打断）经 WithCancelCause 随 ctx 传来：
	// seat.InterruptWithReason / StopTurnWithReason 登记的来源标记在这里取出落盘。
	// context.Cause 在无标记取消时返回 context.Canceled 本身——排除它，
	// 没有显式标记时保持空串，不把「context canceled」伪造成来源。
	if status == types.TurnUsageCancelled {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			out.Detail.InterruptReason = cause.Error()
		}
		// 没有显式来源的取消是最难排查的一类：工具结果里只剩一句
		// 「interrupted by user」，但用户可能根本没按停止。
		// 这里落一条 warn，把「哪一轮、跑到第几步、ctx 怎么说」固定下来，
		// 下次再出现时不必靠推测。
		if out.Detail.InterruptReason == "" {
			sessionLog.Log(logging.LevelWarn, "turn.cancelled.unattributed",
				"Turn cancelled without an explicit interrupt reason", err, logging.Fields{
					SessionID: s.sessionID,
					TurnID:    turnID,
					Status:    "cancelled",
					Context: map[string]any{
						"steps":  len(out.Detail.Steps),
						"ctxErr": ctxErrText(ctx),
					},
				})
		}
	}

	// 统一走 Seat 收尾：先写回会话、再落盘、再追加用量、最后置 Idle
	s.FinishTurnWith(out, in.Record, in.Repo)

	return out, err
}

// ctxErrText 返回 ctx 的错误文案，未取消时为空串。
// 取消来源缺失时它是唯一能说明「ctx 到底有没有被取消」的证据。
func ctxErrText(ctx context.Context) string {
	if err := ctx.Err(); err != nil {
		return err.Error()
	}
	return ""
}

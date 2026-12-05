package service

import (
	"context"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
)

// shutdown.go：应用退出前的轮次收尾。
//
// 为什么需要它：用户点「退出」时进程会立刻结束，而在跑的轮次只有一个落盘点
// ——收尾的 FinishTurnWith。没有这一步，本轮输出要么靠中途检查点保住个大概
// （最多 10 秒前的），要么整轮丢掉，用户重启后看到「问了但没有任何回答」。
//
// 语义：
//   - 只发 Interrupt（与 UI 的停止按钮同一路径）：TurnLoop 收到 ctx 取消后会
//     返回已产生的历史 + ErrInterrupted，seat 照常落盘半轮并追加中断标记；
//   - 主动暂停队列：退出过程中不能再续发下一条排队提交，否则刚停一轮又起一轮；
//   - 轮询等 seat 回到 idle 而不是等固定时长：正常情况几十毫秒就结束，
//     只有工具卡在网络请求里才会用满超时。

// ShutdownTurns 中断全部在跑的轮次并等待它们落盘，直到 ctx 结束。
//
// 返回是否在 ctx 结束前全部收敛。调用方（进程退出路径）不应因为 false 而重试：
// 已发出的取消信号会在轮次自己的 goroutine 里继续走完收尾。
func (s *Service) ShutdownTurns(ctx context.Context) bool {
	if s == nil || s.deps.Seats == nil {
		return true
	}
	running := make([]*agentsession.Seat, 0, s.deps.Seats.RunningCount())
	for _, id := range s.deps.Seats.SessionIDs() {
		seat := s.deps.Seats.Get(id)
		if seat == nil || seat.State() != agentsession.SeatRunning {
			continue
		}
		// 先暂停队列再取消：与 StopTurn 同一顺序，避免收尾的续发抢跑。
		seat.Pause()
		running = append(running, seat)
	}
	if len(running) == 0 {
		return true
	}
	for _, seat := range running {
		seat.InterruptWithReason(agentsession.InterruptReasonShutdown)
	}

	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		allIdle := true
		for _, seat := range running {
			if seat.State() == agentsession.SeatRunning {
				allIdle = false
				break
			}
		}
		if allIdle {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
}

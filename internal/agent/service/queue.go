package service

// queue.go：输入队列的用户操作（删除/立即发送/重排/原位编辑冻结）。
//
// 队列的权威顺序在 SessionSeat；本文件只把 UI 的 ClientRef 映射回提交记录，
// 再调用 seam 上的原子操作。任何操作都不复制队列状态到 adapter，避免桌面、
// 手机与本地宿主各维护一套顺序（kernel-ui-decoupling-spec.md §10.3）。

import (
	"context"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
)

// QueuedSubmission 是队列项的内核快照（只读）。
type QueuedSubmission struct {
	SubmissionID string
	ClientRef    string
	SessionID    string
	DisplayText  string
	// Channel 是输入通道（desktop/web/mobile/…），回答「从哪个入口来的」。
	Channel string
	// Origin 是结构化来源；nil 表示本机用户亲手输入。
	Origin      *types.MessageOrigin
	SubmittedAt time.Time
	Content     types.ModelMessageContent
	// Held 表示该项正被某个 composer 原位编辑冻结。
	Held bool
}

// Queued 返回指定会话的排队项快照（按发送顺序）。
//
// 快照只用于展示与其他端的对账；真正的顺序与冻结状态仍在 seat，
// 调用方不得据此自行重排后再假设内核已经接受。
func (s *Service) Queued(sessionID string) []QueuedSubmission {
	if sessionID == "" {
		return nil
	}
	seat := s.deps.Seats.Get(sessionID)
	if seat == nil {
		return nil
	}
	subs := seat.Queued()
	if len(subs) == 0 {
		return nil
	}
	out := make([]QueuedSubmission, 0, len(subs))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, in := range subs {
		rec := s.recs[in.Ref]
		if rec == nil {
			continue
		}
		out = append(out, QueuedSubmission{
			SubmissionID: rec.id,
			ClientRef:    rec.in.ClientRef,
			SessionID:    rec.in.SessionID,
			DisplayText:  rec.in.DisplayText,
			Channel:      rec.in.Channel,
			Origin:       rec.in.Origin,
			SubmittedAt:  in.SubmittedAt,
			Content:      rec.in.Content,
			Held:         seat.QueueHeld(rec.id),
		})
	}
	return out
}

// QueueHeld 报告某条排队项是否被冻结（正在原位编辑）。
func (s *Service) QueueHeld(clientRef string) bool {
	rec := s.queuedRecord(clientRef)
	if rec == nil {
		return false
	}
	seat := s.deps.Seats.Get(rec.in.SessionID)
	return seat != nil && seat.QueueHeld(rec.id)
}

// StopTurn 停止当前轮。pauseQueue 由调用方按「本端是否还有可见的排队项」决定：
// 内核队列可能包含其他端（手机）的提交，那些项在本端没有面板可展示，
// 盲目暂停会让用户找不到恢复入口。
// reason 是取消来源的可读标记，落盘到 TurnUsageRecord.InterruptReason 供事后排查。
func (s *Service) StopTurn(sessionID string, pauseQueue bool) bool {
	return s.StopTurnWithReason(sessionID, pauseQueue, "")
}

// StopTurnWithReason 同 StopTurn，并登记取消来源（落盘到
// TurnUsageRecord.InterruptReason，供事后排查「被谁中断」）。
func (s *Service) StopTurnWithReason(sessionID string, pauseQueue bool, reason string) bool {
	if sessionID == "" {
		return false
	}
	seat := s.deps.Seats.Get(sessionID)
	if seat == nil {
		return false
	}
	// 先暂停再发取消信号：否则当前轮收尾的续发可能抢在 Pause 之前起跑下一项。
	if pauseQueue && seat.QueueLen() > 0 {
		seat.Pause()
	}
	seat.InterruptWithReason(reason)
	return true
}

// ResumeQueue 恢复被 Stop 暂停的队列，并立即续发队首。
func (s *Service) ResumeQueue(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	seat := s.deps.Seats.Get(sessionID)
	if seat == nil {
		return false
	}
	seat.Resume()
	s.kickDrain(seat)
	return true
}

// QueuePaused 报告指定会话的队列是否被 Stop 暂停。
func (s *Service) QueuePaused(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	seat := s.deps.Seats.Get(sessionID)
	return seat != nil && seat.Paused()
}

// SendQueuedNow 立即发送一条排队项：先把它提到队首，再打断当前轮。
// 当前轮收尾后的自动续发会消费它；会话恰好空闲时直接起跑。
// 冻结项（正在编辑）不满足条件，返回 false。
// 队列若处于 Stop 暂停态，立即发送会先恢复队列（用户的动作优先于暂停）。
func (s *Service) SendQueuedNow(clientRef string) bool {
	rec := s.queuedRecord(clientRef)
	if rec == nil {
		return false
	}
	seat := s.deps.Seats.Get(rec.in.SessionID)
	if seat == nil {
		return false
	}
	seat.Resume()
	if !seat.PromoteQueued(rec.id) {
		return false
	}
	if seat.State() == agentsession.SeatRunning {
		// 打断只是发取消信号；收尾与续发由 runTurn 统一负责。
		_ = seat.InterruptWithReason(agentsession.InterruptReasonSendQueuedNow)
		return true
	}
	return s.kickDrain(seat)
}

// MoveQueued 把 clientRef 移到 beforeClientRef 之前；beforeClientRef 为空 = 队尾。
func (s *Service) MoveQueued(clientRef, beforeClientRef string) bool {
	rec := s.queuedRecord(clientRef)
	if rec == nil {
		return false
	}
	beforeID := ""
	if beforeClientRef != "" {
		before := s.queuedRecord(beforeClientRef)
		if before == nil || before.in.SessionID != rec.in.SessionID || before.id == rec.id {
			return false
		}
		beforeID = before.id
	}
	seat := s.deps.Seats.Get(rec.in.SessionID)
	return seat != nil && seat.MoveQueued(rec.id, beforeID)
}

// HoldQueued 冻结一条排队项（composer 进入原位编辑）。
func (s *Service) HoldQueued(clientRef string) bool {
	rec := s.queuedRecord(clientRef)
	if rec == nil {
		return false
	}
	seat := s.deps.Seats.Get(rec.in.SessionID)
	return seat != nil && seat.HoldQueued(rec.id)
}

// ReleaseQueued 解除冻结（取消编辑）。若解冻后会话空闲，立即续发队首。
func (s *Service) ReleaseQueued(clientRef string) bool {
	rec := s.queuedRecord(clientRef)
	if rec == nil {
		return false
	}
	seat := s.deps.Seats.Get(rec.in.SessionID)
	if seat == nil || !seat.ReleaseQueued(rec.id) {
		return false
	}
	s.kickDrain(seat)
	return true
}

// EditQueued 原位替换冻结项的正文与展示文本，然后解锁并续发。
//
// 必须先用 HoldQueued 冻结：更新 rec.in 与 seat 队列项之间不能让自动续发
// 提前起跑，否则模型会读到新旧之间的混合内容。
func (s *Service) EditQueued(clientRef string, content types.ModelMessageContent, displayText string) bool {
	rec := s.queuedRecord(clientRef)
	if rec == nil {
		return false
	}
	seat := s.deps.Seats.Get(rec.in.SessionID)
	if seat == nil || !seat.QueueHeld(rec.id) {
		return false
	}
	// 先改提交记录（执行侧读 rec.in），再改 seat 队列项；期间项保持冻结，
	// 不可能被 NextQueued 取走。
	s.mu.Lock()
	rec.in.Content = content
	rec.in.DisplayText = displayText
	s.mu.Unlock()
	if !seat.UpdateQueued(rec.id, content, displayText) {
		return false
	}
	seat.ReleaseQueued(rec.id)
	s.kickDrain(seat)
	return true
}

// queuedRecord 按 ClientRef 找尚未起跑的提交记录。
func (s *Service) queuedRecord(clientRef string) *submissionRecord {
	if clientRef == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.recs {
		if rec.in.ClientRef == clientRef && rec.turnID == "" {
			return rec
		}
	}
	return nil
}

// kickDrain 在会话空闲时消费队首。与 runTurn 的收尾续发共用 drainMu，
// 保证 OnFinished 跑完之前不会起跑下一轮。
func (s *Service) kickDrain(seat *agentsession.Seat) bool {
	if seat == nil {
		return false
	}
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	if seat.State() != agentsession.SeatIdle || seat.Compacting() {
		return false
	}
	next, turnID, ok := seat.NextQueued()
	if !ok {
		return false
	}
	rec := s.recByRef(next.Ref)
	if rec == nil {
		// 队列项没有对应记录（已被回收）：把 seat 放回 idle，避免卡死。
		seat.FinishTurn(turnID)
		return false
	}
	s.start(context.Background(), rec, seat, turnID)
	return true
}

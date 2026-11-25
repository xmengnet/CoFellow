package service

// submit.go：提交编排——准入排队、轮次执行、收尾与队列续发
// （kernel-ui-decoupling-spec.md §10.3）。
//
// 这里是「一次 Agent 轮次」的唯一编排入口：adapter 只组装 Submission 并消费事件，
// 不再各自写协程调度、取消、落盘与中断逻辑（那正是解耦前的三套/四套实现）。

import (
	"context"
	"fmt"
	"time"

	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/core/types"
	sessionstore "zcode-go/internal/session"
)

// Submission 一条待执行的用户输入。
type Submission struct {
	// SessionID 目标会话。必填。
	SessionID string
	// Content 用户输入内容（可带附件块）。
	Content types.ModelMessageContent
	// DisplayText 用于历史与标题回显，可为空（纯附件提交）。
	DisplayText string
	// Origin 来源："desktop" | "cli" | "mobile" | "bot:telegram" 等。
	Origin string
	// Delivery busy 时的投递策略：Queue（排队续发）| StartNow（打断后立即开始）。
	// 空值按 Queue 处理（桌面/手机默认）。
	Delivery agentsession.Delivery
	// IdempotencyKey 平台重投去重：同一 key 重复提交只产生一轮、返回同一结果。
	// Bot（Telegram/飞书）必须设置；本地 UI 可留空。
	IdempotencyKey string
	// ClientRef 是 adapter 的关联引用（不透明）：随 OnStarted/OnFinished 原样带回，
	// UI 用它把展示数据（附件缩略图、消息项）挂到提交上，不按内容猜。
	ClientRef string
}

// SubmitResult 描述提交去向。
type SubmitResult struct {
	SubmissionID string
	// TurnID 起跑时的轮次 ID；排队中为空，起跑后由 turn.started 事件带回。
	TurnID string
	// Queued=true 表示本轮会话正忙，已排队等本轮结束后自动续发。
	Queued bool
}

// TurnDone 一次轮次的最终结果（Execute 的返回值）。
type TurnDone struct {
	Outcome agentsession.TurnOutcome
	Err     error
	// HistoryBefore 是本轮开始前的历史（含本轮用户消息），
	// adapter 做 SourceIndex 对齐（系统提示词插入位移）时用它判定「此前有无 system」。
	HistoryBefore []types.ModelMessage
	// HistoryAfter 是收尾定稿后的历史（中断轮含 InterruptNotice）。
	// adapter 同步会话视图用它，不能用 Outcome.History（缺收尾追加的标记）。
	HistoryAfter []types.ModelMessage
}

// submissionRecord 一条提交的生命周期记录。
type submissionRecord struct {
	id     string
	in     Submission
	done   chan TurnDone
	turnID string
}

// Submit 异步提交：准入后立即返回。空闲直接起跑（结果经事件流出）；
// 正忙按 Delivery 排队或打断。同一 IdempotencyKey 重复提交只产生一轮。
//
// 轮次**不**随调用方 ctx 取消（调用方已经返回了）：要停止用 Interrupt。
func (s *Service) Submit(_ context.Context, in Submission) (SubmitResult, error) {
	rec, started, err := s.admit(context.Background(), in)
	if err != nil {
		return SubmitResult{}, err
	}
	res := SubmitResult{SubmissionID: rec.id, Queued: !started}
	if started {
		res.TurnID = rec.turnID
	}
	return res, nil
}

// Execute 同步执行：等待本轮完成后返回结果（排队的提交等它真正跑完）。
// CLI 与测试用；UI/Bot 用 Submit + 事件。
func (s *Service) Execute(ctx context.Context, in Submission) (TurnDone, error) {
	rec, _, err := s.admit(ctx, in)
	if err != nil {
		return TurnDone{}, err
	}
	select {
	case done := <-rec.done:
		return done, nil
	case <-ctx.Done():
		return TurnDone{}, ctx.Err()
	}
}

// admit 做准入决策：幂等去重 → StartNow 打断 → seat 排队/起跑。
// 返回记录与「是否已起跑」。
func (s *Service) admit(ctx context.Context, in Submission) (*submissionRecord, bool, error) {
	if in.SessionID == "" {
		return nil, false, fmt.Errorf("submission has no session id")
	}
	if s.deps.Runners == nil {
		return nil, false, fmt.Errorf("service has no runner factory")
	}

	s.mu.Lock()
	// 幂等：同一 key 的重投拿回原记录，不产生第二轮。
	if in.IdempotencyKey != "" {
		if oldID, ok := s.idem[in.SessionID+"\x00"+in.IdempotencyKey]; ok {
			if old, exists := s.recs[oldID]; exists {
				s.mu.Unlock()
				return old, old.turnID != "", nil
			}
		}
	}
	rec := &submissionRecord{
		id:   fmt.Sprintf("sub_%d", time.Now().UnixNano()),
		in:   in,
		done: make(chan TurnDone, 1),
	}
	s.recs[rec.id] = rec
	if in.IdempotencyKey != "" {
		s.idem[in.SessionID+"\x00"+in.IdempotencyKey] = rec.id
	}
	s.mu.Unlock()

	seat, serr := s.deps.Seats.Seat(in.SessionID) // 取或建
	if serr != nil {
		s.forget(rec.id)
		return nil, false, fmt.Errorf("seat for session %q: %w", in.SessionID, serr)
	}

	// StartNow：打断当前轮再排队。打断不是错误终态——ExecuteTurn 的收尾把
	// 取消记为 cancelled + interruptNotice（半轮保留），随后队首立即续发。
	// 对 seat 永远按 Queue 提交：排队后的续发由 runTurn 的收尾负责。
	if in.Delivery == agentsession.DeliveryStartNow {
		_ = seat.Interrupt()
	}
	turnID, serr := seat.Submit(agentsession.Submission{
		SessionID:   in.SessionID,
		Content:     in.Content,
		DisplayText: in.DisplayText,
		Origin:      in.Origin,
		Delivery:    agentsession.DeliveryQueue,
		SubmittedAt: time.Now(),
		Ref:         rec.id,
	})
	if serr != nil {
		s.forget(rec.id)
		return nil, false, serr
	}
	if turnID == "" {
		// 会话正忙：已入队，等本轮收尾后续发。
		return rec, false, nil
	}
	s.start(ctx, rec, seat, turnID)
	return rec, true, nil
}

// start 起跑一条提交（在执行协程里跑 runTurn）。
//
// 取消登记（seat.SetCancel）必须在起跑**之前**同步完成：Submit 返回后调用方
// （StopCurrentTurn 等）可能立即取消，cancel 未登记会让 Stop 变成空操作——
// 轮次跑满超时才结束，多步轮次直接挂死（K2.5 首轮实测缺陷）。
func (s *Service) start(parent context.Context, rec *submissionRecord, seat *agentsession.Seat, turnID string) {
	s.mu.Lock()
	rec.turnID = turnID
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(parent)
	seat.SetCancel(cancel)
	if s.deps.OnStarted != nil {
		s.deps.OnStarted(rec.in.SessionID, rec.in)
	}
	go s.runTurn(ctx, cancel, rec, seat, turnID)
}

// runTurn 执行一轮：装配 sink → 建 runner → seat.ExecuteTurn（含收尾落盘）→ 续发队首。
func (s *Service) runTurn(ctx context.Context, cancel context.CancelFunc, rec *submissionRecord, seat *agentsession.Seat, turnID string) {
	sessionID := rec.in.SessionID
	defer cancel()

	// 事件归属：sink 从 ctx 决定正文归属（P0 契约）。
	// 事件经 hub 入环 + 扇出（远端订阅），同时走 OnEvent 本地快路径（宿主直渲染）。
	onEvent := s.hub.emit
	if s.deps.OnEvent != nil {
		host := s.deps.OnEvent
		onEvent = func(ev types.TurnEvent) {
			s.hub.emit(ev)
			host(ev)
		}
	}
	turnSink := &types.SeqSink{SessionID: sessionID, OnEvent: onEvent}
	ctx = types.WithTurnSink(ctx, turnSink)

	outcome, historyBefore, historyAfter, err := s.runTurnOnce(ctx, rec, seat)
	done := TurnDone{Outcome: outcome, Err: err, HistoryBefore: historyBefore, HistoryAfter: historyAfter}
	// OnStarted/OnFinished 是本地宿主快路径（UI 消息定稿）；远端看事件流。
	// ExecuteTurn 正常路径会经 FinishTurnWith 收尾 seat；早返回
	// （runner 缺失等）没走到那一步，必须显式收——否则 seat 卡在 running，
	// IsStreaming 永真、排队项永不续发（K2.5 首轮实测缺陷）。
	seat.FinishTurn(turnID)

	// OnFinished 是本地宿主快路径（UI 消息定稿）；远端看 turn.finished 事件。
	if s.deps.OnFinished != nil {
		s.deps.OnFinished(sessionID, rec.in, done)
	}
	rec.done <- done
	s.forget(rec.id)

	// 队列续发：本会话还有排队的提交就接着跑（NextQueued 保证一次取一条，
	// Ref 把队列项映射回提交记录，不按内容猜）。
	if next, nextTurnID, ok := seat.NextQueued(); ok {
		if nextRec := s.recByRef(next.Ref); nextRec != nil {
			// 续发是**新的轮次**：不能沿用上一轮的 ctx——它的 cancel defer
			// 立即触发，会让续发轮瞬间取消（K2.5 首轮实测缺陷）。
			// 停止语义走 Interrupt，与「排队提交是独立轮次」一致。
			s.start(context.Background(), nextRec, seat, nextTurnID)
		}
	}
}

// runTurnOnce 装配执行依赖并跑一轮。拆出来是为了让 runTurn 的收尾顺序清晰。
// 返回结果、本轮开始前的历史（SourceIndex 对齐用）与错误。
func (s *Service) runTurnOnce(ctx context.Context, rec *submissionRecord, seat *agentsession.Seat) (agentsession.TurnOutcome, []types.ModelMessage, []types.ModelMessage, error) {
	sessionID := rec.in.SessionID

	// 用户消息在起跑时才进历史（与 UI 队列语义一致——排队中的输入不落盘，
	// 真正执行时才追加并保存）。幂等追加：草稿态会话的首条消息可能已被
	// 宿主写入（UI 的会话引导），按内容比较跳过重复。
	sess := s.loadSession(sessionID)
	if sess != nil {
		lastIsSame := len(sess.Messages) > 0 &&
			sess.Messages[len(sess.Messages)-1].Role == types.RoleUser &&
			types.EqualContent(sess.Messages[len(sess.Messages)-1].Content, rec.in.Content)
		if !lastIsSame {
			sess.Messages = append(sess.Messages, types.ModelMessage{
				Role:      types.RoleUser,
				Content:   rec.in.Content,
				CreatedAt: time.Now(),
			})
			if s.deps.Store != nil {
				_ = s.deps.Store.SaveSession(sess)
			}
		}
	}
	var historyBefore []types.ModelMessage
	if sess != nil {
		historyBefore = append([]types.ModelMessage(nil), sess.Messages...)
	}
	// 模型只应看到投影（压缩后 = summary + 保留段）；transcript 仍保持完整。
	// 旧会话没有投影时 ProjectActiveContext 会回退到 Messages，行为与改造前一致。
	var activeHistory []types.ModelMessage
	if sess != nil {
		activeHistory = sessionstore.ProjectActiveContext(sess)
	}

	workspacePath := ""
	if sess != nil {
		workspacePath = sess.WorkspacePath
	}
	runner := s.deps.Runners(sessionID, workspacePath)
	if runner == nil {
		return agentsession.TurnOutcome{}, historyBefore, nil, fmt.Errorf("runner factory returned nil for session %q", sessionID)
	}
	if s.deps.PrepareRunner != nil {
		s.deps.PrepareRunner(sess, runner)
	}

	rec2 := agentsession.RecordFromSession(sess)
	var repo agentsession.SessionRepo
	if s.deps.Store != nil {
		repo = agentsession.StoreRepo{Store: s.deps.Store}
	}

	outcome, err := seat.ExecuteTurn(ctx, agentsession.TurnExecutionInput{
		Runner:  runner,
		Repo:    repo,
		Record:  rec2,
		Content: rec.in.Content,
		History: activeHistory,
	})
	if rec2 != nil && sess != nil {
		rec2.ApplyTo(sess)
	}
	// HistoryAfter 是收尾定稿后的历史（中断轮含 InterruptNotice），
	// adapter 同步会话视图必须用它——Outcome.History 不含收尾追加的标记。
	var historyAfter []types.ModelMessage
	if sess != nil {
		historyAfter = sess.Messages
	} else {
		historyAfter = outcome.History
	}
	return outcome, historyBefore, historyAfter, err
}

// Interrupt 请求停止某会话的当前轮次。只发取消信号；
// 收尾（半轮落盘 + interruptNotice + cancelled 终态）由 ExecuteTurn 完成。
func (s *Service) Interrupt(sessionID string) error {
	seat := s.deps.Seats.Get(sessionID)
	if seat == nil {
		return fmt.Errorf("no seat for session %q", sessionID)
	}
	if !seat.Interrupt() {
		return fmt.Errorf("session %q has no running turn", sessionID)
	}
	return nil
}

// Steer 向目标会话注入实时引导指令（用户消息）。
// 仅当会话处于运行态且底层 runner 支持引导时成功，否则返回错误。
func (s *Service) Steer(sessionID string, content types.ModelMessageContent) error {
	if sessionID == "" {
		return fmt.Errorf("session id is required")
	}
	seat := s.deps.Seats.Get(sessionID)
	if seat == nil {
		return fmt.Errorf("no seat for session %q", sessionID)
	}
	return seat.Steer(content)
}

// CancelQueued 移除一条排队中的提交（按 ClientRef）。正在跑的轮次不受影响。
func (s *Service) CancelQueued(clientRef string) bool {
	if clientRef == "" {
		return false
	}
	s.mu.Lock()
	var target *submissionRecord
	for _, rec := range s.recs {
		if rec.in.ClientRef == clientRef && rec.turnID == "" {
			target = rec
			break
		}
	}
	s.mu.Unlock()
	if target == nil {
		return false
	}
	seat := s.deps.Seats.Get(target.in.SessionID)
	if seat == nil {
		return false
	}
	if !seat.RemoveQueued(target.id) {
		return false
	}
	s.forget(target.id)
	return true
}

// DropSession 回收一个会话的执行资源（会话被删除时调用）：
// 取消在跑轮次、丢弃排队提交、拒绝后续提交。
// 在跑轮次的收尾照常走（落盘半轮），只是不再续发队列。
func (s *Service) DropSession(sessionID string) {
	if seat := s.deps.Seats.Get(sessionID); seat != nil {
		_ = seat.Interrupt()
		seat.DrainQueue()
	}
	s.deps.Seats.Close(sessionID)
	s.mu.Lock()
	for id, rec := range s.recs {
		if rec.in.SessionID == sessionID {
			delete(s.recs, id)
		}
	}
	if s.memSessions != nil {
		delete(s.memSessions, sessionID)
	}
	s.mu.Unlock()
}

// Retry 重放最后一条用户输入：截断历史到最后一条用户消息（含）之前，再原样重发。
// 截断语义与 UI 的 retryLastTurn 一致，但写的是存储层历史，任何前端共用。
func (s *Service) Retry(ctx context.Context, sessionID string) (SubmitResult, error) {
	sess := s.loadSession(sessionID)
	if sess == nil {
		return SubmitResult{}, fmt.Errorf("session %q not found", sessionID)
	}
	idx := -1
	for i := len(sess.Messages) - 1; i >= 0; i-- {
		if sess.Messages[i].Role == types.RoleUser {
			idx = i
			break
		}
	}
	if idx < 0 {
		return SubmitResult{}, fmt.Errorf("session %q has no user message to retry", sessionID)
	}
	last := sess.Messages[idx]
	sess.Messages = sess.Messages[:idx:idx]
	if s.deps.Store != nil {
		_ = s.deps.Store.SaveSession(sess)
	}
	return s.Submit(ctx, Submission{
		SessionID:   sessionID,
		Content:     last.Content,
		DisplayText: last.Content.PlainText(),
		Origin:      "retry",
		Delivery:    agentsession.DeliveryQueue,
	})
}

// recByRef 按 Ref（= submissionRecord.id）取记录。
func (s *Service) recByRef(ref string) *submissionRecord {
	if ref == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recs[ref]
}

// forget 删除提交记录与幂等映射（完成/失败后清理）。
//
// 幂等窗口 = 记录存活期（排队/执行中）：Bot 平台的重投几乎都发生在
// 轮次结束前；完成很久之后的同 key 重投按新消息处理。
func (s *Service) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.recs[id]
	if !ok {
		return
	}
	delete(s.recs, id)
	if rec.in.IdempotencyKey != "" {
		delete(s.idem, rec.in.SessionID+"\x00"+rec.in.IdempotencyKey)
	}
}

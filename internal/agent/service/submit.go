package service

// submit.go：提交编排——准入排队、轮次执行、收尾与队列续发
// （kernel-ui-decoupling-spec.md §10.3）。
//
// 这里是「一次 Agent 轮次」的唯一编排入口：adapter 只组装 Submission 并消费事件，
// 不再各自写协程调度、取消、落盘与中断逻辑（那正是解耦前的三套/四套实现）。

import (
	"context"
	"fmt"
	"strings"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
)

// Submission 一条待执行的用户输入。
type Submission struct {
	// SessionID 目标会话。必填。
	SessionID string
	// Content 用户输入内容（可带附件块）。
	Content types.ModelMessageContent
	// DisplayText 用于历史与标题回显，可为空（纯附件提交）。
	DisplayText string
	// Channel 是输入进来的通道："desktop" | "cli" | "mobile" | "web" |
	// "bot:telegram" | "automation" | "offpeak" 等。
	//
	// 它回答「从哪个入口来的」，与 Origin 回答的「谁发的」是两件事：
	// 同一通道（desktop）既可能是用户亲手敲的，也可能是伙伴经工具注入的。
	Channel string
	// Origin 是本条提交的结构化来源；nil 表示本机用户亲手输入。
	// 由宿主在调用 Submit 前填写，模型与远端客户端都不能设置。
	Origin *types.MessageOrigin
	// Delivery busy 时的投递策略：Queue（排队续发）| StartNow（打断后立即开始）。
	// 空值按 Queue 处理（桌面/手机默认）。
	Delivery agentsession.Delivery
	// IdempotencyKey 平台重投去重：同一 key 重复提交只产生一轮、返回同一结果。
	// Bot（Telegram/飞书）必须设置；本地 UI 可留空。
	IdempotencyKey string
	// ClientRef 是 adapter 的关联引用（不透明）：随 OnStarted/OnFinished 原样带回，
	// UI 用它把展示数据（附件缩略图、消息项）挂到提交上，不按内容猜。
	ClientRef string
	// AutomationID / OffPeakID 标记该提交由后台定时或闲时任务派发。
	AutomationID string
	OffPeakID    string
	// RunnerOverride 允许自动化轮次提供隔离好工作区/固定模型/禁用工具面的专属 runner。
	RunnerOverride agentsession.TurnRunner
	// Synthetic 表示这条提交由内核生成（后台子代理完成唤醒），不是用户输入。
	// 它的 Content 在起跑时由待投递通知填充，UI 不渲染用户气泡。
	Synthetic bool
}

// SubmitResult 描述提交去向。
type SubmitResult struct {
	SubmissionID string
	// TurnID 起跑时的轮次 ID；排队中为空，起跑后由 turn.started 事件带回。
	TurnID string
	// Queued=true 表示本轮会话正忙，已排队等本轮结束后自动续发。
	Queued bool
	// Duplicate=true 表示该 IdempotencyKey 已处理过（含进程重启前），
	// 本次没有产生新提交。Bot adapter 据此跳过二次回复。
	Duplicate bool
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
	// TurnStartMessageID 是本轮用户提问在 transcript 里的消息 ID。
	//
	// 为什么内核要给这个：adapter 需要「本轮提问是哪一条」来定位重试/编辑的
	// 起点，而它手上只有两套长度不同的历史（HistoryBefore 含系统提示词与
	// synthetic 公告，transcript 不含）。历史上 UI 自己按下标推算，一旦算偏
	// 就会让编辑/重试定位到错误消息或直接失败（「改完发不出去，切会话又好了」）。
	// 由内核在追加提问的那一刻定下 ID，UI 按 ID 定位，两套视图怎么变都不会错。
	// 合成轮次（Synthetic）为空：它没有用户提问。
	TurnStartMessageID string
	// Duplicate=true 表示命中幂等记录，没有本轮结果（Outcome/History 为零值）。
	Duplicate bool
}

// submissionRecord 一条提交的生命周期记录。
type submissionRecord struct {
	id     string
	in     Submission
	done   chan TurnDone
	turnID string
	// duplicate 标记「命中持久幂等记录」的合成记录：没有执行，done 已预填。
	duplicate bool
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
	res := SubmitResult{
		SubmissionID: rec.id,
		Queued:       !started && !rec.duplicate,
		Duplicate:    rec.duplicate,
	}
	// 排队提交的 turnID 可能正被上一轮收尾的续发协程写入：此时不读，
	// 起跑后由 turn.started 事件带回（Submit 的既有语义）。
	if started || rec.duplicate {
		s.mu.Lock()
		res.TurnID = rec.turnID
		s.mu.Unlock()
	}
	return res, nil
}

// WakeWithSubagentNotifications 在父会话空闲时起一个合成轮次，把后台任务
// （子代理 / 后台 bash）的完成通知送回模型。
//
// 只负责「空闲唤醒」：父会话正在跑或已有排队项时不额外插一轮——通知会由
// TurnLoop 的 BackgroundTasks 在下一次模型步前取走，或在轮次收尾后再次尝试唤醒。
func (s *Service) WakeWithSubagentNotifications(sessionID string) {
	if sessionID == "" {
		return
	}

	s.mu.Lock()
	src := s.bgWakeSource
	if src == nil || s.wakeQueued[sessionID] || !src.HasPendingBackgroundNotifications(sessionID) {
		s.mu.Unlock()
		return
	}
	s.wakeQueued[sessionID] = true
	s.mu.Unlock()

	seat := s.deps.Seats.Get(sessionID)
	if seat != nil && (seat.State() != agentsession.SeatIdle || seat.QueueLen() > 0) {
		// 父会话还有活：把通知留给正在跑/排队的轮次，不争抢轮次边界。
		s.clearWakeQueued(sessionID)
		return
	}

	_, err := s.Submit(context.Background(), Submission{
		SessionID: sessionID,
		Channel:   "subagent",
		Delivery:  agentsession.DeliveryQueue,
		Synthetic: true,
	})
	if err != nil {
		s.clearWakeQueued(sessionID)
	}
}

// drainSubagentNotes 取走后台任务（子代理 / 后台 bash）的完成通知
// （合成轮次起跑时调用）。
func (s *Service) drainSubagentNotes(sessionID string) []string {
	s.mu.Lock()
	src := s.bgWakeSource
	s.mu.Unlock()
	if src == nil {
		return nil
	}
	return src.DrainBackgroundNotifications(sessionID, "")
}

// clearWakeQueued 清除会话的唤醒占位，允许下一条通知再触发一次唤醒。
func (s *Service) clearWakeQueued(sessionID string) {
	s.mu.Lock()
	delete(s.wakeQueued, sessionID)
	s.mu.Unlock()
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

// ExecuteCancellable 同步执行并在 ctx 取消时主动移出排队或打断正在运行的当前提交，
// 等待其安全收尾落盘后再返回，供自动化/闲时调度器在超时或停机时收敛 goroutine。
func (s *Service) ExecuteCancellable(ctx context.Context, in Submission) (TurnDone, error) {
	rec, _, err := s.admit(ctx, in)
	if err != nil {
		return TurnDone{}, err
	}
	select {
	case done := <-rec.done:
		return done, nil
	case <-ctx.Done():
		s.mu.Lock()
		turnID := rec.turnID
		s.mu.Unlock()

		seat := s.deps.Seats.Get(in.SessionID)
		if turnID == "" {
			if seat != nil && seat.RemoveQueued(rec.id) {
				s.forget(rec.id)
				return TurnDone{}, ctx.Err()
			}
			// 可能刚好出队起跑，重读一次 turnID
			s.mu.Lock()
			turnID = rec.turnID
			s.mu.Unlock()
		}
		if seat != nil && turnID != "" && seat.TurnID() == turnID {
			_ = seat.InterruptWithReason(agentsession.InterruptReasonWaitCaller)
		}
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case done := <-rec.done:
			if done.Err == nil {
				return done, ctx.Err()
			}
			return done, done.Err
		case <-timer.C:
			return TurnDone{}, ctx.Err()
		}
	}
}

// admit 做准入决策：幂等去重 → StartNow 打断 → seat 排队/起跑。
// 返回记录与「是否已起跑」。
func (s *Service) admit(ctx context.Context, in Submission) (*submissionRecord, bool, error) {
	if in.SessionID == "" {
		return nil, false, fmt.Errorf("submission has no session id")
	}
	if s.deps.Runners == nil && in.RunnerOverride == nil {
		return nil, false, fmt.Errorf("service has no runner factory")
	}

	// 幂等快路径：同一 key 的排队/执行中提交拿回原记录，不产生第二轮。
	// 慢路径（内存没有）再查持久表：覆盖进程重启后的平台重投。
	idemKey := ""
	if in.IdempotencyKey != "" {
		idemKey = in.SessionID + "\x00" + in.IdempotencyKey
	}
	if idemKey != "" {
		s.mu.Lock()
		old, started, ok := s.memoryIdempotentLocked(idemKey)
		s.mu.Unlock()
		if ok {
			return old, started, nil
		}
		if dup := s.persistedIdempotent(in); dup != nil {
			return dup, false, nil
		}
	}

	s.mu.Lock()
	// 复查：查库期间可能有并发同 key 提交抢先建了记录。
	if idemKey != "" {
		if old, started, ok := s.memoryIdempotentLocked(idemKey); ok {
			s.mu.Unlock()
			return old, started, nil
		}
	}
	recID := fmt.Sprintf("sub_%d", time.Now().UnixNano())
	// ClientRef 是队列操作的稳定标识：桌面会显式传入，Web/手机没有 UI 侧
	// 关联引用时用 submission id 兜底，否则 Queued() 返回空 ref，远端
	// 既不能删除也不能「立即发送」。
	if in.ClientRef == "" {
		in.ClientRef = recID
	}
	rec := &submissionRecord{
		id:   recID,
		in:   in,
		done: make(chan TurnDone, 1),
	}
	s.recs[rec.id] = rec
	if idemKey != "" {
		s.idem[idemKey] = rec.id
	}
	s.mu.Unlock()

	// 先落盘再起跑：进程在起跑前后崩溃时，平台重投仍能被识别。
	// 写失败只降低去重强度，不阻断用户消息。
	if idemKey != "" && s.deps.IdemStore != nil {
		_ = s.deps.IdemStore.SaveIdempotent(sessionstore.IdempotencyRecord{
			SessionID:    in.SessionID,
			Key:          in.IdempotencyKey,
			SubmissionID: rec.id,
			CreatedAt:    time.Now(),
		})
	}

	seat, serr := s.deps.Seats.Seat(in.SessionID) // 取或建
	if serr != nil {
		s.forget(rec.id)
		return nil, false, fmt.Errorf("seat for session %q: %w", in.SessionID, serr)
	}

	// StartNow：打断当前轮再排队。打断不是错误终态——ExecuteTurn 的收尾把
	// 取消记为 cancelled + interruptNotice（半轮保留），随后队首立即续发。
	// 对 seat 永远按 Queue 提交：排队后的续发由 runTurn 的收尾负责。
	if in.Delivery == agentsession.DeliveryStartNow {
		_ = seat.InterruptWithReason(agentsession.InterruptReasonStartNow)
	}
	turnID, serr := seat.Submit(agentsession.Submission{
		SessionID:   in.SessionID,
		Content:     in.Content,
		DisplayText: in.DisplayText,
		Channel:     in.Channel,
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

// memoryIdempotentLocked 查进程内的幂等映射（调用方持 s.mu）。
// 记录已回收时返回 ok=false，交给持久层判断。
func (s *Service) memoryIdempotentLocked(idemKey string) (*submissionRecord, bool, bool) {
	oldID, ok := s.idem[idemKey]
	if !ok {
		return nil, false, false
	}
	old, exists := s.recs[oldID]
	if !exists {
		return nil, false, false
	}
	return old, old.turnID != "", true
}

// persistedIdempotent 查持久幂等表，命中时合成一条「已处理」记录。
//
// done 预填 TurnDone{Duplicate:true} 并关闭：Execute 的调用方立即拿到结果，
// 不会挂在一条永远不会执行的提交上。
func (s *Service) persistedIdempotent(in Submission) *submissionRecord {
	if s.deps.IdemStore == nil {
		return nil
	}
	rec, ok, err := s.deps.IdemStore.LookupIdempotent(in.SessionID, in.IdempotencyKey)
	if err != nil || !ok {
		return nil
	}
	done := make(chan TurnDone, 1)
	done <- TurnDone{Duplicate: true}
	close(done)
	return &submissionRecord{
		id:        rec.SubmissionID,
		in:        in,
		done:      done,
		turnID:    rec.TurnID,
		duplicate: true,
	}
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

	// 起跑后补写轮次 ID：重启后的重投能拿回原 TurnID，也标记这条记录
	// 已经真正执行过（forget 只回滚未起跑的记录）。
	if rec.in.IdempotencyKey != "" && s.deps.IdemStore != nil {
		_ = s.deps.IdemStore.SetIdempotentTurn(rec.in.SessionID, rec.in.IdempotencyKey, turnID)
	}

	// WithCancelCause：取消时携带来源原因（谁触发了打断），轮次收尾经
	// context.Cause 取出落盘到 TurnUsageRecord.InterruptReason——
	// 否则所有取消路径事后都只剩一句 "turn interrupted by user"，无法排查。
	ctx, cancel := context.WithCancelCause(parent)
	seat.SetCancel(cancel)
	if s.deps.OnStarted != nil {
		s.deps.OnStarted(rec.in.SessionID, rec.in)
	}
	go s.runTurn(ctx, cancel, rec, seat, turnID)
}

// runTurn 执行一轮：装配 sink → 建 runner → seat.ExecuteTurn（含收尾落盘）→ 续发队首。
func (s *Service) runTurn(ctx context.Context, cancel context.CancelCauseFunc, rec *submissionRecord, seat *agentsession.Seat, turnID string) {
	sessionID := rec.in.SessionID
	// 正常收尾的 cancel 不带原因：中断原因只由 InterruptWithReason 等显式路径登记。
	defer cancel(nil)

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

	outcome, historyBefore, historyAfter, turnStartID, err := s.runTurnOnce(ctx, rec, seat)
	done := TurnDone{
		Outcome:            outcome,
		Err:                err,
		HistoryBefore:      historyBefore,
		HistoryAfter:       historyAfter,
		TurnStartMessageID: turnStartID,
	}

	// 收尾与续发在同一把锁里：编辑解锁触发的 kickDrain 必须等 OnFinished
	// 跑完才能起跑下一轮，否则旧轮的 UI 收尾会把新一轮的运行态清掉。
	s.drainMu.Lock()
	defer s.drainMu.Unlock()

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
	} else if !agentsession.IsInterruptError(done.Err) {
		// 本轮结束后仍有未投递的子代理通知（例如模型在子代理完成前就收尾）：
		// 空闲时起一个合成轮次送回结果。用户主动停止的轮次不自动续跑。
		s.clearWakeQueued(sessionID)
		go s.WakeWithSubagentNotifications(sessionID)
	} else if rec.in.Synthetic {
		s.clearWakeQueued(sessionID)
	}
}

// applyPlanGate 让「计划」开关在远端提交真正起跑时生效。
//
// 只处理 Origin=web（Web/手机经 webapi 提交）：桌面本机提交由 ChatApp 在
// 切换开关/切换会话时调用 applyPlanRuntime；自动化/伙伴轮次不应被计划模式
// 阻断，因此不经过这里。已在计划态（in_plan_mode / pending_review）时不
// 重复 EnterPlanMode——那会清空正在制定或待审批的方案。
func (s *Service) applyPlanGate(sessionID string, sess *sessionstore.Session) {
	if s.deps.PlanEnabledFor == nil || sess == nil {
		return
	}
	ctrl := s.controllerFor(sessionID)
	if ctrl == nil {
		return
	}
	if s.deps.PlanEnabledFor(sess) {
		if !ctrl.IsInPlanMode() {
			_ = ctrl.EnterPlanMode()
		}
		return
	}
	ctrl.LeavePlanMode()
}

// runTurnOnce 装配执行依赖并跑一轮。拆出来是为了让 runTurn 的收尾顺序清晰。
// 返回结果、本轮开始前的历史、收尾后的历史、本轮提问的消息 ID 与错误。
func (s *Service) runTurnOnce(ctx context.Context, rec *submissionRecord, seat *agentsession.Seat) (agentsession.TurnOutcome, []types.ModelMessage, []types.ModelMessage, string, error) {
	sessionID := rec.in.SessionID
	// turnStartID 是本轮用户提问在 transcript 里的消息 ID（合成轮次为空）。
	var turnStartID string

	// 合成轮次：Content 由待投递的后台子代理通知填充。TurnLoop 看到历史末尾
	// 已有同内容的消息，不会重复追加；UI 按 Synthetic 跳过用户气泡。
	content := rec.in.Content
	if rec.in.Synthetic {
		notes := s.drainSubagentNotes(sessionID)
		text := strings.TrimSpace(strings.Join(notes, "\n\n"))
		if text == "" {
			text = "Background subagent task completed."
		}
		content = types.NewTextContent(text)
		// OnFinished 需要用它定位本轮起点（synthetic user 消息的下标）。
		rec.in.Content = content
	}

	// 用户消息在起跑时才进历史（与 UI 队列语义一致——排队中的输入不落盘，
	// 真正执行时才追加并保存）。幂等追加：草稿态会话的首条消息可能已被
	// 宿主写入（UI 的会话引导），按内容比较跳过重复。
	sess := s.loadSession(sessionID)
	// 远端提交（Web/手机）在真正起跑时应用计划开关；排队期间改开关也以
	// 起跑时的最新值为准。桌面本机提交由 ChatApp 自己切 PlanCtrl 运行态。
	if rec.in.Channel == "web" {
		s.applyPlanGate(sessionID, sess)
	}
	if sess != nil {
		// Content 可能是 /技能 或插件命令展开后的长提示词；DisplayText 记用户原文，
		// 供气泡/标题/恢复快照展示（模型仍读 Content）。
		display := messageDisplayText(rec.in.DisplayText, content)
		// 动态上下文公告是 synthetic user，可能紧跟在上一条用户消息之后；
		// 判断幂等时要越过它们看最后一条真实用户消息。合成唤醒轮次例外：
		// 它的通知本身就是 synthetic，必须与它自己比较，否则每轮都会重复追加。
		lastIdx := len(sess.Messages) - 1
		if !rec.in.Synthetic {
			for lastIdx >= 0 && sess.Messages[lastIdx].Role == types.RoleUser && sess.Messages[lastIdx].Synthetic {
				lastIdx--
			}
		}
		lastIsSame := lastIdx >= 0 &&
			sess.Messages[lastIdx].Role == types.RoleUser &&
			sess.Messages[lastIdx].WakeTurn == rec.in.Synthetic &&
			types.EqualContent(sess.Messages[lastIdx].Content, content)
		if !lastIsSame {
			// ID 在这里就要定下来：压缩边界按消息 ID 定位保留段与覆盖区间，
			// 若等到落盘时才按位置补，运行期算出的边界会带空锚点
			//（投影丢弃保留段、下次加载判为失效而静默作废压缩）。
			sess.Messages = append(sess.Messages, types.ModelMessage{
				ID:          fmt.Sprintf("%s_m%d", sess.ID, len(sess.Messages)),
				Role:        types.RoleUser,
				Content:     content,
				DisplayText: display,
				Synthetic:   rec.in.Synthetic,
				WakeTurn:    rec.in.Synthetic,
				// 来源随消息落盘：切会话/重启后仍能区分「谁发的」。
				// 幂等比较不看它——同一条消息重投时内容相同即同一轮，
				// 不能因为来源字段差异多铺一条（见 origin spec §3.2）。
				Origin:    rec.in.Origin,
				CreatedAt: time.Now(),
			})
			if s.deps.Store != nil {
				_ = s.deps.Store.SaveSession(sess)
			}
		} else if display != "" && sess.Messages[lastIdx].DisplayText == "" {
			// 宿主预写的首条消息还没有展示原文：补上。本轮收尾会随 rec.SaveSession 落盘。
			sess.Messages[lastIdx].DisplayText = display
		}
		// 旧会话（导入/手写数据）可能整段缺少消息 ID：加载后按与存储层
		// 相同的规则补齐，保证边界锚点在运行期与落盘后指向同一条消息。
		types.EnsureMessageIDs(sess.Messages, sess.ID)
		// 本轮提问的稳定锚点：adapter 用它定位编辑/重试的起点。
		// 合成轮次没有用户提问，保持空串。
		if !rec.in.Synthetic {
			if idx := lastRealUserIndex(sess.Messages); idx >= 0 {
				turnStartID = sess.Messages[idx].ID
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
		// 辅助侧栏对话：在继承历史与新问题之间插入一条模型可见的边界提醒，
		// 明确「前面是父对话背景，只回答接下来的新问题」。提醒只进本轮请求，
		// 不写回 transcript（会话落盘仍是纯用户内容）。
		activeHistory = sessionstore.ApplySideChatBoundary(sess, activeHistory)
		// 跨会话来源说明只在模型这一侧前置：落盘正文保持干净，用户气泡显示原文。
		// 走投影副本而不是改 transcript——否则下一次 SaveSession 会把 [消息来源]
		// 也写进历史，UI 与后续轮次都会看到那段宿主文案。
		activeHistory = sessionstore.WithOriginWireNotes(activeHistory)
	}

	workspacePath := ""
	if sess != nil {
		workspacePath = sess.WorkspacePath
	}
	runner := rec.in.RunnerOverride
	if runner == nil {
		if s.deps.Runners == nil {
			return agentsession.TurnOutcome{}, historyBefore, nil, turnStartID, fmt.Errorf("runner factory is nil for session %q", sessionID)
		}
		runner = s.deps.Runners(sessionID, workspacePath)
		if runner == nil {
			return agentsession.TurnOutcome{}, historyBefore, nil, turnStartID, fmt.Errorf("runner factory returned nil for session %q", sessionID)
		}
		if s.deps.PrepareRunner != nil {
			s.deps.PrepareRunner(sess, runner)
		}
	}

	rec2 := agentsession.RecordFromSession(sess)
	var repo agentsession.SessionRepo
	if s.deps.Store != nil {
		repo = agentsession.StoreRepo{Store: s.deps.Store}
	}

	outcome, err := seat.ExecuteTurn(ctx, agentsession.TurnExecutionInput{
		Runner:       runner,
		Repo:         repo,
		Record:       rec2,
		Content:      content,
		History:      activeHistory,
		AutomationID: rec.in.AutomationID,
		OffPeakID:    rec.in.OffPeakID,
		// 中途检查点只在有真实存储时开启：纯内存模式（无 Store）没有可落的盘，
		// 而测试桩通过负数显式关掉它，避免 ticker 干扰断言。
		CheckpointInterval: s.checkpointInterval(),
	})
	if rec2 != nil && sess != nil {
		rec2.ApplyTo(sess)
	}
	if (rec.in.AutomationID != "" || rec.in.OffPeakID != "") && s.deps.Store != nil {
		_ = s.deps.Store.SetSessionUnread(sessionID, true)
	}
	// HistoryAfter 是收尾定稿后的历史（中断轮含 InterruptNotice），
	// adapter 同步会话视图必须用它——Outcome.History 不含收尾追加的标记。
	var historyAfter []types.ModelMessage
	if sess != nil {
		historyAfter = sess.Messages
	} else {
		historyAfter = outcome.History
	}
	return outcome, historyBefore, historyAfter, turnStartID, err
}

// lastRealUserIndex 返回历史里最后一条真实用户提问的下标（含 synthetic 公告时为 -1）。
//
// 「真实」= Role user 且不是合成消息：动态上下文公告（日期/项目指令/技能清单/
// 记忆增量）也是 user 角色，把它们当成本轮提问会让编辑/重试定位到公告上。
func lastRealUserIndex(history []types.ModelMessage) int {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == types.RoleUser && !history[i].Synthetic {
			return i
		}
	}
	return -1
}

// messageDisplayText 返回需要单独持久化的展示原文。
// DisplayText 与 Content 相同（普通提问）时返回空串，避免历史里多存一份重复文本。
func messageDisplayText(display string, content types.ModelMessageContent) string {
	if strings.TrimSpace(display) == "" {
		return ""
	}
	if strings.TrimSpace(display) == strings.TrimSpace(content.PlainText()) {
		return ""
	}
	return display
}

// Interrupt 请求停止某会话的当前轮次。只发取消信号；
// 收尾（半轮落盘 + interruptNotice + cancelled 终态）由 ExecuteTurn 完成。
// reason 是取消来源的可读标记，落盘到 TurnUsageRecord.InterruptReason 供事后排查。
func (s *Service) Interrupt(sessionID string) error {
	return s.InterruptWithReason(sessionID, "")
}

// InterruptWithReason 同 Interrupt，并登记取消来源（落盘到
// TurnUsageRecord.InterruptReason，供事后排查「被谁中断」）。
func (s *Service) InterruptWithReason(sessionID, reason string) error {
	seat := s.deps.Seats.Get(sessionID)
	if seat == nil {
		return fmt.Errorf("no seat for session %q", sessionID)
	}
	if !seat.InterruptWithReason(reason) {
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
// 冻结项（composer 正在原位编辑）拒绝删除，返回 false。
func (s *Service) CancelQueued(clientRef string) bool {
	rec := s.queuedRecord(clientRef)
	if rec == nil {
		return false
	}
	seat := s.deps.Seats.Get(rec.in.SessionID)
	if seat == nil || !seat.RemoveQueued(rec.id) {
		return false
	}
	s.forget(rec.id)
	s.kickDrain(seat)
	return true
}

// DropSession 回收一个会话的执行资源（会话被删除时调用）：
// 取消在跑轮次、丢弃排队提交、拒绝后续提交。
// 在跑轮次的收尾照常走（落盘半轮），只是不再续发队列。
func (s *Service) DropSession(sessionID string) {
	if seat := s.deps.Seats.Get(sessionID); seat != nil {
		_ = seat.InterruptWithReason(agentsession.InterruptReasonSessionDropped)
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
		// 动态上下文公告也是 user role（synthetic），不是可重放的用户输入。
		if sess.Messages[i].Role == types.RoleUser && !sess.Messages[i].Synthetic {
			idx = i
			break
		}
	}
	if idx < 0 {
		return SubmitResult{}, fmt.Errorf("session %q has no user message to retry", sessionID)
	}
	last := sess.Messages[idx]
	// 重放只用 Content（展开后的模型输入），展示原文优先沿用历史里记下的
	// DisplayText：/技能 重试后气泡仍应是 `/name args`，而不是整段技能正文。
	display := last.DisplayText
	if strings.TrimSpace(display) == "" {
		display = last.Content.PlainText()
	}
	sess.Messages = sess.Messages[:idx:idx]
	if s.deps.Store != nil {
		_ = s.deps.Store.SaveSession(sess)
	}
	// 被截断的那一轮里可能包含动态上下文公告（日期/指令/技能/召回增量），
	// 它们已经不在历史里，runner 必须重新公告；否则重试后模型可能一直
	// 看不到项目指令或技能清单。
	s.resetRunnerContextAnnouncements(sess)
	return s.Submit(ctx, Submission{
		SessionID:   sessionID,
		Content:     last.Content,
		DisplayText: display,
		Channel:     "retry",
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

// forget 删除提交记录与进程内的幂等映射（完成/失败后清理）。
//
// 持久记录的处理分两种：
//   - 已起跑（turnID 非空）：保留到 TTL 到期，跨重启的重投仍能识别；
//   - 未起跑（准入失败/排队取消）：立即撤销，允许平台重投重新执行。
func (s *Service) forget(id string) {
	s.mu.Lock()
	rec, ok := s.recs[id]
	if !ok {
		s.mu.Unlock()
		return
	}
	delete(s.recs, id)
	rollbackIdem := false
	if rec.in.IdempotencyKey != "" {
		delete(s.idem, rec.in.SessionID+"\x00"+rec.in.IdempotencyKey)
		rollbackIdem = rec.turnID == "" && s.deps.IdemStore != nil
	}
	s.mu.Unlock()

	if rollbackIdem {
		_ = s.deps.IdemStore.DeleteIdempotent(rec.in.SessionID, rec.in.IdempotencyKey)
	}
}

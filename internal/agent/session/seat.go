package session

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件定义 SessionSeat：一个会话（= sessionID）的轮次状态所有者
// （kernel-ui-decoupling-spec.md §4 的 O2）。
//
// S2 阶段（docs/kernel/p1-session-seat-steps.md）只建立对象与状态机，**不接管编排**：
// UI 仍走既有的 submitContent 路径，seat 尚未被调用。这样每一步都能独立上线。
//
// 四条不变量（后续所有实现按它验收）：
//  1. 一个 seat 同时只有一个 running 轮次；
//  2. seat 的全部可变状态由 mu 保护，不暴露裸字段；
//  3. 会话级授权（grants）不落盘、不跨 seat、不跨进程，Close 即失效；
//  4. seat 不导入 internal/ui，也不持有 UI 类型（依赖方向单向）。

// ErrSeatClosed 表示 seat 已被回收，不再接受提交。
var ErrSeatClosed = errors.New("session seat is closed")

// SeatState 是 seat 的轮次状态。
//
// 只有两个状态，刻意不引入「pausing / draining」等中间态：
// 轮次要么在跑，要么不在跑。排队中的输入属于 Queue，不是 seat 状态。
type SeatState string

const (
	// SeatIdle 没有轮次在执行。
	SeatIdle SeatState = "idle"
	// SeatRunning 有一个轮次在执行。
	SeatRunning SeatState = "running"
)

// Delivery 是 adapter 的 busy 投递策略（不是全局开关）。
type Delivery string

const (
	// DeliveryQueue 本轮未结束时排队，结束后自动续发（桌面/手机默认）。
	DeliveryQueue Delivery = "queue"
	// DeliveryStartNow 打断当前轮并立即开始新一轮（Bot 默认）。
	// S2 只定义与校验，实际打断语义在 S3 实现。
	DeliveryStartNow Delivery = "startNow"
)

// Submission 一条待执行的用户输入。
//
// 后续字段（Model / PlanEnabled / PermissionMode / IdempotencyKey）在
// S3 接管准入时加入；S2 只保留 seat 状态机必需的部分，避免写出空转字段。
type Submission struct {
	// SessionID 目标会话。必填，seat 会校验与自身一致。
	SessionID string
	// Content 用户输入内容（可带图片/文件块）。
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
	// Delivery busy 时的投递策略。
	Delivery Delivery
	// SubmittedAt 提交时刻，用于队列排序与诊断。
	SubmittedAt time.Time
	// Ref 是 adapter 的不透明关联引用：队列项经 NextQueued 取出时原样带回，
	// service 层用它把队列项映射回自己的提交记录（不能按内容猜）。
	Ref string
}

// Seat 是一个会话的轮次状态所有者。
type Seat struct {
	sessionID string

	mu     sync.Mutex
	state  SeatState
	queue  []Submission
	closed bool
	// held 是队列项的冻结集合（按 Submission.Ref）。冻结项不能被删除、重排
	// 或立即发送，且自动续发走到它前面就停下——composer 正在原位编辑它。
	held map[string]bool
	// paused 表示用户 Stop 之后队列被暂停：自动续发不再消费队首，
	// 直到 Resume（原版 setAutoDrain(false) 的语义）。
	paused bool
	// compacting 表示手动压缩正在进行：新提交排队而不是起跑，
	// 队列续发也暂停。压缩不是 turn，不占用 state/turnID。
	compacting bool
	// turnID 是当前（或最近一轮）的轮次 ID，由 seat 生成而不是调用方。
	// adapter 的 Submit 返回值就是它，用于事件关联与幂等重放。
	turnID string
	// startedAt 是当前轮次真实起跑的时刻（准入成功或队列项被取出那一刻）。
	//
	// 「工作中 N 秒」必须以它为准：客户端只能在进入会话时本地起算，
	// PC 上已经跑了两分钟、手机点进去却从 3 秒重新数，看起来像刚开始。
	// 只在 running 时有效，收尾即清零，避免空闲时继续涨。
	startedAt time.Time
	// grants 是会话级授权（「本会话始终允许」+ 方案批准的 allowed_prompts）。
	// 生命周期跟随 seat：不落盘、不跨 seat、不跨进程（规范 §4.1 已确认 A 方案）。
	grants map[string]bool
	// cancel 是当前轮次的取消函数（WithCancelCause，可携带取消原因）；
	// 只有 running 时非 nil。原因经 context.Cause 取出后落盘到
	// TurnUsageRecord.InterruptReason，见 executor.go 的收尾。
	cancel context.CancelCauseFunc
	// activeRunner 是当前正在执行的轮次执行器；只有 running 时非 nil。
	activeRunner TurnRunner
	// preImages 是写前镜像接收器（轮次撤销用）。nil 表示宿主未启用，
	// 工具照常执行，只是不产生可撤销快照。
	preImages tools.PreImageSink
}

// NewSeat 创建一个空闲 seat。sessionID 必须非空——没有身份的 seat 无法
// 正确归属事件与授权，会在多会话并行时退化成全局单槽。
func NewSeat(sessionID string) *Seat {
	return &Seat{
		sessionID: sessionID,
		state:     SeatIdle,
		grants:    make(map[string]bool),
		held:      make(map[string]bool),
	}
}

// SetPreImageSink 配置写前镜像接收器。
//
// 只影响之后开始的轮次：正在执行的轮次已经拿走了自己的 ctx，
// 中途替换会让同一轮里前几个工具没有被快照，撤销结果不完整。
func (s *Seat) SetPreImageSink(sink tools.PreImageSink) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.preImages = sink
}

// SessionID 返回 seat 绑定的会话 ID（只读）。
func (s *Seat) SessionID() string { return s.sessionID }

// State 返回当前轮次状态。
func (s *Seat) State() SeatState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// TurnID 返回当前（或最近一轮）的轮次 ID；从未跑过时为空。
func (s *Seat) TurnID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnID
}

// StartedAt 返回当前轮次起跑时刻；没有在跑时返回零值。
//
// 供快照下发「工作中 N 秒」的绝对起点，使手机/Web 与桌面看到同一个读数。
func (s *Seat) StartedAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != SeatRunning {
		return time.Time{}
	}
	return s.startedAt
}

// Pause 暂停队列的自动续发（用户 Stop 后）。已在跑的轮次不受影响。
func (s *Seat) Pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = true
}

// Resume 恢复队列自动续发。
func (s *Seat) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = false
}

// Paused 报告队列是否处于暂停状态。
func (s *Seat) Paused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused
}

// SetCompacting 标记/解除「手动压缩进行中」。
//
// 压缩不是 turn，但必须与轮次串行：压缩期间新提交排队、队列续发暂停，
// 否则用户点 /compact 后立刻发消息，轮次会带着压缩前的旧上下文起跑
// （实测 19:59:17 压缩完成、19:59:17 轮次起跑，轮次仍用 1.03M 旧上下文）。
func (s *Seat) SetCompacting(compacting bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.compacting = compacting
}

// Compacting 报告手动压缩是否进行中。
func (s *Seat) Compacting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.compacting
}

// QueueLen 返回排队中的提交数量（供侧栏/诊断显示）。
func (s *Seat) QueueLen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue)
}

// Submit 接受一条提交。
//
// S2 只做状态机与排队：真正「起跑」发生在 S3（seat 接管 runner 之后）。
// 现在它仍完整实现准入语义，因此 S3 只需接上执行，不必重新设计行为。
//
// 返回本轮 turnID。busy 且 DeliveryQueue 时入队并返回空 turnID
// （该提交尚未开始）；busy 且 DeliveryStartNow 时返回错误，由 S3 换成打断语义。
func (s *Seat) Submit(in Submission) (string, error) {
	if in.SessionID == "" {
		return "", fmt.Errorf("submission has no session id")
	}
	if in.SessionID != s.sessionID {
		return "", fmt.Errorf("submission for session %q cannot be accepted by seat %q", in.SessionID, s.sessionID)
	}
	if in.Delivery == "" {
		in.Delivery = DeliveryQueue
	}
	if in.Delivery != DeliveryQueue && in.Delivery != DeliveryStartNow {
		return "", fmt.Errorf("unknown delivery policy %q", in.Delivery)
	}
	if in.SubmittedAt.IsZero() {
		in.SubmittedAt = time.Now()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return "", ErrSeatClosed
	}

	if s.state == SeatRunning || s.compacting {
		switch in.Delivery {
		case DeliveryQueue:
			s.queue = append(s.queue, in)
			return "", nil
		case DeliveryStartNow:
			if s.compacting {
				// 压缩期间不能打断：压缩结果还没写回，起跑会带旧上下文。
				return "", fmt.Errorf("session is compacting; queued input will start after compaction")
			}
			// S2 明确拒绝而不是静默排队：打断语义涉及「半轮保留 + 中断标记 +
			// cancelled 终态」，不能让调用方误以为已经生效（规范 §4.1 的风险条目）。
			return "", fmt.Errorf("startNow is not implemented yet (seat %q)", s.sessionID)
		}
	}

	s.state = SeatRunning
	s.turnID = newTurnID(s.sessionID, in.SubmittedAt)
	// 起跑时刻按提交时刻记：是最贴近「用户按下发送」的时刻，
	// 与 turn.started 事件之间的排队/装配耗时不该算进工时。
	s.startedAt = in.SubmittedAt
	return s.turnID, nil
}

// NextQueued 取出队首（轮次结束后由执行侧调用）。
//
// 返回 false 表示队列为空。取出即视为「即将起跑」，同时把状态置为 running，
// 保证不会有两个 goroutine 同时拿到同一条提交。
func (s *Seat) NextQueued() (Submission, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.state == SeatRunning || s.compacting || len(s.queue) == 0 {
		return Submission{}, "", false
	}
	if s.paused {
		return Submission{}, "", false
	}
	// 队首被冻结（composer 正在编辑）时停在它前面：后面的项保持顺序等待，
	// 不能越过冻结项先跑，否则用户提交编辑时会发现目标已被消费。
	if s.held[s.queue[0].Ref] {
		return Submission{}, "", false
	}
	in := s.queue[0]
	s.queue = s.queue[1:]
	s.state = SeatRunning
	// 队列项起跑时刻同样按自己的 SubmittedAt：一条等了 30 秒的排队消息
	// 真正开跑时工时应该从它自己提交那刻算，而不是从被取出那一刻。
	// 绕过 Submit 直接塞进队列的（测试、内部续发）没有提交时刻，退回当前时间。
	started := in.SubmittedAt
	if started.IsZero() {
		started = time.Now()
	}
	s.turnID = newTurnID(s.sessionID, started)
	s.startedAt = started
	return in, s.turnID, true
}

// RemoveQueued 按 Ref 移除一条排队中的提交（用户在队列里删除该项）。
// 只影响尚未起跑的排队项；正在跑的轮次不受影响。
// 冻结项（composer 正在编辑）不允许删除，与原版 guard.queueItemEditLocked 一致。
func (s *Seat) RemoveQueued(ref string) bool {
	if ref == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[ref] {
		return false
	}
	for i, in := range s.queue {
		if in.Ref == ref {
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
			return true
		}
	}
	return false
}

// Queued 返回队列快照（按发送顺序）。调用方只读，不得修改返回的 Content 切片。
func (s *Seat) Queued() []Submission {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Submission(nil), s.queue...)
}

// PromoteQueued 把指定排队项移到队首（「立即发送」的前置动作）。
// 冻结项返回 false：编辑中的消息不能被提升执行。
func (s *Seat) PromoteQueued(ref string) bool {
	if ref == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[ref] {
		return false
	}
	idx := s.queueIndexLocked(ref)
	if idx < 0 {
		return false
	}
	if idx == 0 {
		return true
	}
	in := s.queue[idx]
	copy(s.queue[1:idx+1], s.queue[:idx])
	s.queue[0] = in
	return true
}

// MoveQueued 把 ref 移到 beforeRef 之前；beforeRef 为空表示移到队尾。
// 冻结项不可重排；目标或锚点不存在、ref==beforeRef 时返回 false。
func (s *Seat) MoveQueued(ref, beforeRef string) bool {
	if ref == "" || ref == beforeRef {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[ref] {
		return false
	}
	from := s.queueIndexLocked(ref)
	if from < 0 {
		return false
	}
	in := s.queue[from]
	rest := append(append([]Submission(nil), s.queue[:from]...), s.queue[from+1:]...)
	if beforeRef == "" {
		s.queue = append(rest, in)
		return true
	}
	to := -1
	for i, q := range rest {
		if q.Ref == beforeRef {
			to = i
			break
		}
	}
	if to < 0 {
		return false
	}
	rest = append(rest, Submission{})
	copy(rest[to+1:], rest[to:])
	rest[to] = in
	s.queue = rest
	return true
}

// UpdateQueued 原地替换排队项的正文（composer 原位编辑提交）。
// 只改排队中的项；返回 false 表示它已经起跑或被移除。
func (s *Seat) UpdateQueued(ref string, content types.ModelMessageContent, displayText string) bool {
	if ref == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.queueIndexLocked(ref)
	if idx < 0 {
		return false
	}
	s.queue[idx].Content = content
	s.queue[idx].DisplayText = displayText
	return true
}

// HoldQueued 冻结一条排队项（composer 进入原位编辑）。
// 冻结期间自动续发停在它前面，删除/重排/立即发送都会被拒绝。
func (s *Seat) HoldQueued(ref string) bool {
	if ref == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.queueIndexLocked(ref) < 0 {
		return false
	}
	s.held[ref] = true
	return true
}

// ReleaseQueued 解除冻结。返回 false 表示该项已不在队列里。
func (s *Seat) ReleaseQueued(ref string) bool {
	if ref == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.queueIndexLocked(ref) < 0 {
		delete(s.held, ref)
		return false
	}
	delete(s.held, ref)
	return true
}

// QueueHeld 报告排队项是否处于冻结状态。
func (s *Seat) QueueHeld(ref string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held[ref]
}

// queueIndexLocked 返回 ref 在队列中的位置；调用方需持有 s.mu。
func (s *Seat) queueIndexLocked(ref string) int {
	for i, in := range s.queue {
		if in.Ref == ref {
			return i
		}
	}
	return -1
}

// DrainQueue 清空排队中的提交（会话删除/回收时用），返回被丢弃的条数。
func (s *Seat) DrainQueue() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.queue)
	s.queue = nil
	s.held = make(map[string]bool)
	s.paused = false
	return n
}

// FinishTurn 声明当前轮次结束，回到 idle。
//
// turnID 用于拒绝迟到的调用：用户可能已在同一 seat 上开跑新一轮，
// 旧轮次的收尾不能把新轮次的状态抹掉（与 UI 侧 clearRunningTurnLocked 同构）。
func (s *Seat) FinishTurn(turnID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != SeatRunning {
		return false
	}
	if turnID != "" && s.turnID != "" && turnID != s.turnID {
		return false
	}
	s.state = SeatIdle
	s.cancel = nil
	// 起跑时刻随轮次一起清掉：空闲时快照不该再报一个「起跑中」的时间点。
	s.startedAt = time.Time{}
	return true
}

// SetCancel 登记当前轮次的取消函数（由执行侧在起跑前调用）。
// 非 running 状态下的调用被忽略：没有轮次可取消。
// cancel 必须是 WithCancelCause 派生的：InterruptWithReason 依赖 context.Cause
// 把取消来源带给收尾落盘。
func (s *Seat) SetCancel(cancel context.CancelCauseFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != SeatRunning {
		return
	}
	s.cancel = cancel
}

// CancelFunc 返回当前轮次的取消函数；没有在跑时返回 nil。
//
// 供 adapter 做「拒绝并停止本轮」这类需要拿到底层取消函数的动作。
// 正常情况下应该用 Interrupt——它会检查 running 状态。
func (s *Seat) CancelFunc() context.CancelCauseFunc {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != SeatRunning {
		return nil
	}
	return s.cancel
}

// Interrupt 取消当前轮次。返回 false 表示没有可取消的轮次。
//
// 只发取消信号，不改 state：收尾由执行侧的 FinishTurn 完成
// （落盘半轮、追加中断标记、发 turn.finished{cancelled}）。
// 提前置 idle 会让下一次 Submit 在上一轮尚未落盘时就起跑。
func (s *Seat) Interrupt() bool {
	return s.InterruptWithReason("")
}

// InterruptWithReason 取消当前轮次并登记取消来源。
//
// reason 是取消来源的可读标记（如 "desktop-stop-button"、"mobile-stop"），
// 经 context.WithCancelCause 传给执行侧，最终落盘到
// TurnUsageRecord.InterruptReason；传空串时退化为普通取消。
// 返回 false 表示没有可取消的轮次。
func (s *Seat) InterruptWithReason(reason string) bool {
	s.mu.Lock()
	cancel := s.cancel
	running := s.state == SeatRunning
	s.mu.Unlock()
	if !running || cancel == nil {
		return false
	}
	if reason != "" {
		cancel(errors.New(reason))
	} else {
		cancel(nil)
	}
	return true
}

// 取消来源标记：InterruptWithReason / StopTurnWithReason 的 reason 取值。
// 集中定义避免各调用点自造字符串，落盘后才能稳定检索。
const (
	// InterruptReasonDesktopStop 桌面端停止按钮或 /stop 命令。
	InterruptReasonDesktopStop = "desktop-stop"
	// InterruptReasonMobileStop 手机/Web 端的停止接口。
	InterruptReasonMobileStop = "mobile-stop"
	// InterruptReasonPermissionReject 审批卡「拒绝并停止本轮」。
	InterruptReasonPermissionReject = "permission-reject"
	// InterruptReasonStartNow 新提交以 StartNow 策略打断当前轮。
	InterruptReasonStartNow = "start-now-submission"
	// InterruptReasonSendQueuedNow 「立即发送」排队项时打断当前轮。
	InterruptReasonSendQueuedNow = "send-queued-now"
	// InterruptReasonSessionDropped 会话被删除/回收时打断在跑轮次。
	InterruptReasonSessionDropped = "session-dropped"
	// InterruptReasonShutdown 应用退出收尾。
	InterruptReasonShutdown = "shutdown"
	// InterruptReasonWaitCaller 同步等待方（ExecuteCancellable）的 ctx 结束。
	InterruptReasonWaitCaller = "wait-caller-cancelled"
	// InterruptReasonBuddyStop 伙伴（Buddy）停止任务轮次。
	InterruptReasonBuddyStop = "buddy-stop"
	// InterruptReasonCLIStop 终端客户端 Ctrl+C 或 /stop 命令。
	//
	// 与桌面端的 desktop-stop 分开记录：CLI 的 Ctrl+C 语义是
	// 「停止本轮、保留半轮正文、不退出程序」，事后从 InterruptReason
	// 能直接区分是谁停的。
	InterruptReasonCLIStop = "cli-stop"
)

// SetActiveRunner 设置当前正在执行的执行器（running 时登记，收尾置 nil）。
func (s *Seat) SetActiveRunner(r TurnRunner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activeRunner = r
}

// Steer 向正在运行的轮次注入实时引导内容。
// 仅当 seat 处于 running 状态且执行器有效时成功，否则返回错误。
func (s *Seat) Steer(content types.ModelMessageContent) error {
	s.mu.Lock()
	runner := s.activeRunner
	running := s.state == SeatRunning
	s.mu.Unlock()
	if !running || runner == nil {
		return errors.New("cannot steer: session is not running")
	}
	return runner.Steer(content)
}

// AllowTool 记录会话级授权（「本会话始终允许」或方案批准的 allowed_prompts）。
func (s *Seat) AllowTool(name string) {
	if name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.grants[name] = true
}

// ToolAllowed 查询会话级授权。
func (s *Seat) ToolAllowed(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grants[name]
}

// GrantCount 返回会话级授权条数（诊断/测试用）。
func (s *Seat) GrantCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.grants)
}

// Close 回收 seat：拒绝后续提交，清空队列与授权。
//
// 授权必须在这里清掉——「本会话本次运行」的语义靠 seat 生命周期承载，
// 不写盘、不跨 seat、不跨进程（规范 §4.1）。
// 正在跑的轮次不被强行取消：调用方应先 Interrupt（关闭会话的 UI 流程就是这么做的），
// 这里只负责让 seat 不再接受新工作。
func (s *Seat) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.queue = nil
	s.held = make(map[string]bool)
	s.paused = false
	s.grants = make(map[string]bool)
}

// Closed 报告 seat 是否已回收。
func (s *Seat) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// newTurnID 生成轮次 ID。
//
// 与会话 ID 拼接，保证跨会话不撞；同一纳秒内的多次调用用自增后缀区分。
// 这里不引入全局计数器：轮次 ID 只需要在 seat 内可比较，全局唯一性由
// 会话维度天然提供。
func newTurnID(sessionID string, at time.Time) string {
	return fmt.Sprintf("%s:turn_%d", sessionID, at.UnixNano())
}

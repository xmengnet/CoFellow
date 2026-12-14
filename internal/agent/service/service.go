// Package service 是 Agent 服务层（kernel-ui-decoupling-spec.md §10.3）：
// 所有前端（桌面 UI、CLI、Bot、手机远控）的唯一业务入口。
//
// 职责边界：
//   - 命令进（Submit / Interrupt / Retry / Respond* / CreateSession）；
//   - 事件出（Subscribe / Snapshot，带 seq 可断点续订）；
//   - 轮次编排、准入排队、落盘、用量、错误分类只在这里，adapter 零编排。
//
// 依赖方向：service → agent/session、core/*、session（存储）；
// 任何地方不得反向依赖本包。
package service

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// RunnerFactory 按会话取/建 TurnRunner（每会话一个实例，见 Runtime.NewSessionRunner）。
type RunnerFactory func(sessionID, workspacePath string) agentsession.TurnRunner

// SubagentNotificationSource 提供后台子代理的完成通知。
// 由 Runtime 在装配完成后注入（Service 不依赖 subagent 包）。
type SubagentNotificationSource interface {
	// DrainSubagentNotifications 取走并清空指定会话的通知。
	DrainSubagentNotifications(sessionID string) []string
	// HasPendingSubagentNotifications 报告是否还有未投递的通知。
	HasPendingSubagentNotifications(sessionID string) bool
}

// BackgroundWakeSource 是空闲唤醒的通知源抽象：后台子代理与后台 bash
// 各自实现。Service 的空闲唤醒对两类来源一视同仁。
type BackgroundWakeSource interface {
	DrainBackgroundNotifications(sessionID, workspace string) []string
	HasPendingBackgroundNotifications(sessionID string) bool
}

// Deps 是 Service 的构造依赖，由宿主（Runtime / 测试桩）注入。
type Deps struct {
	// Seats 运行态所有者（每会话一个 seat）。nil 时内部自建。
	Seats *agentsession.Registry
	// Runners 每会话取/建执行器。nil 时 Submit 直接报错（无执行能力）。
	Runners RunnerFactory
	// Store 会话存储；nil 时纯内存跑（无落盘，测试用）。
	Store session.Store
	// IdemStore 平台重投去重记录的持久化存储（Bot adapter 需要）。
	// 为 nil 时从 Store 探测（SQLite 会话库自带实现）；仍无则只用进程内去重。
	IdemStore IdempotencyStore
	// RouteStore IM 路由绑定的持久化存储（Bot adapter 需要）。
	// 为 nil 时从 Store 探测（SQLite 会话库自带实现）；仍无则退化为进程内映射。
	// 退化是可接受的：RouteKey 是纯函数，map 丢了重算还是同一个键。
	RouteStore RouteStore
	// Logf 是低频诊断日志出口（降级/自愈路径用），可为 nil。
	// 高频路径（每条消息）不打，避免 IM 群把日志刷满。
	Logf func(format string, args ...any)
	// Broker 审批请求表（K1 下沉的内核件）。Respond* 路由到它。
	Broker *permission.RequestBroker
	// Plans 按会话取计划控制器（提问/方案审批的等待者）。可为 nil。
	Plans func(sessionID string) *plan.Controller
	// PlanEnabledFor 报告远端提交（Origin=web）真正起跑时是否从计划模式开始。
	//
	// 计划开关是独立于权限档位的布尔值（桌面由 UI 管运行态）。远端
	// （Web/手机）没有 UI 侧的 applyPlanRuntime，必须在起跑时由服务层落到
	// 对应会话的 plan.Controller，否则权限层的只读闸门不会生效。
	// 为 nil 时服务层不干预（CLI/自动化/桌面本机提交各自管理）。
	PlanEnabledFor func(sess *session.Session) bool
	// OnStarted 本地宿主快路径：每条提交真正起跑时同步回调
	// （UI 用它渲染用户消息与回复占位）。远端 adapter 走 turn.started 事件。
	// 立即起跑的提交在 Submit 调用内同步触发；排队续发的在续跑协程触发。
	OnStarted func(sessionID string, sub Submission)
	// OnFinished 本地宿主快路径：每轮收尾后回调（结果含历史与分类错误）。
	// UI 用它做消息定稿（SourceIndex/工具卡/错误卡）；远端 adapter 走 turn.finished 事件。
	OnFinished func(sessionID string, sub Submission, done TurnDone)
	// OnEvent 本地宿主快路径：轮次事件直送宿主渲染（等价于订阅事件流）。
	// 嵌入式 UI 用它把 text.delta/tool.* 直接画进消息；远端 adapter 用 Subscribe。
	OnEvent func(types.TurnEvent)
	// OnChildSessionEvent 本地宿主快路径：**子会话**（子智能体 child loop）
	// 产生的事件。桌面用它把增量实时画进已打开的子代理侧栏 tab。
	//
	// 为什么单开一个回调而不复用 OnEvent：OnEvent 进来会先过系统通知器，
	// 子会话的 turn.finished 会被当成普通任务完成去弹通知（子代理数量多，
	// 会刷屏）；且没有对应 tab 时还会落到主对话渲染分支。子事件只需要
	// 「有打开的子会话 tab 就写进去」，其余忽略。
	OnChildSessionEvent func(types.TurnEvent)
	// PrepareRunner 在 runner 取到之后、执行之前回调（会话级模型/权限档位热同步）。
	PrepareRunner func(sess *session.Session, runner agentsession.TurnRunner)
	// SetModeFor / SetModelFor 切换会话级权限档位与模型选择（宿主注入）。
	//
	// SetModelFor 目前只有 webapi 注入（Runtime.SetModelForSession）。
	// 桌面端不需要：它切换会话模型走的是「写 CurrentSession.ModelID + 下一轮
	// prepareRunner 按会话记录重建客户端」这条路径，本来就不经过 service。
	// 未注入时 SetSessionModel 会明确报错，而不是静默什么都不做。
	SetModeFor  func(sessionID, mode string)
	SetModelFor func(sessionID, providerID, modelID, reasoning string)
	// CheckpointInterval 是轮次进行中的中途落盘间隔（<= 0 用默认值，
	// 显式负数关闭）。见 agentsession.DefaultCheckpointInterval。
	CheckpointInterval time.Duration
}

// Service 实现 Agent 服务层。并发安全。
type Service struct {
	deps Deps
	hub  *eventHub

	mu   sync.Mutex
	idem map[string]string            // 幂等键(sessionID\x00key) → submissionID
	recs map[string]*submissionRecord // submissionID → 记录（完成即删）
	// drainMu 串行化「轮次收尾 + 队列续发」与用户触发的 kickDrain。
	// 没有它时，编辑解锁恰好落在 FinishTurn 与 OnFinished 之间，会在上一轮
	// 的 UI 收尾回调之前起跑下一轮，导致 RunningSessionID 被旧轮清空。
	drainMu sync.Mutex
	// subagentNotes 是后台子代理完成通知来源，由 Runtime.SetTurnService 注入。
	// wakeQueued 防止多个子代理同时完成时为同一会话重复提交唤醒轮次。
	subagentNotes SubagentNotificationSource
	// bgWakeSource 是空闲唤醒的完整通知源（子代理 + 后台 bash 的组合视图），
	// 由 Runtime.SetTurnService 一并注入；nil 时唤醒只看 subagentNotes。
	bgWakeSource BackgroundWakeSource
	wakeQueued   map[string]bool
	// memSessions 是无 Store 模式下的进程内会话表（多轮历史可积累）。
	memSessions map[string]*session.Session
	// subagentLister 提供子智能体实例表的只读视图，由 Runtime 注入。
	// 为 nil 时列表只返回存储层的历史记录（CLI / 测试场景）。
	subagentLister SubagentInstanceSource
	// viewedMu 保护 viewedAt / viewedEmitted：桌面「真实查看」某会话的时刻。
	// 进程内信号，不落盘（落盘会在异常退出后留下假的「已看过」）。
	viewedMu      sync.Mutex
	viewedAt      map[string]time.Time // 会话 → 最近一次真实查看时刻（列表接口读）
	viewedEmitted map[string]time.Time // 会话 → 最近一次广播时刻（节流用）
	// memRoutes 是无 RouteStore 模式下的进程内路由绑定（见 routes.go）。
	// 与 memSessions 一样只在退化路径使用。
	routesMu          sync.Mutex
	memRoutes         map[string]string // routeKey → sessionID
	routeFallbackOnce sync.Once
}

// New 创建服务层实例。
func New(deps Deps) *Service {
	if deps.Seats == nil {
		deps.Seats = agentsession.NewRegistry(0)
	}
	if deps.IdemStore == nil {
		// SQLite 会话库自带持久幂等表；JSON 文件/内存实现没有，静默退化。
		if ids, ok := deps.Store.(IdempotencyStore); ok {
			deps.IdemStore = ids
		}
	}
	if deps.RouteStore == nil {
		// 同上：SQLite 会话库自带 session_routes；其它实现退化为进程内映射。
		if rs, ok := deps.Store.(RouteStore); ok {
			deps.RouteStore = rs
		}
	}
	return &Service{
		deps:       deps,
		hub:        newEventHub(),
		idem:       make(map[string]string),
		recs:       make(map[string]*submissionRecord),
		wakeQueued: make(map[string]bool),
	}
}

// SetSubagentNotifications 注入后台子代理完成通知来源。
// 必须在服务开始接收子代理完成事件之前调用（Runtime.SetTurnService 里完成）。
func (s *Service) SetSubagentNotifications(src SubagentNotificationSource) {
	s.mu.Lock()
	s.subagentNotes = src
	s.mu.Unlock()
}

// SetBackgroundWakeSource 注入空闲唤醒的完整通知源（子代理 + 后台 bash）。
// 后台 bash 此前只有被动 drain：父轮结束后完成的通知没人取、也没人唤醒
// 空闲的父会话。注入组合视图后，WakeWithSubagentNotifications 对两类
// 通知一视同仁。
func (s *Service) SetBackgroundWakeSource(src BackgroundWakeSource) {
	s.mu.Lock()
	s.bgWakeSource = src
	s.mu.Unlock()
}

// Seats 暴露运行态注册表（宿主查询「谁在跑」用，与 UI 的 seat 视图同源）。
func (s *Service) Seats() *agentsession.Registry { return s.deps.Seats }

// checkpointInterval 决定本服务的中途落盘间隔。
//
// 三条规则：
//   - 宿主显式给了正数 → 用它；
//   - 显式负数 → 关闭（测试用，避免 ticker 干扰断言）；
//   - 零值（未设置）→ 有存储时用默认值，没有存储时不落盘。
func (s *Service) checkpointInterval() time.Duration {
	if s.deps.CheckpointInterval < 0 {
		return 0
	}
	if s.deps.CheckpointInterval > 0 {
		return s.deps.CheckpointInterval
	}
	if s.deps.Store == nil {
		return 0
	}
	return agentsession.DefaultCheckpointInterval
}

// Broker 暴露审批请求表（宿主接线 SetPermissionBroker 用）。
func (s *Service) Broker() *permission.RequestBroker { return s.deps.Broker }

// Subscription 是一条事件订阅。Close 解除订阅。
type Subscription struct {
	svc       *Service
	sessionID string
	sub       *subscription
}

// C 返回事件流。通道在 Close 后关闭。
func (m *Subscription) C() <-chan types.TurnEvent { return m.sub.ch }

// Close 解除订阅。幂等。
func (m *Subscription) Close() {
	if m == nil {
		return
	}
	m.svc.hub.unsubscribe(m.sessionID, m.sub)
}

// Subscribe 从 fromSeq 之后订阅某会话的事件：先重放事件环里
// (turnID, seq) 更晚的部分，再接实时流。fromSeq=0 表示只要新事件。
// 断线重连的标准姿势：先 Snapshot（拿 lastSeq）再 Subscribe(lastSeq)。
func (s *Service) Subscribe(sessionID string, fromSeq uint64) *Subscription {
	sub, replay := s.hub.subscribe(sessionID, fromSeq)
	// 重放走同一通道（缓冲足够 ringCap 条，不会挤掉实时流）。
	for _, ev := range replay {
		select {
		case sub.ch <- ev:
		default:
		}
	}
	return &Subscription{svc: s, sessionID: sessionID, sub: sub}
}

// SubscribeTurn 与 Subscribe 相同，但重放只覆盖指定轮次。
//
// 用途：手机端带快照的 lastTurnId 续订。旧语义下 fromSeq>0 会把更早的
// 完整轮次全部重放（它们已经在快照历史里，会把历史重复画一遍）；而
// fromSeq=0 又完全不重放（补不全正在跑的一轮）。限定轮次后：
//   - running：传 fromSeq=0，整轮重放，补全已发出的流式增量；
//   - 空闲：传 fromSeq=lastSeq，等价于不重放；
//
// 两种情况都不会带回旧轮。
func (s *Service) SubscribeTurn(sessionID, turnID string, fromSeq uint64) *Subscription {
	sub, replay := s.hub.subscribeTurn(sessionID, turnID, fromSeq)
	for _, ev := range replay {
		select {
		case sub.ch <- ev:
		default:
		}
	}
	return &Subscription{svc: s, sessionID: sessionID, sub: sub}
}

// EmitTurnEvent 把一条外部产生的事件送进会话事件环。
//
// 用途：子智能体的执行发生在自己的 child loop 里，事件不走本服务的
// runTurn（那里只盖章主轮次的 sink）。Runtime 注入的 sink 工厂用它把
// 子会话的增量转发进来，手机 / Web / 桌面因此能按子会话 ID 订阅到实时输出。
//
// 事件的 SessionID / Seq 已由调用方的 SeqSink 盖好；这里只负责入库与扇出。
func (s *Service) EmitTurnEvent(ev types.TurnEvent) {
	if s == nil || ev.SessionID == "" {
		return
	}
	s.hub.emit(ev)
	// 本地宿主快路径：桌面把子会话增量实时画进已打开的子代理侧栏 tab。
	// 远端（Web/手机）没有这个回调，走上面的 hub 扇出/订阅即可。
	if s.deps.OnChildSessionEvent != nil {
		s.deps.OnChildSessionEvent(ev)
	}
}

// EmitNotable 只向跨会话关注流扇出一条事件，不进会话事件环。
//
// 用于「桌面正在查看某会话」这类跨端信号：它不属于任何一轮的序号序列，
// 进会话环会污染 (turnId, seq) 的重放语义（Seq 恒为 0 的事件混进重放缓冲）。
func (s *Service) EmitNotable(ev types.TurnEvent) {
	if s == nil || ev.SessionID == "" {
		return
	}
	s.hub.fanOutNotable(ev)
}

// NotableStream 是一条跨会话的关注事件流（只含终态与交互请求）。
//
// 前端用它做全局通知/未读/角标：这些事实必须跨会话可见，
// 而会话级订阅只覆盖当前显示的那个会话。
type NotableStream struct {
	svc *Service
	sub *subscription
}

// C 返回事件流。通道在 Close 后关闭。
func (m *NotableStream) C() <-chan types.TurnEvent { return m.sub.ch }

// Close 解除订阅。幂等。
func (m *NotableStream) Close() {
	if m == nil {
		return
	}
	m.svc.hub.unsubscribeNotable(m.sub)
}

// SubscribeNotable 订阅所有会话的终态与交互请求事件。
//
// 不重放历史：跨会话的事件没有统一的 seq 基准（seq 在会话内单调、换轮归零），
// 重放语义不成立。前端需要的「现在有哪些未读/待办」从会话列表与 Snapshot 取。
func (s *Service) SubscribeNotable() *NotableStream {
	return &NotableStream{svc: s, sub: s.hub.subscribeNotable()}
}

// PendingInteraction 是 Snapshot 里的一条待处理交互（审批/提问/方案批准）。
type PendingInteraction struct {
	Kind      string          `json:"kind"` // "permission" | "question" | "plan.approval"
	RequestID string          `json:"requestId"`
	SessionID string          `json:"sessionId,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// Snapshot 是一个会话的完整恢复视图（gateway spec §4.3 已定：完整历史 + 分页后续补）。
type Snapshot struct {
	Session             *session.Session     `json:"session"`
	PendingInteractions []PendingInteraction `json:"pendingInteractions"`
	LastTurnID          string               `json:"lastTurnId,omitempty"`
	LastSeq             uint64               `json:"lastSeq,omitempty"`
	// TurnStartedAt 是当前轮次的真实起跑时刻（seat 记录的绝对时间）。
	//
	// 没有它，客户端「工作中 N 秒」只能从「我这次进入页面的时刻」起算：
	// 桌面已经跑了两分钟，手机点进去却从 0 开始数，看起来像刚起跑。
	// 有了它，桌面 / Web / 手机 / 断线重连都读到同一个起点。空闲时省略。
	TurnStartedAt time.Time `json:"turnStartedAt,omitzero"`
	// Running 报告此刻是否有轮次正在执行。
	//
	// 手机端必须有这个字段才能自愈：切后台时 SSE 会断，而 turn.finished
	// 可能正好断在那段窗口里。没有它，前端只能一直显示「生成中」——
	// 用户回到前台看到的是一个永远转不完的圈。
	// 有了它，恢复钩子重连后按真实状态校正 isGenerating。
	Running bool `json:"running"`
	// ReadOnly 表示这是一个只读会话（子智能体执行记录），客户端应隐藏输入区，
	// 并跳过 markRead / 提交 / 编辑 / 删除 / 重试等交互入口。
	//
	// 放在快照里而不是让客户端自己判断 session.taskType：手机端只认字段，
	// 让它去解析 TaskType 常量等于把内核语义复制到客户端。
	ReadOnly bool `json:"readOnly,omitempty"`
}

// Snapshot 返回会话快照：消息历史 + 待处理交互 + 续订点 (lastTurnID, lastSeq)。
func (s *Service) Snapshot(sessionID string) (Snapshot, error) {
	var sess *session.Session
	if s.deps.Store != nil {
		var err error
		sess, err = s.deps.Store.LoadSession(sessionID)
		if err != nil {
			return Snapshot{}, fmt.Errorf("load session %q: %w", sessionID, err)
		}
	}
	turnID, seq := s.hub.lastSeq(sessionID)
	snap := Snapshot{
		Session:             sess,
		PendingInteractions: s.pendingInteractions(sessionID),
		LastTurnID:          turnID,
		LastSeq:             seq,
		TurnStartedAt:       s.turnStartedAt(sessionID),
		Running:             s.isRunning(sessionID),
		ReadOnly:            sess != nil && sess.IsSubagent(),
	}
	return snap, nil
}

// turnStartedAt 返回当前轮次的起跑时刻；没有 seat 或没有在跑时为零值。
//
// 与 isRunning 同源（都读 seat），所以 running=true 时这里必然有一个有效时间，
// 客户端不必自己判断「读到 running 但没有起点」这种半态。
func (s *Service) turnStartedAt(sessionID string) time.Time {
	if s.deps.Seats == nil {
		return time.Time{}
	}
	seat := s.deps.Seats.Get(sessionID)
	if seat == nil {
		return time.Time{}
	}
	return seat.StartedAt()
}

// isRunning 报告该会话是否正在执行一轮。
//
// 读的是 seat 的权威状态，而不是前端事件推出来的印象：
// 事件可能丢（断线、后台被挂起），seat 的状态不会。
func (s *Service) isRunning(sessionID string) bool {
	if s.deps.Seats == nil {
		return false
	}
	seat := s.deps.Seats.Get(sessionID)
	if seat == nil {
		return false
	}
	return seat.State() == agentsession.SeatRunning
}

// pendingInteractions 汇总三个交互域的等待者（K1 的请求表 + 计划控制器）。
func (s *Service) pendingInteractions(sessionID string) []PendingInteraction {
	var out []PendingInteraction
	if s.deps.Broker != nil {
		for _, snap := range s.deps.Broker.Pending() {
			if sessionID != "" && snap.SessionID != sessionID {
				continue
			}
			payload := types.PermissionAskedPayload{
				RequestID: snap.RequestID,
				SessionID: snap.SessionID,
				ToolName:  snap.ToolName,
				Risk:      riskToken(snap.Risk),
				Reason:    snap.Reason,
				Input:     string(snap.Input),
			}
			out = append(out, PendingInteraction{
				Kind:      "permission",
				RequestID: snap.RequestID,
				SessionID: snap.SessionID,
				Payload:   marshalJSON(payload),
			})
		}
	}
	if s.deps.Plans != nil {
		if ctrl := s.deps.Plans(sessionID); ctrl != nil {
			if qs := ctrl.GetPendingQuestions(); len(qs) > 0 {
				payload := types.QuestionAskedPayload{
					RequestID: ctrl.CurrentAskRequestID(),
					SessionID: sessionID,
					Questions: questionPayloads(qs),
				}
				if deadline, ok := ctrl.PendingAskAutoResolveAt(); ok {
					payload.AutoResolveAt = deadline.UnixMilli()
				}
				out = append(out, PendingInteraction{
					Kind:      "question",
					RequestID: payload.RequestID,
					SessionID: sessionID,
					Payload:   marshalJSON(payload),
				})
			}
			if ctrl.GetStatus() == plan.StatusPendingReview {
				planText, allowed, _ := ctrl.GetPlan()
				payload := types.PlanApprovalAskedPayload{
					RequestID:      ctrl.CurrentApprovalRequestID(),
					SessionID:      sessionID,
					Plan:           planText,
					AllowedPrompts: allowedPromptPayloads(allowed),
				}
				out = append(out, PendingInteraction{
					Kind:      "plan.approval",
					RequestID: payload.RequestID,
					SessionID: sessionID,
					Payload:   marshalJSON(payload),
				})
			}
		}
	}
	return out
}

// RespondPermission 按 RequestID 答复工具审批。
// 过期/未知 ID 返回错误，绝不投给「当前」的等待者。
func (s *Service) RespondPermission(requestID string, d permission.Decision) error {
	if s.deps.Broker == nil {
		return fmt.Errorf("no permission broker wired")
	}
	if !s.deps.Broker.RespondPermission(requestID, d) {
		return fmt.Errorf("permission request %q is stale or unknown", requestID)
	}
	return nil
}

// RespondQuestions 按 RequestID 答复澄清提问。
func (s *Service) RespondQuestions(sessionID, requestID string, answers map[string]string) error {
	ctrl := s.controllerFor(sessionID)
	if ctrl == nil {
		return fmt.Errorf("no plan controller for session %q", sessionID)
	}
	if requestID == "" {
		requestID = ctrl.CurrentAskRequestID()
	}
	if !ctrl.SubmitAnswersByID(requestID, answers) {
		return fmt.Errorf("question request %q is stale or unknown", requestID)
	}
	return nil
}

// DeclineQuestions 按 RequestID 忽略澄清提问（用户点「忽略」，原文案的 decline）。
//
// 与 RespondQuestions(空 answers) 区分：空答案表示用户作答但未选任何项，
// 忽略表示用户放弃这一批澄清。内核据 Declined 给模型不同文案。
func (s *Service) DeclineQuestions(sessionID, requestID string) error {
	ctrl := s.controllerFor(sessionID)
	if ctrl == nil {
		return fmt.Errorf("no plan controller for session %q", sessionID)
	}
	if requestID == "" {
		requestID = ctrl.CurrentAskRequestID()
	}
	if !ctrl.DeclineAnswersByID(requestID) {
		return fmt.Errorf("question request %q is stale or unknown", requestID)
	}
	return nil
}

// RespondPlanApproval 按 RequestID 批准/驳回方案。approved=false 时 reason 说明来源。
func (s *Service) RespondPlanApproval(sessionID, requestID string, approved bool, reason string) error {
	ctrl := s.controllerFor(sessionID)
	if ctrl == nil {
		return fmt.Errorf("no plan controller for session %q", sessionID)
	}
	if requestID == "" {
		requestID = ctrl.CurrentApprovalRequestID()
	}
	if approved {
		if !ctrl.ApprovePlanByID(requestID) {
			return fmt.Errorf("plan approval request %q is stale or unknown", requestID)
		}
		return nil
	}
	if !ctrl.RejectPlanByID(requestID, reason) {
		return fmt.Errorf("plan approval request %q is stale or unknown", requestID)
	}
	return nil
}

// DeclinePlanApproval 显式忽略方案审批（Esc / 忽略），不携带修改意见。
//
// 与 RespondPlanApproval(approved=false, reason="") 的区别是语义：decline 会让
// ExitPlanMode 工具在结果闭合后结束本轮；普通 false+空 reason 仍按“未批准、
// 请继续修订”处理（旧调用方的兼容语义）。
func (s *Service) DeclinePlanApproval(sessionID, requestID string) error {
	ctrl := s.controllerFor(sessionID)
	if ctrl == nil {
		return fmt.Errorf("no plan controller for session %q", sessionID)
	}
	if requestID == "" {
		requestID = ctrl.CurrentApprovalRequestID()
	}
	if !ctrl.DeclinePlanByID(requestID) {
		return fmt.Errorf("plan approval request %q is stale or unknown", requestID)
	}
	return nil
}

// controllerFor 解析会话的计划控制器。
func (s *Service) controllerFor(sessionID string) *plan.Controller {
	if s.deps.Plans == nil {
		return nil
	}
	return s.deps.Plans(sessionID)
}

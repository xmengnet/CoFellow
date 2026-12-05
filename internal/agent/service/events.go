package service

// events.go：会话级事件中心——环形缓冲 + 断点订阅
// （kernel-ui-decoupling-spec.md §10.3）。
//
// 每个会话保留最近 ringCap 条 TurnEvent（按到达顺序），订阅者可以从任意
// fromSeq 之后续订：先重放缓冲，再接实时流。断线重连的 adapter
// （手机 / Bot）先取 Snapshot（含 lastSeq）再 Subscribe(lastSeq)，
// 缺口由此补齐——本地 UI 不需要它（直连 sink），远端靠它恢复。

import (
	"sync"

	"liyp.cc/cofellow/internal/core/types"
)

// ringCap 是每会话事件环的容量。超出丢最旧的：
// 事件是增量通道，完整事实永远可以从 Snapshot 重建。
const ringCap = 512

// subscription 是一条活动订阅。
type subscription struct {
	ch     chan types.TurnEvent
	closed bool
	// notableOnly 为真表示只接收「值得跨会话关注」的事件
	// （终态与三类交互请求）。供前端做全局通知，不需要正文增量。
	notableOnly bool
}

// sessionRing 是单个会话的事件环与订阅表。
type sessionRing struct {
	mu     sync.Mutex
	events []types.TurnEvent // 按到达顺序，最多 ringCap 条
	turnID string            // 当前轮（订阅重放过滤用）
	subs   map[*subscription]struct{}
}

// eventHub 管理所有会话的事件环，并支持一条跨会话的关注流。
type eventHub struct {
	mu       sync.Mutex
	sessions map[string]*sessionRing
	// watchers 是跨会话订阅者：只收 notable 事件（终态 + 交互请求）。
	//
	// 为什么需要独立的表：会话级订阅读的是各自 eventRing 的重放缓冲，
	// 而「哪个会话跑完了」这类事实必须跨会话可见——前端只订阅当前会话，
	// 侧栏与桌面通知需求却要覆盖全部会话（包括后台跑完的那些）。
	watchers map[*subscription]struct{}
}

func newEventHub() *eventHub {
	return &eventHub{
		sessions: make(map[string]*sessionRing),
		watchers: make(map[*subscription]struct{}),
	}
}

// isNotable 判断事件是否值得跨会话关注（供通知/未读/角标）。
//
// 正文增量与工具事件是高频的，全局广播它们既浪费带宽，也超出通知语义。
//
// settled（permission/question/plan.approval）也进关注流：它表示「这张卡
// 已经不用管了」。会话级订阅靠重放环里 asked → settled 抵消来撤卡，但手机端
// 只订阅跨会话关注流（不订阅每个会话的会话级流），PC 上答复审批后手机收不到
// settled，等待通知会一直挂着。广播 settled 让手机能精确撤销对应提醒。
// 它不会触发新的通知（Web/手机的通知决策对 settled 返回静默），只用于撤销。
func isNotable(kind types.EventKind) bool {
	switch kind {
	case types.EventTurnFinished, types.EventPermissionAsked,
		types.EventQuestionAsked, types.EventPlanApprovalAsked,
		types.EventPermissionSettled, types.EventQuestionSettled,
		types.EventPlanApprovalSettled,
		types.EventSessionViewed:
		return true
	}
	return false
}

// emit 入环并扇出。任何订阅者通道满时不阻塞轮次（丢最旧再投）。
func (h *eventHub) emit(ev types.TurnEvent) {
	if ev.SessionID == "" {
		return
	}
	h.mu.Lock()
	r := h.sessions[ev.SessionID]
	if r == nil {
		r = &sessionRing{subs: make(map[*subscription]struct{})}
		h.sessions[ev.SessionID] = r
	}
	h.mu.Unlock()

	r.mu.Lock()
	if ev.Kind == types.EventTurnStarted {
		r.turnID = ev.TurnID
	}
	r.events = append(r.events, ev)
	if len(r.events) > ringCap {
		r.events = r.events[len(r.events)-ringCap:]
	}
	for sub := range r.subs {
		if sub.closed {
			delete(r.subs, sub)
			continue
		}
		// 非阻塞投递：满则丢最旧，事件流不允许反压执行协程。
		select {
		case sub.ch <- ev:
		default:
			select {
			case <-sub.ch: // 丢最旧
			default:
			}
			select {
			case sub.ch <- ev:
			default:
			}
		}
	}
	r.mu.Unlock()

	// 跨会话扇出必须放在 r.mu 之外：subscribe 的加锁顺序是
	// h.mu → r.mu，这里是 r.mu → h.mu 的话就是 ABBA 死锁
	// （订阅与执行协程同时跑时会直接挂死整条事件链）。
	if isNotable(ev.Kind) {
		h.fanOutNotable(ev)
	}
}

// fanOutNotable 把事件投给所有跨会话订阅者。
//
// 与会话级订阅同样「满则丢最旧」：事件流绝不允许反压执行协程。
func (h *eventHub) fanOutNotable(ev types.TurnEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for w := range h.watchers {
		if w.closed {
			delete(h.watchers, w)
			continue
		}
		select {
		case w.ch <- ev:
		default:
			select {
			case <-w.ch:
			default:
			}
			select {
			case w.ch <- ev:
			default:
			}
		}
	}
}

// subscribe 从 fromSeq 之后订阅。
//
// 重放规则（seq 在轮内单调、换轮归零，见 types.SeqSink）：
//   - 仍是订阅时那一轮的事件：只重放 seq > fromSeq 的；
//   - 更新轮次的事件：全部重放（新轮 seq 重新计数，不能拿旧轮的 fromSeq 过滤）。
//
// fromSeq=0 表示只要新事件（不重放历史）。
func (h *eventHub) subscribe(sessionID string, fromSeq uint64) (*subscription, []types.TurnEvent) {
	h.mu.Lock()
	r := h.sessions[sessionID]
	if r == nil {
		r = &sessionRing{subs: make(map[*subscription]struct{})}
		h.sessions[sessionID] = r
	}
	h.mu.Unlock()

	sub := &subscription{ch: make(chan types.TurnEvent, ringCap)}
	r.mu.Lock()
	var replay []types.TurnEvent
	if fromSeq > 0 {
		baseTurn := r.turnID
		for _, ev := range r.events {
			if ev.TurnID != baseTurn || ev.Seq > fromSeq {
				replay = append(replay, ev)
			}
		}
	}
	r.subs[sub] = struct{}{}
	r.mu.Unlock()
	return sub, replay
}

// subscribeTurn 只重放指定轮次的事件（seq > fromSeq），再接实时流。
//
// 与 subscribe 的差别：
//   - 不会带回更早的完整轮次（它们通常已经在客户端快照里）；
//   - fromSeq=0 表示整轮重放，用于补全正在运行的一轮已发出的增量；
//   - turnID 为空时退化为旧语义。
func (h *eventHub) subscribeTurn(sessionID, turnID string, fromSeq uint64) (*subscription, []types.TurnEvent) {
	if turnID == "" {
		return h.subscribe(sessionID, fromSeq)
	}
	h.mu.Lock()
	r := h.sessions[sessionID]
	if r == nil {
		r = &sessionRing{subs: make(map[*subscription]struct{})}
		h.sessions[sessionID] = r
	}
	h.mu.Unlock()

	sub := &subscription{ch: make(chan types.TurnEvent, ringCap)}
	r.mu.Lock()
	var replay []types.TurnEvent
	for _, ev := range r.events {
		if ev.TurnID == turnID && ev.Seq > fromSeq {
			replay = append(replay, ev)
		}
	}
	r.subs[sub] = struct{}{}
	r.mu.Unlock()
	return sub, replay
}

// lastSeq 返回当前轮已发出的最大 seq 与轮次 ID，供 Snapshot 对齐续订点。
func (h *eventHub) lastSeq(sessionID string) (turnID string, seq uint64) {
	h.mu.Lock()
	r := h.sessions[sessionID]
	h.mu.Unlock()
	if r == nil {
		return "", 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.events) - 1; i >= 0; i-- {
		if r.events[i].TurnID == r.turnID {
			return r.turnID, r.events[i].Seq
		}
	}
	return r.turnID, 0
}

// unsubscribe 撤销订阅并关闭通道。
func (h *eventHub) unsubscribe(sessionID string, sub *subscription) {
	h.mu.Lock()
	r := h.sessions[sessionID]
	h.mu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	if !sub.closed {
		sub.closed = true
		close(sub.ch)
	}
	delete(r.subs, sub)
	r.mu.Unlock()
}

// SubscribeNotable 订阅所有会话的「值得关注」事件（终态 + 三类交互请求）。
//
// 与 Subscribe 的区别：那条按会话、可从 seq 重放；这条跨会话、只推实时 notable
// 事件，不支持重放。用途是前端做全局通知/未读/角标——它需要知道别的会话
// 有没有跑完，但不需要重放历史（历史事实在 Snapshot 与会话列表里）。
func (h *eventHub) subscribeNotable() *subscription {
	sub := &subscription{ch: make(chan types.TurnEvent, ringCap), notableOnly: true}
	h.mu.Lock()
	if h.watchers == nil {
		h.watchers = make(map[*subscription]struct{})
	}
	h.watchers[sub] = struct{}{}
	h.mu.Unlock()
	return sub
}

// unsubscribeNotable 撤销跨会话订阅并关闭通道。
func (h *eventHub) unsubscribeNotable(sub *subscription) {
	h.mu.Lock()
	if sub != nil && !sub.closed {
		sub.closed = true
		close(sub.ch)
	}
	delete(h.watchers, sub)
	h.mu.Unlock()
}

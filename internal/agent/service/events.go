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

	"zcode-go/internal/core/types"
)

// ringCap 是每会话事件环的容量。超出丢最旧的：
// 事件是增量通道，完整事实永远可以从 Snapshot 重建。
const ringCap = 512

// subscription 是一条活动订阅。
type subscription struct {
	ch     chan types.TurnEvent
	closed bool
}

// sessionRing 是单个会话的事件环与订阅表。
type sessionRing struct {
	mu     sync.Mutex
	events []types.TurnEvent // 按到达顺序，最多 ringCap 条
	turnID string            // 当前轮（订阅重放过滤用）
	subs   map[*subscription]struct{}
}

// eventHub 管理所有会话的事件环。
type eventHub struct {
	mu       sync.Mutex
	sessions map[string]*sessionRing
}

func newEventHub() *eventHub {
	return &eventHub{sessions: make(map[string]*sessionRing)}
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

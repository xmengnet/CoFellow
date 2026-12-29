package adapter

import (
	"context"
	"time"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
)

// projectorStopTimeout 是停投影器时等它退出的上限。
const projectorStopTimeout = time.Second

// textFlushInterval 是正文/思考增量的合并窗口。
//
// 模型 SSE 一个 chunk 一帧，逐帧发 JSON-RPC 会让编辑器主线程被高频小包
// 拖慢；攒 16ms（约一帧）再发，肉眼仍是逐字流式，帧数却降一个量级。
const textFlushInterval = 16 * time.Millisecond

// startProjector 为会话挂一个**常驻**投影器。
//
// 为什么常驻而不是按 prompt 订阅：后台子代理/后台 bash 完成后，内核会起一个
// 「唤醒轮次」把结果交给模型——它没有对应的 session/prompt，按 prompt 订阅
// 就永远看不到这一轮的输出（客户端要等 session/load 重放才出现）。
//
// 常驻之后，会话里发生的每一轮（用户 prompt、排队续发、后台唤醒）都会被投影。
func (a *Agent) startProjector(st *sessionState) {
	if a.cfg.Service == nil {
		return
	}
	sub := a.cfg.Service.Subscribe(st.id, 0)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	st.setProjector(cancel, done)

	go func() {
		defer close(done)
		defer sub.Close()

		var timer *time.Timer
		var timerC <-chan time.Time
		stopTimer := func() {
			if timer != nil {
				timer.Stop()
				timer = nil
				timerC = nil
			}
		}
		flush := func() {
			stopTimer()
			a.flushDeltas(st)
		}

		for {
			select {
			case <-ctx.Done():
				flush()
				return
			case ev, ok := <-sub.C():
				if !ok {
					flush()
					return
				}
				// 正文/思考增量先入缓冲，攒够一个窗口再发；其余事件到来前
				// 必须先冲刷，保证「工具卡/轮次结束」不会插到正文前面。
				if ev.Kind == types.EventText || ev.Kind == types.EventReasoning {
					a.bufferDelta(st, ev)
					if timer == nil {
						timer = time.NewTimer(textFlushInterval)
						timerC = timer.C
					}
					continue
				}
				flush()
				a.project(st, ev)
				if ev.Kind == types.EventTurnFinished {
					st.markTurnProjected(ev.TurnID)
				}
			case <-timerC:
				timer = nil
				timerC = nil
				a.flushDeltas(st)
			}
		}
	}()
}

// bufferDelta 把一条正文/思考增量放进会话缓冲。
func (a *Agent) bufferDelta(st *sessionState, ev types.TurnEvent) {
	var p types.DeltaPayload
	if ev.DecodePayload(&p) != nil || p.Text == "" {
		return
	}
	if ev.Kind == types.EventReasoning {
		st.appendThought(p.Text)
		return
	}
	st.appendText(p.Text)
}

// flushDeltas 把缓冲的正文/思考增量发出去。
func (a *Agent) flushDeltas(st *sessionState) {
	if text := st.takeText(); text != "" {
		a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateAgentMessageChunk, st.agentMessageID(), acp.TextBlock(text)))
	}
	if thought := st.takeThought(); thought != "" {
		a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateAgentThoughtChunk, st.thoughtMessageID(), acp.TextBlock(thought)))
	}
}

// stopProjector 停掉会话的常驻投影器。
func (a *Agent) stopProjector(st *sessionState) {
	cancel, done := st.takeProjector()
	if cancel == nil {
		return
	}
	cancel()
	select {
	case <-done:
	case <-time.After(projectorStopTimeout):
		a.logf("acp: 会话 %s 的投影器未在 %s 内退出", st.id, projectorStopTimeout)
	}
}

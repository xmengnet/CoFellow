package adapter

import (
	"context"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// projectorStopTimeout 是停投影器时等它退出的上限。
const projectorStopTimeout = time.Second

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
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-sub.C():
				if !ok {
					return
				}
				a.project(st, ev)
				if ev.Kind == types.EventTurnFinished {
					st.markTurnProjected(ev.TurnID)
				}
			}
		}
	}()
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

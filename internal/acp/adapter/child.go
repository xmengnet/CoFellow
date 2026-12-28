package adapter

import (
	"context"
	"sync"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
)

// childSub 是一条子会话投影订阅。
type childSub struct {
	parentID string
	cancel   context.CancelFunc
}

// childProjections 管理「把子会话的事件转发给客户端」的订阅。
//
// 为什么需要：ACP 规定子代理的消息/思考/工具调用以**普通 session/update**
// 到达，只是 params.sessionId 换成子会话 ID。父会话的事件流里没有这些内容，
// 所以适配层要单独订阅子会话。
type childProjections struct {
	mu   sync.Mutex
	subs map[string]childSub // agentID → 订阅
}

func (c *childProjections) track(agentID, parentID string, cancel context.CancelFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.subs == nil {
		c.subs = make(map[string]childSub)
	}
	c.subs[agentID] = childSub{parentID: parentID, cancel: cancel}
}

func (c *childProjections) stop(agentID string) {
	c.mu.Lock()
	sub, ok := c.subs[agentID]
	delete(c.subs, agentID)
	c.mu.Unlock()
	if ok {
		sub.cancel()
	}
}

// stopByParent 停掉某个父会话下的全部子会话投影（会话关闭/删除时调用）。
func (c *childProjections) stopByParent(parentID string) {
	c.mu.Lock()
	var cancels []context.CancelFunc
	for id, sub := range c.subs {
		if sub.parentID == parentID {
			cancels = append(cancels, sub.cancel)
			delete(c.subs, id)
		}
	}
	c.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// startChildProjection 宣告子会话、发父→子消息，并开始转发子会话事件。
//
// 顺序是规范硬要求：宣告用的 subagent_update 必须先于任何带子会话 ID 的
// 请求或通知。所以这里先发 subagent_update（由调用方在 handleSubagentEvent
// 里完成），再发 session_message，最后才订阅子会话。
func (a *Agent) startChildProjection(parent *sessionState, p types.SubagentEventPayload) {
	if p.ChildSessionID == "" || a.cfg.Service == nil {
		return
	}
	// 父 → 子：把任务描述作为一条「发给子会话」的消息写进子会话 transcript。
	// 规范 SHOULD：不要把父给子的消息报成 user_message_chunk。
	if p.Prompt != "" {
		msgID := "msg_parent_" + p.AgentID
		a.sendUpdateTo(p.ChildSessionID, acp.NewSessionMessage(
			msgID, parent.id, p.ChildSessionID,
			[]acp.ContentBlock{acp.TextBlock(p.Prompt)},
		))
	}

	sub := a.cfg.Service.Subscribe(p.ChildSessionID, 0)
	ctx, cancel := context.WithCancel(context.Background())
	a.children.track(p.AgentID, parent.id, cancel)

	go func() {
		defer sub.Close()
		// 自己清理登记：子代理的 finished 事件可能早于子会话的
		// turn.finished 到达，不能在那时就 cancel（会截断最后一段输出）。
		defer a.children.stop(p.AgentID)
		// 子会话有自己的会话状态：messageId、工具卡表都按它隔离。
		child := newSessionState(p.ChildSessionID, "")
		myTurn := ""
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-sub.C():
				if !ok {
					return
				}
				// 只投影本轮：子代理可能被 SendMessage 续跑，多轮之间要分开。
				if ev.TurnID != "" {
					if myTurn == "" {
						myTurn = ev.TurnID
					} else if ev.TurnID != myTurn {
						continue
					}
				}
				a.project(child, ev)
				if ev.Kind == types.EventTurnFinished {
					return
				}
			}
		}
	}()
}

// stopChildProjection 停掉某个子代理的投影（子代理结束时调用）。
func (a *Agent) stopChildProjection(agentID string) {
	a.children.stop(agentID)
}

// stopChildProjectionsFor 停掉某个父会话下的全部子代理投影。
func (a *Agent) stopChildProjectionsFor(parentID string) {
	a.children.stopByParent(parentID)
}

// sendUpdateTo 向指定会话发一条 session/update。
//
// 与 sendUpdate 的区别：目标会话不一定是本适配层登记过的会话（子会话由
// 内核创建，适配层只订阅它），所以直接按 ID 发。
func (a *Agent) sendUpdateTo(sessionID string, update any) {
	if sessionID == "" {
		return
	}
	if err := a.conn.Notify("session/update", acp.SessionUpdateParams{
		SessionID: sessionID,
		Update:    update,
	}); err != nil {
		a.logf("acp: 发送 session/update 失败（会话 %s）：%v", sessionID, err)
	}
}

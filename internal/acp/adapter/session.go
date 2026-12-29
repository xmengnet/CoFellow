// Package adapter 把 CoFellow 的 Agent 服务层接到 ACP 协议上。
//
// 分层：internal/acp 只懂 JSON-RPC 与协议类型；本包懂 CoFellow 的会话、
// 事件与工具，负责把「命令进 / 事件出」翻译成 ACP 的方法与通知。
//
// 规格见 docs/kernel/acp-adapter-spec.md。
package adapter

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
)

// sessionState 是一个 ACP 会话的适配层状态。
//
// 只放「投影需要、内核不关心」的东西：当前轮次、消息 ID、已建卡的工具调用。
// 会话本身的事实（历史、模型、权限档位）一律以 Store / Service 为准，
// 这里不复制，避免两份状态打架。
type sessionState struct {
	// id 同时是 ACP sessionId 与内部 session ID（见规格 §3.1）。
	id  string
	cwd string

	mu         sync.Mutex
	turnID     string
	cancelled  bool
	running    bool
	agentMsg   string
	thoughtMsg string
	// cards 记录已经发过 tool_call 的调用 ID：tool_call_update 之前必须先建卡，
	// 否则客户端会丢弃孤儿更新。
	cards map[string]bool
	// lastStop 是最近一轮的结束原因，供 prompt 响应读取。
	lastStop acp.StopReason
	// titleTried 表示已经尝试过生成标题（只做一次）。
	titleTried bool
	// projectorCancel/projectorDone 是常驻投影器的生命周期。
	projectorCancel context.CancelFunc
	projectorDone   chan struct{}
	// projectedTurn 是最近一个「已投影完 turn.finished」的轮次 ID。
	// prompt 响应必须等它等于自己的轮次，保证 update 先于响应发出。
	projectedTurn string
	projectedCh   chan struct{}
	// pendingCitations 是本轮累积的引用角标，turn.finished 时统一附在正文后。
	pendingCitations []types.Citation
	// pendingText / pendingThought 是尚未发出的正文/思考增量。
	//
	// 投影器按 textFlushInterval 合并一次再发：模型 SSE 一个 chunk 一帧，
	// 逐帧发 JSON-RPC 会让编辑器主线程被高频小包拖慢（桌面端是进程内消费，
	// 没有这层序列化与管道开销）。
	pendingText    strings.Builder
	pendingThought strings.Builder
	// promptCancel 是当前 prompt 的 ctx 取消函数。
	//
	// session/cancel 必须能取消**排队中**的提交：只调 InterruptWithReason
	// 对排队项无效（没有在跑的轮次），取消会被静默丢弃、排队项照常跑完。
	promptCancel context.CancelFunc
}

func newSessionState(id, cwd string) *sessionState {
	return &sessionState{
		id:          id,
		cwd:         cwd,
		cards:       make(map[string]bool),
		projectedCh: make(chan struct{}),
	}
}

// setProjector 登记常驻投影器。
func (s *sessionState) setProjector(cancel context.CancelFunc, done chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projectorCancel = cancel
	s.projectorDone = done
}

// takeProjector 取走并清空投影器句柄。
func (s *sessionState) takeProjector() (context.CancelFunc, chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cancel, done := s.projectorCancel, s.projectorDone
	s.projectorCancel, s.projectorDone = nil, nil
	return cancel, done
}

// markTurnProjected 记录「这一轮的 turn.finished 已投影完」并唤醒等待方。
func (s *sessionState) markTurnProjected(turnID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projectedTurn = turnID
	if s.projectedCh != nil {
		close(s.projectedCh)
	}
	s.projectedCh = make(chan struct{})
}

// waitTurnProjected 等指定轮次投影完（turn.finished 已处理）。
//
// 规范要求 session/prompt 的响应在所有 session/update 之后发出；
// 投影是异步的，不等就会出现「响应先到、正文后到」。
func (s *sessionState) waitTurnProjected(turnID string, timeout time.Duration) bool {
	if turnID == "" {
		return false
	}
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		ok := s.projectedTurn == turnID
		ch := s.projectedCh
		s.mu.Unlock()
		if ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ch:
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// addCitations 累积本轮引用角标。
func (s *sessionState) addCitations(cs []types.Citation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingCitations = append(s.pendingCitations, cs...)
}

// takeCitations 取走并清空本轮引用角标。
func (s *sessionState) takeCitations() []types.Citation {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.pendingCitations
	s.pendingCitations = nil
	return out
}

// appendText 累积正文增量（投影器合并发送）。
func (s *sessionState) appendText(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingText.WriteString(text)
}

// appendThought 累积思考增量（投影器合并发送）。
func (s *sessionState) appendThought(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingThought.WriteString(text)
}

// takeText 取走并清空待发正文。
func (s *sessionState) takeText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.pendingText.String()
	s.pendingText.Reset()
	return out
}

// takeThought 取走并清空待发思考。
func (s *sessionState) takeThought() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.pendingThought.String()
	s.pendingThought.Reset()
	return out
}

// beginTurn 重置一轮的投影状态。
func (s *sessionState) beginTurn(turnID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turnID = turnID
	s.cancelled = false
	s.running = true
	s.agentMsg = "msg_agent_" + turnID
	s.thoughtMsg = "msg_thought_" + turnID
	s.cards = make(map[string]bool)
}

// finishTurn 记录结束原因并清空运行态。
func (s *sessionState) finishTurn(stop acp.StopReason) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	s.lastStop = stop
}

// markTitleTried 标记「已尝试生成标题」，返回是否是第一次。
func (s *sessionState) markTitleTried() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.titleTried {
		return false
	}
	s.titleTried = true
	return true
}

// setPromptCancel 登记当前 prompt 的取消函数。
func (s *sessionState) setPromptCancel(cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.promptCancel = cancel
}

// takePromptCancel 取走并清空取消函数（session/cancel 用）。
func (s *sessionState) takePromptCancel() context.CancelFunc {
	s.mu.Lock()
	defer s.mu.Unlock()
	cancel := s.promptCancel
	s.promptCancel = nil
	return cancel
}

// setIdle 清掉运行态。用于「轮次没能正常收尾」的兜底路径，
// 否则下一次 prompt 会误判「已有轮次在跑」。
func (s *sessionState) setIdle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
}

func (s *sessionState) agentMessageID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agentMsg == "" {
		return "msg_agent"
	}
	return s.agentMsg
}

func (s *sessionState) thoughtMessageID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.thoughtMsg == "" {
		return "msg_thought"
	}
	return s.thoughtMsg
}

func (s *sessionState) markCancelled() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelled = true
}

func (s *sessionState) isCancelled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelled
}

func (s *sessionState) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *sessionState) markCard(callID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cards[callID] = true
}

func (s *sessionState) hasCard(callID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cards[callID]
}

// stopReason 返回最近一轮的结束原因。
func (s *sessionState) stopReason() acp.StopReason {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastStop == "" {
		return acp.StopEndTurn
	}
	return s.lastStop
}

// String 便于日志定位。
func (s *sessionState) String() string {
	return fmt.Sprintf("acp-session(%s)", s.id)
}

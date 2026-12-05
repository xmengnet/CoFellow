package subagent

import (
	"encoding/json"
	"strconv"
	"sync"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件把 SubagentEvent 映射成标准的 TurnEvent，让子会话的记录能走
// 与主对话完全相同的订阅链路（Snapshot + SSE /api/sessions/{id}/events）。
//
// 为什么不新造一套子智能体流协议：
//   手机 / Web / 桌面的渲染器都已经只认 TurnEvent；一旦另开协议，
//   三端都要各写一遍「子智能体增量怎么合并」。把子智能体的执行当成
//   一条普通的子会话轮次，客户端零改动就能复用现成的对话渲染。

// SetTurnSinkFactory 注入「按子会话 ID 造事件 sink」的工厂。
//
// 为什么要工厂而不是直接给一个 TurnSink：
//
//	事件必须带 SessionID（子会话 ID），而 SessionID 要等记录器 Start 之后
//	才知道；同时每个子会话需要独立的 Seq 计数（SeqSink 持有 turnID 与 seq）。
//	Runtime 注入的工厂内部把事件写进 Service 的事件环，桌面/Web/手机
//	因此都能按子会话 ID 订阅。
//
// 为 nil 时不产生子会话事件（CLI / 无头场景）。
func (m *Manager) SetTurnSinkFactory(fn func(sessionID string) types.TurnSink) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turnSinkFactory = fn
}

// SetSessionRecorder 注入子会话记录器（见 recorder.go）。
// 为 nil 时不落盘。
func (m *Manager) SetSessionRecorder(rec SessionRecorder) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recorder = rec
}

// SetSessionLoader 注入子会话冷恢复入口（见 recorder.go）。
// 为 nil 时未知 agentID 仍按 not found 处理。
func (m *Manager) SetSessionLoader(loader SessionLoader) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionLoader = loader
}

// SubagentOutputFile 返回子代理 transcript 的可读输出文件路径。
//
// 只在记录器实现了 OutputFileProvider 时可用；未落盘、未实现或文件尚未
// 生成时返回 ok=false，调用方据此退化为 TaskOutput 指引。
func (m *Manager) SubagentOutputFile(agentID string) (string, bool) {
	sessionID := m.subagentSessionID(agentID)
	if sessionID == "" {
		return "", false
	}
	rec, _ := m.recorderSnapshot()
	provider, ok := rec.(OutputFileProvider)
	if !ok || provider == nil {
		return "", false
	}
	return provider.SubagentOutputFile(sessionID)
}

// recorderSnapshot 取当前记录器与 sink 工厂（锁内一次读完，避免调用点各自加锁）。
func (m *Manager) recorderSnapshot() (SessionRecorder, func(string) types.TurnSink) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.recorder, m.turnSinkFactory
}

// bindSubagentSession 创建子会话并登记它的事件转发器。
//
// 失败时只返回空串：落盘是旁路能力，不能让磁盘或库的问题打断正在跑的子智能体。
// 调用方（Spawn）拿到空串后照常执行，只是这次执行不可回看。
func (m *Manager) bindSubagentSession(info SubagentSessionInfo) string {
	rec, factory := m.recorderSnapshot()
	if rec == nil {
		return ""
	}
	sessionID, err := rec.Start(info)
	if err != nil || sessionID == "" {
		return ""
	}

	m.registerTurnSink(info.AgentID, sessionID, 0, factory)
	return sessionID
}

// registerTurnSink 把实例的事件接到一条已有子会话上。
//
// turnBase 是轮次序号的起点：新会话从 0 开始；冷恢复的会话已经有过若干轮，
// 调用方必须传入一个不小于历史轮数的下界，否则续跑会复用旧 TurnID，
// 客户端会把两次执行合并成同一轮。
func (m *Manager) registerTurnSink(agentID, sessionID string, turnBase int, factory func(string) types.TurnSink) {
	if sessionID == "" {
		return
	}
	sink := &subagentTurnSink{sessionID: sessionID, turnSeq: turnBase}
	if factory != nil {
		// 工厂返回的是通用 TurnSink；这里只接受 SeqSink（它顺便负责
		// 盖章 Seq 与 TurnID），其它实现退化为「只落盘、不广播」。
		if seq, ok := factory(sessionID).(*types.SeqSink); ok {
			sink.seqSink = seq
		}
	}

	m.mu.Lock()
	if m.turnSinks == nil {
		m.turnSinks = make(map[string]*subagentTurnSink)
	}
	m.turnSinks[agentID] = sink
	m.mu.Unlock()
}

// subagentSessionID 返回某个实例当前的子会话 ID（空表示未落盘）。
func (m *Manager) subagentSessionID(agentID string) string {
	m.mu.RLock()
	sink := m.turnSinks[agentID]
	m.mu.RUnlock()
	if sink == nil {
		return ""
	}
	return sink.sessionID
}

// turnSinkFor 返回某个实例的事件转发器（nil 表示未落盘）。
func (m *Manager) turnSinkFor(agentID string) *subagentTurnSink {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.turnSinks[agentID]
}

// releaseSubagentSession 清掉实例的子会话登记（实例被淘汰后不再转发）。
func (m *Manager) releaseSubagentSession(agentID string) {
	m.mu.Lock()
	delete(m.turnSinks, agentID)
	m.mu.Unlock()
}

// subagentTurnSink 汇总一个子智能体实例的事件，并转成子会话的 TurnEvent。
//
// 为什么需要轮次序号：一个子智能体可以被 SendMessage 续跑多次，每次续跑
// 在子会话里都是一轮新对话。TurnID 必须换，客户端才会把它当成新轮次
// （SeqSink 也靠 TurnID 变化把 Seq 归零）。
type subagentTurnSink struct {
	mu        sync.Mutex
	sessionID string
	// seqSink 负责盖章 Seq 与 SessionID；nil 表示没有订阅者（只落盘）。
	seqSink *types.SeqSink
	// turnSeq 是本实例的第几轮（从 0 开始，Started 时自增）。
	turnSeq int
	// toolNames 记录 callID → 工具名：ToolEnd 事件不带工具名时回填。
	toolNames map[string]string
}

// turnIDFor 返回第 n 轮的子会话 TurnID。
//
// 用 "agent_x#2" 而不是随机值：同一实例的轮次序号单调，重连后
// 客户端按 TurnID 判断「这是不是新轮」能稳定复现。
func turnIDFor(agentID string, n int) string {
	return agentID + "#" + strconv.Itoa(n)
}

// toolCallKey 返回工具事件的关联键。
//
// 子智能体事件没有独立的 callID 字段（工具卡只需要「最近一个工具」），
// 但子会话渲染需要 tool.start / tool.end 配对。用「步号 + 工具名」构造：
// 同一子智能体内步号单调，同一步里同名工具不会并发出现两次。
func toolCallKey(step int, tool string) string {
	key := "s" + strconv.Itoa(step)
	if tool != "" {
		key += "-" + tool
	}
	return key
}

// emit 把一条子智能体事件映射成 TurnEvent。
//
// 映射规则（与主循环的事件语义保持一致）：
//   - Started   → turn.started（新轮次，turnSeq 自增）
//   - Text      → text.delta
//   - ToolStart → tool.start（带 step / callId / name / input）
//   - ToolEnd   → tool.end（带 output / error）
//   - Finished  → turn.finished（带状态与报告）
func (s *subagentTurnSink) emit(ev SubagentEvent) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.seqSink == nil {
		s.mu.Unlock()
		return
	}
	if s.toolNames == nil {
		s.toolNames = make(map[string]string)
	}
	if ev.Kind == EventStarted {
		s.turnSeq++
	}
	turnID := turnIDFor(ev.AgentID, s.turnSeq)
	sink := s.seqSink

	callID := toolCallKey(ev.Step, ev.Tool)
	toolName := ev.Tool
	switch ev.Kind {
	case EventToolStart:
		if toolName != "" {
			s.toolNames[callID] = toolName
		}
	case EventToolEnd:
		if toolName == "" {
			toolName = s.toolNames[callID]
		}
	}
	s.mu.Unlock()

	var (
		kind    types.EventKind
		payload any
	)
	switch ev.Kind {
	case EventStarted:
		kind = types.EventTurnStarted
		payload = types.TurnStartedPayload{}
	case EventText:
		if ev.Text == "" {
			return
		}
		kind = types.EventText
		payload = types.DeltaPayload{Text: ev.Text}
	case EventToolStart:
		kind = types.EventToolStart
		payload = types.ToolStartPayload{
			Step:   ev.Step,
			CallID: callID,
			Name:   toolName,
			Input:  ev.Input,
		}
	case EventToolEnd:
		kind = types.EventToolEnd
		payload = types.ToolEndPayload{
			Step:   ev.Step,
			CallID: callID,
			Name:   toolName,
			Output: ev.Output,
			Err:    ev.Err,
		}
	case EventFinished:
		kind = types.EventTurnFinished
		status := "completed"
		switch ev.Status {
		case StatusFailed:
			status = "error"
		case StatusKilled:
			// 被显式停止不是「跑挂了」：子会话详情按取消收尾，不显示成红色错误。
			status = "cancelled"
		}
		payload = types.TurnFinishedPayload{
			Status:     status,
			ErrMessage: ev.Err,
		}
	default:
		return
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		// 与 types.EmitTurnEvent 同口径：一处 payload 编码失败不能打断执行。
		raw = nil
	}
	sink.Emit(types.TurnEvent{
		SessionID: s.sessionID,
		TurnID:    turnID,
		Kind:      kind,
		Payload:   raw,
	})
}

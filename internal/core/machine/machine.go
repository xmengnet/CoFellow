package machine

import (
	"fmt"
	"sync"
)

// TurnPhase 定义一轮交互（Turn）内部经历的生命周期阶段
type TurnPhase string

const (
	PhaseIdle                  TurnPhase = "idle"
	PhaseProcessingInput       TurnPhase = "processing_input"
	PhaseAwaitingModelResponse TurnPhase = "awaiting_model_response"
	PhaseStreaming             TurnPhase = "streaming"
	PhaseSchedulingTools       TurnPhase = "scheduling_tools"
	PhaseAwaitingPermission    TurnPhase = "awaiting_permission"
	PhaseExecutingTools        TurnPhase = "executing_tools"
	PhaseAggregatingResults    TurnPhase = "aggregating_results"
	PhaseCompleting            TurnPhase = "completing"
	PhaseError                 TurnPhase = "error"
)

// PhaseListener 阶段转移回调函数
type PhaseListener func(from, to TurnPhase)

// TurnMachine 负责管理单轮 Turn 的生命周期状态转移，确保状态单向流动与一致性
type TurnMachine struct {
	mu        sync.RWMutex
	phase     TurnPhase
	listeners []PhaseListener
}

// NewTurnMachine 构造初始状态为 PhaseIdle 的状态机
func NewTurnMachine() *TurnMachine {
	return &TurnMachine{
		phase: PhaseIdle,
	}
}

// Phase 获取当前阶段
func (m *TurnMachine) Phase() TurnPhase {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.phase
}

// AddListener 注册状态变化监听器
func (m *TurnMachine) AddListener(listener PhaseListener) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listeners = append(m.listeners, listener)
}

// CanTransition 判断是否允许向目标阶段转移
func (m *TurnMachine) CanTransition(target TurnPhase) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.canTransitionLocked(target)
}

func (m *TurnMachine) canTransitionLocked(target TurnPhase) bool {
	// 任何阶段发生严重异常均可转向 PhaseError
	if target == PhaseError {
		return m.phase != PhaseError
	}

	switch m.phase {
	case PhaseIdle:
		return target == PhaseProcessingInput

	case PhaseProcessingInput:
		return target == PhaseAwaitingModelResponse

	case PhaseAwaitingModelResponse:
		return target == PhaseStreaming

	case PhaseStreaming:
		// 流式结束后，如果有工具则调度工具，没有工具则直接进入结算完成
		return target == PhaseSchedulingTools || target == PhaseCompleting

	case PhaseSchedulingTools:
		// 需要用户审批则进入 AwaitingPermission，纯只读/已授权则直接执行
		return target == PhaseAwaitingPermission || target == PhaseExecutingTools

	case PhaseAwaitingPermission:
		// 用户审批完成或拒绝均转向执行/结果结算
		return target == PhaseExecutingTools

	case PhaseExecutingTools:
		return target == PhaseAggregatingResults

	case PhaseAggregatingResults:
		// 聚合工具结果后，若继续迭代则回到 ProcessingInput，否则完成
		return target == PhaseProcessingInput || target == PhaseCompleting

	case PhaseCompleting:
		// 完成后重置回 Idle
		return target == PhaseIdle

	case PhaseError:
		// 错误处理后重置回 Idle
		return target == PhaseIdle

	default:
		return false
	}
}

// Transition 执行状态转移，若转移非法则返回带有上下文的错误
func (m *TurnMachine) Transition(target TurnPhase) error {
	m.mu.Lock()
	if !m.canTransitionLocked(target) {
		current := m.phase
		m.mu.Unlock()
		return fmt.Errorf("invalid turn phase transition from %q to %q", current, target)
	}

	from := m.phase
	m.phase = target
	listeners := make([]PhaseListener, len(m.listeners))
	copy(listeners, m.listeners)
	m.mu.Unlock()

	for _, l := range listeners {
		l(from, target)
	}
	return nil
}

// Reset 强制将状态机重置回 PhaseIdle
func (m *TurnMachine) Reset() {
	m.mu.Lock()
	from := m.phase
	m.phase = PhaseIdle
	listeners := make([]PhaseListener, len(m.listeners))
	copy(listeners, m.listeners)
	m.mu.Unlock()

	for _, l := range listeners {
		l(from, PhaseIdle)
	}
}

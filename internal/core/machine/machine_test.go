package machine

import (
	"sync"
	"testing"
)

func TestTurnMachine_NormalNoToolsTurn(t *testing.T) {
	m := NewTurnMachine()
	if m.Phase() != PhaseIdle {
		t.Fatalf("expected initial phase Idle, got %s", m.Phase())
	}

	transitions := []TurnPhase{
		PhaseProcessingInput,
		PhaseAwaitingModelResponse,
		PhaseStreaming,
		PhaseCompleting,
		PhaseIdle,
	}

	for _, target := range transitions {
		if err := m.Transition(target); err != nil {
			t.Fatalf("failed transition to %s: %v", target, err)
		}
		if m.Phase() != target {
			t.Fatalf("expected phase %s, got %s", target, m.Phase())
		}
	}
}

func TestTurnMachine_ToolExecutionLoop(t *testing.T) {
	m := NewTurnMachine()

	flow := []TurnPhase{
		PhaseProcessingInput,
		PhaseAwaitingModelResponse,
		PhaseStreaming,
		PhaseSchedulingTools,
		PhaseAwaitingPermission,
		PhaseExecutingTools,
		PhaseAggregatingResults,
		// 回到下一轮模型输入
		PhaseProcessingInput,
		PhaseAwaitingModelResponse,
		PhaseStreaming,
		PhaseCompleting,
		PhaseIdle,
	}

	var observed []TurnPhase
	m.AddListener(func(from, to TurnPhase) {
		observed = append(observed, to)
	})

	for _, target := range flow {
		if err := m.Transition(target); err != nil {
			t.Fatalf("failed transition to %s: %v", target, err)
		}
	}

	if len(observed) != len(flow) {
		t.Fatalf("expected %d notifications, got %d", len(flow), len(observed))
	}
}

func TestTurnMachine_IllegalTransitions(t *testing.T) {
	m := NewTurnMachine()

	// 从 Idle 直接跳到 Streaming 非法
	if err := m.Transition(PhaseStreaming); err == nil {
		t.Fatalf("expected error on Idle -> Streaming")
	}

	// 推进到 ProcessingInput
	if err := m.Transition(PhaseProcessingInput); err != nil {
		t.Fatalf("expected success on Idle -> ProcessingInput: %v", err)
	}

	// 从 ProcessingInput 直接跳到 ExecutingTools 非法
	if err := m.Transition(PhaseExecutingTools); err == nil {
		t.Fatalf("expected error on ProcessingInput -> ExecutingTools")
	}
}

func TestTurnMachine_ErrorAndReset(t *testing.T) {
	m := NewTurnMachine()
	_ = m.Transition(PhaseProcessingInput)

	// 转向 PhaseError
	if err := m.Transition(PhaseError); err != nil {
		t.Fatalf("failed transition to Error: %v", err)
	}
	if m.Phase() != PhaseError {
		t.Fatalf("expected phase Error, got %s", m.Phase())
	}

	// 从 Error 回归 Idle
	if err := m.Transition(PhaseIdle); err != nil {
		t.Fatalf("failed transition from Error to Idle: %v", err)
	}
	if m.Phase() != PhaseIdle {
		t.Fatalf("expected phase Idle, got %s", m.Phase())
	}
}

func TestTurnMachine_ConcurrentAccess(t *testing.T) {
	m := NewTurnMachine()
	var wg sync.WaitGroup

	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = m.Phase()
			_ = m.CanTransition(PhaseProcessingInput)
		}()
	}
	wg.Wait()
}

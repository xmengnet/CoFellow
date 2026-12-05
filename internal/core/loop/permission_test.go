package loop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/machine"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// trackedTool 记录执行次数，用于断言权限拒绝后工具没有真正运行。
type trackedTool struct {
	meta tools.ToolMetadata

	mu         sync.Mutex
	executions int
}

func (t *trackedTool) Metadata() tools.ToolMetadata { return t.meta }

func (t *trackedTool) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	t.mu.Lock()
	t.executions++
	t.mu.Unlock()
	return "ok:" + t.meta.Name, nil
}

func (t *trackedTool) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.executions
}

// stubBroker 固定返回一个审批结果，并记录调用次数。
type stubBroker struct {
	decision permission.Decision
	err      error
	calls    int
}

func (b *stubBroker) AskPermission(ctx context.Context, req permission.Request) (permission.Decision, error) {
	b.calls++
	if b.err != nil {
		return permission.Decision{}, b.err
	}
	return b.decision, nil
}

func testPermissionRisk(tool string, input json.RawMessage) permission.Risk {
	if tool == "bash" && strings.Contains(string(input), "danger") {
		return permission.RiskDangerous
	}
	return permission.RiskNormal
}

func permissionTools() (*tools.Registry, map[string]*trackedTool) {
	read := &trackedTool{meta: tools.ToolMetadata{Name: "read", ReadOnly: true, ConcurrentSafe: true}}
	write := &trackedTool{meta: tools.ToolMetadata{Name: "write"}}
	bash := &trackedTool{meta: tools.ToolMetadata{Name: "bash"}}
	reg := tools.NewRegistry()
	_ = reg.Register(read)
	_ = reg.Register(write)
	_ = reg.Register(bash)
	return reg, map[string]*trackedTool{"read": read, "write": write, "bash": bash}
}

func permissionCalls() []types.ModelToolCall {
	return []types.ModelToolCall{
		{ID: "c_read", Name: "read", Input: RawJSON(map[string]string{"file_path": "a.go"})},
		{ID: "c_write", Name: "write", Input: RawJSON(map[string]string{"file_path": "a.go", "content": "x"})},
		{ID: "c_bash", Name: "bash", Input: RawJSON(map[string]string{"command": "danger"})},
	}
}

func testService(mode permission.Mode, opts permission.Options) *permission.Service {
	opts.Mode = mode
	return permission.NewService(opts, testPermissionRisk)
}

// TestTurnLoop_PermissionAllowExecutesAll 验证 Allow 调用正常执行且结果顺序不变。
func TestTurnLoop_PermissionAllowExecutesAll(t *testing.T) {
	reg, toolsByName := permissionTools()
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{ToolCalls: permissionCalls()}},
		{resp: &ModelStepResponse{Text: "done"}},
	}}
	svc := testService(permission.ModeGuarded, permission.Options{})
	broker := &stubBroker{decision: permission.Decision{Kind: permission.Allow, Reason: "ok"}}
	l := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 5, Permission: svc, PermissionBroker: broker})

	history, err := l.ExecuteTurn(context.Background(), "go", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	// 自主模式下 write 与 dangerous bash 都在只读白名单外，各需一次审批。
	if broker.calls != 2 {
		t.Fatalf("expected 2 approvals (write + dangerous bash), got %d", broker.calls)
	}
	for name, tool := range toolsByName {
		if tool.count() != 1 {
			t.Fatalf("expected %s to execute once, got %d", name, tool.count())
		}
	}

	results := toolResults(history)
	if len(results) != 3 {
		t.Fatalf("expected 3 tool results, got %d", len(results))
	}
	wantOrder := []string{"c_read", "c_write", "c_bash"}
	for i, want := range wantOrder {
		if results[i].ToolCallID != want {
			t.Fatalf("result %d = %s, want %s", i, results[i].ToolCallID, want)
		}
		if !strings.Contains(results[i].Content.Text, "ok:") {
			t.Fatalf("result %d should be successful, got %q", i, results[i].Content.Text)
		}
	}

	if l.Machine().Phase() != machine.PhaseIdle {
		t.Fatalf("expected idle phase, got %s", l.Machine().Phase())
	}
}

// TestTurnLoop_PermissionDenyWithoutBroker 验证无审批器时 Ask 降级为 Deny，且不执行工具。
// 自主模式的放行面只有只读白名单：白名单外的 write/bash 都要审批，无人可问时统一拒绝。
func TestTurnLoop_PermissionDenyWithoutBroker(t *testing.T) {
	reg, toolsByName := permissionTools()
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{ToolCalls: permissionCalls()}},
		{resp: &ModelStepResponse{Text: "done"}},
	}}
	svc := testService(permission.ModeGuarded, permission.Options{})
	l := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 5, Permission: svc})

	history, err := l.ExecuteTurn(context.Background(), "go", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn should continue after denial, got %v", err)
	}
	if toolsByName["read"].count() != 1 {
		t.Fatal("read-only allowlist tool should still execute")
	}
	if toolsByName["write"].count() != 0 || toolsByName["bash"].count() != 0 {
		t.Fatal("tools outside the allowlist must not execute without a broker")
	}

	results := toolResults(history)
	if len(results) != 3 {
		t.Fatalf("expected 3 closed tool results, got %d", len(results))
	}
	for _, r := range results[1:] {
		if !strings.Contains(r.Content.Text, "no interactive approver") {
			t.Fatalf("expected denial reason, got %q", r.Content.Text)
		}
	}
}

// TestTurnLoop_PermissionRuleDeny 验证用户 deny 规则优先于模式。
func TestTurnLoop_PermissionRuleDeny(t *testing.T) {
	reg, toolsByName := permissionTools()
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{ToolCalls: permissionCalls()}},
		{resp: &ModelStepResponse{Text: "done"}},
	}}
	svc := testService(permission.ModeYolo, permission.Options{
		Deny: []permission.Rule{{Tool: "write", Action: permission.Deny}},
	})
	l := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 5, Permission: svc})

	history, err := l.ExecuteTurn(context.Background(), "go", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	if toolsByName["write"].count() != 0 {
		t.Fatal("write must be denied by rule even in yolo mode")
	}
	results := toolResults(history)
	if len(results) != 3 || !strings.Contains(results[1].Content.Text, "denied by rule") {
		t.Fatalf("expected denied write result, got %+v", results)
	}
}

// TestTurnLoop_PermissionBrokerCancel 验证审批被取消时仍补齐每个 ToolResult 后返回错误。
func TestTurnLoop_PermissionBrokerCancel(t *testing.T) {
	reg, toolsByName := permissionTools()
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{ToolCalls: permissionCalls()}},
	}}
	svc := testService(permission.ModeGuarded, permission.Options{})
	broker := &stubBroker{err: errors.New("user stopped approval")}
	l := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 5, Permission: svc, PermissionBroker: broker})

	history, err := l.ExecuteTurn(context.Background(), "go", nil)
	if err == nil || !strings.Contains(err.Error(), "permission check failed") {
		t.Fatalf("expected permission check error, got %v", err)
	}
	if toolsByName["bash"].count() != 0 {
		t.Fatal("denied tool must not execute")
	}
	results := toolResults(history)
	if len(results) != 3 {
		t.Fatalf("expected 3 tool results after cancel, got %d", len(results))
	}
	for _, r := range results {
		if r.Content.Text == "" {
			t.Fatalf("tool result %s must not be empty", r.ToolCallID)
		}
	}
}

// TestTurnLoop_PermissionToolEvents 验证被拒绝的调用也有 start/end 事件，UI 不会丢卡。
func TestTurnLoop_PermissionToolEvents(t *testing.T) {
	reg, _ := permissionTools()
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{ToolCalls: permissionCalls()}},
		{resp: &ModelStepResponse{Text: "done"}},
	}}
	svc := testService(permission.ModeGuarded, permission.Options{})

	var starts, ends int
	l := NewTurnLoop(reg, model, TurnLoopOptions{
		MaxSteps:   5,
		Permission: svc,
		OnToolStart: func(ev ToolEvent) {
			starts++
		},
		OnToolEnd: func(ev ToolEvent) {
			ends++
		},
	})
	if _, err := l.ExecuteTurn(context.Background(), "go", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	if starts != 3 || ends != 3 {
		t.Fatalf("expected 3 start / 3 end events, got %d / %d", starts, ends)
	}
}

func toolResults(history []types.ModelMessage) []types.ModelMessage {
	var out []types.ModelMessage
	for _, m := range history {
		if m.Role == types.RoleTool {
			out = append(out, m)
		}
	}
	return out
}

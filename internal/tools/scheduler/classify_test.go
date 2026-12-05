package scheduler

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归 parity spec §10.2 的「并发分类」：
// 静态元数据只能描述工具的永久性质，而 Agent 工具是否可并发取决于本次入参
// （explore 只读、general-purpose 会写文件、run_in_background 父轮只负责启动）。
// 调度器必须优先读工具的 CallClassifier，否则多个 explore 子代理会串行排队。

// classifyingAgentTool 模拟 Agent：元数据是 ReadOnly=false，
// 但按入参声明 explore 可并发。执行时阻塞 40ms，用于观察并发度。
type classifyingAgentTool struct {
	mu        sync.Mutex
	cur, peak int
}

func (t *classifyingAgentTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "agentish", ReadOnly: false, ConcurrentSafe: false}
}

func (t *classifyingAgentTool) ClassifyCall(input json.RawMessage) (bool, bool) {
	var opts struct {
		SubagentType string `json:"subagent_type"`
	}
	_ = json.Unmarshal(input, &opts)
	if opts.SubagentType == "explore" || opts.SubagentType == "code-search" {
		return true, true
	}
	return false, false
}

func (t *classifyingAgentTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	t.mu.Lock()
	t.cur++
	if t.cur > t.peak {
		t.peak = t.cur
	}
	t.mu.Unlock()

	select {
	case <-time.After(40 * time.Millisecond):
	case <-ctx.Done():
	}

	t.mu.Lock()
	t.cur--
	t.mu.Unlock()
	return "done", nil
}

func (t *classifyingAgentTool) peakConcurrency() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.peak
}

// agentCalls 构造 N 条同名工具调用，入参只含 subagent_type。
func agentCalls(n int, subagentType string) []types.ModelToolCall {
	input, _ := json.Marshal(map[string]string{"subagent_type": subagentType})
	out := make([]types.ModelToolCall, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, types.ModelToolCall{
			ID:    subagentType + "-" + string(rune('a'+i)),
			Name:  "agentish",
			Input: input,
		})
	}
	return out
}

// TestSchedulerClassifiesByInput 验证调度器按入参而非静态元数据分组：
// 两个 explore 调用应并发执行（耗时接近一次），而不是排成先后两批。
func TestSchedulerClassifiesByInput(t *testing.T) {
	reg := tools.NewRegistry()
	tool := &classifyingAgentTool{}
	if err := reg.Register(tool); err != nil {
		t.Fatalf("register failed: %v", err)
	}

	sched := NewScheduler(reg, nil)
	start := time.Now()
	results, err := sched.ExecuteCalls(context.Background(), agentCalls(2, "explore"))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("ExecuteCalls failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	if peak := tool.peakConcurrency(); peak < 2 {
		t.Fatalf("explore calls were serialized (peak concurrency %d); call classifier was ignored", peak)
	}
	// 并发执行耗时约 40ms；串行会到 80ms 以上。留余量避免机器抖动。
	if elapsed > 70*time.Millisecond {
		t.Fatalf("explore calls took %v, expected concurrent execution", elapsed)
	}
}

// TestSchedulerSerializesGeneralPurpose 验证非并发声明仍串行：
// 分类器不能把所有调用都放成并发，写文件语义必须保留。
func TestSchedulerSerializesGeneralPurpose(t *testing.T) {
	reg := tools.NewRegistry()
	tool := &classifyingAgentTool{}
	if err := reg.Register(tool); err != nil {
		t.Fatalf("register failed: %v", err)
	}

	sched := NewScheduler(reg, nil)
	if _, err := sched.ExecuteCalls(context.Background(), agentCalls(2, "general-purpose")); err != nil {
		t.Fatalf("ExecuteCalls failed: %v", err)
	}
	if peak := tool.peakConcurrency(); peak != 1 {
		t.Fatalf("general-purpose calls ran concurrently (peak %d), want serial", peak)
	}
}

// TestSchedulerPassesCallIDIntoContext 验证调用 ID 透传：
// AgentTool 靠它把子代理实例挂回派生它的那张工具卡。
func TestSchedulerPassesCallIDIntoContext(t *testing.T) {
	reg := tools.NewRegistry()
	probe := &callIDProbe{}
	if err := reg.Register(probe); err != nil {
		t.Fatalf("register failed: %v", err)
	}

	sched := NewScheduler(reg, nil)
	calls := []types.ModelToolCall{{ID: "call_probe", Name: "idprobe"}}
	if _, err := sched.ExecuteCalls(context.Background(), calls); err != nil {
		t.Fatalf("ExecuteCalls failed: %v", err)
	}

	probe.mu.Lock()
	defer probe.mu.Unlock()
	if probe.seen != "call_probe" {
		t.Fatalf("tool saw call id %q, want call_probe", probe.seen)
	}
}

// callIDProbe 记录 Execute 时 ctx 里的调用 ID。
type callIDProbe struct {
	mu   sync.Mutex
	seen string
}

func (p *callIDProbe) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "idprobe", ReadOnly: true, ConcurrentSafe: true}
}

func (p *callIDProbe) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	p.mu.Lock()
	p.seen = tools.CallIDFromContext(ctx)
	p.mu.Unlock()
	return "ok", nil
}

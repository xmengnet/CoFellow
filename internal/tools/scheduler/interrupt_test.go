package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归 parity spec P1-4「中断闭合」：
// ctx 取消时每个 ToolCall 都必须拿到结果，数量与顺序闭合，不能留下悬空调用。

// blockingTool 阻塞到 ctx 取消，用来稳定复现「执行到一半被中断」。
// started 在进入 Execute 时关闭，测试据此确定「确实跑起来了」再取消。
//
// 同一实例会被并发批次里的多个 ToolCall 同时 Execute（ConcurrentSafe），
// 因此「只关一次 started」必须用 sync.Once：裸 bool 标记既会被 -race 判为
// 数据竞争，也存在两个 goroutine 同时 close 同一 channel 的 panic 窗口。
type blockingTool struct {
	name     string
	readOnly bool
	started  chan struct{}
	once     sync.Once
}

func (t *blockingTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: t.name, ReadOnly: t.readOnly, ConcurrentSafe: true}
}

func (t *blockingTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	if t.started != nil {
		t.once.Do(func() { close(t.started) })
	}
	<-ctx.Done()
	return "", ctx.Err()
}

// noopTool 立即成功返回，用于验证「已结算的结果不会被中断覆盖」。
type noopTool struct{ name string }

func (n *noopTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: n.name, ReadOnly: true, ConcurrentSafe: true}
}

func (n *noopTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "done", nil
}

// TestExecuteCallsCancelledFillsAllResults 验证并发只读批次被取消时结果仍然闭合。
func TestExecuteCallsCancelledFillsAllResults(t *testing.T) {
	started := make(chan struct{})
	reg := tools.NewRegistry()
	_ = reg.Register(&blockingTool{name: "block_read", readOnly: true, started: started})

	ctx, cancel := context.WithCancel(context.Background())
	calls := []types.ModelToolCall{
		{ID: "c1", Name: "block_read", Input: json.RawMessage(`{}`)},
		{ID: "c2", Name: "block_read", Input: json.RawMessage(`{}`)},
		{ID: "c3", Name: "block_read", Input: json.RawMessage(`{}`)},
	}

	go func() {
		// 等调度器真的进入执行再取消，确保走「执行中被中断」而不是「批次前已取消」。
		select {
		case <-started:
			cancel()
		case <-time.After(time.Second):
			cancel()
		}
	}()

	results, err := NewScheduler(reg, nil).ExecuteCalls(ctx, calls)
	if err == nil {
		t.Fatal("cancelled batch must return an error")
	}
	if len(results) != len(calls) {
		t.Fatalf("got %d results, want %d (ToolResult must close every ToolCall)", len(results), len(calls))
	}
	for i, res := range results {
		if res.ToolCallID != calls[i].ID {
			t.Errorf("result #%d id = %q, want %q", i, res.ToolCallID, calls[i].ID)
		}
		if res.Error == nil {
			t.Errorf("result #%d should carry the interrupt error", i)
		}
	}
}

// TestExecuteCallsCancelBeforeStart 验证批次开始前就取消时同样补齐全部结果。
func TestExecuteCallsCancelBeforeStart(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&noopTool{name: "noop"})

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 立刻取消：第一个批次入口就会命中

	calls := []types.ModelToolCall{
		{ID: "a", Name: "noop", Input: json.RawMessage(`{}`)},
		{ID: "b", Name: "noop", Input: json.RawMessage(`{}`)},
	}
	results, err := NewScheduler(reg, nil).ExecuteCalls(ctx, calls)
	if err == nil {
		t.Fatal("cancelled batch must return an error")
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	for i, res := range results {
		if res.ToolCallID != calls[i].ID || res.Error == nil {
			t.Errorf("result #%d = %+v, want id %q with error", i, res, calls[i].ID)
		}
		if res.Output != InterruptedOutput {
			t.Errorf("result #%d output = %q, want interrupted marker", i, res.Output)
		}
	}
}

// TestExecuteCallsKeepsSettledResultsOnCancel 验证已完成的调用结果不被中断覆盖。
func TestExecuteCallsKeepsSettledResultsOnCancel(t *testing.T) {
	started := make(chan struct{})
	reg := tools.NewRegistry()
	_ = reg.Register(&noopTool{name: "noop"})
	_ = reg.Register(&blockingTool{name: "block_write", started: started})

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-started:
			cancel()
		case <-time.After(time.Second):
			cancel()
		}
	}()

	// noop 是只读、block_write 是副作用：分批后先跑 noop，再跑 block_write。
	calls := []types.ModelToolCall{
		{ID: "ok", Name: "noop", Input: json.RawMessage(`{}`)},
		{ID: "interrupted", Name: "block_write", Input: json.RawMessage(`{}`)},
	}
	results, err := NewScheduler(reg, nil).ExecuteCalls(ctx, calls)
	if err == nil {
		t.Fatal("expected interrupt error")
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if results[0].Output != "done" || results[0].Error != nil {
		t.Errorf("settled result was overwritten: %+v", results[0])
	}
	if results[0].ToolCallID != "ok" {
		t.Errorf("settled id = %q, want ok", results[0].ToolCallID)
	}
	if results[1].Error == nil {
		t.Errorf("interrupted result should carry an error: %+v", results[1])
	}
	if results[1].ToolCallID != "interrupted" {
		t.Errorf("interrupted id = %q, want interrupted", results[1].ToolCallID)
	}
}

// TestExecuteCallsCancelWithReason 验证带取消来源的 ctx 取消时，
// 工具输出带上真实来源，而不是固定写「by user」。
func TestExecuteCallsCancelWithReason(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&noopTool{name: "noop"})

	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("mobile-stop"))

	calls := []types.ModelToolCall{
		{ID: "a", Name: "noop", Input: json.RawMessage(`{}`)},
	}
	results, err := NewScheduler(reg, nil).ExecuteCalls(ctx, calls)
	if err == nil {
		t.Fatal("cancelled batch must return an error")
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	if results[0].Output != "[interrupted: mobile-stop]" {
		t.Errorf("output = %q, want reason marker", results[0].Output)
	}
}

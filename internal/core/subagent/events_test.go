package subagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// 本文件回归 parity spec §10.2/§10.4 的展示链路：
// (1) Agent 按入参分类并发语义（explore/后台可并发，general-purpose 串行）；
// (2) 子代理执行过程产生事件，UI 才能显示步数与最近工具；
// (3) TaskOutput 不阻塞地读到状态，TaskStop 能按下跑偏的实例；
// (4) 实例存活上限生效，且完成的实例可保留追问。

// recordingModel 记录被调用的次数，并返回一次工具调用后终结。
type recordingModel struct {
	calls   int32
	mu      sync.Mutex
	lastCtx context.Context
}

func (m *recordingModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	m.calls++
	n := m.calls
	m.lastCtx = ctx
	m.mu.Unlock()
	if n == 1 {
		args, _ := json.Marshal(map[string]string{"file_path": "a.go"})
		return &loop.ModelStepResponse{
			ToolCalls: []types.ModelToolCall{{ID: "child_read", Name: "read", Input: args}},
		}, nil
	}
	return &loop.ModelStepResponse{Text: "done"}, nil
}

// TestAgentClassifyCall 验证并发分类：静态元数据是 ReadOnly=false，
// 调度器必须按入参决定，否则多个 explore 子代理会串行排队。
func TestAgentClassifyCall(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &recordingModel{})
	tool := NewAgentTool(mgr)

	cases := []struct {
		name             string
		input            string
		readOnly, concOK bool
	}{
		{"explore", `{"description":"x","prompt":"p","subagent_type":"explore"}`, true, true},
		{"code-search", `{"description":"x","prompt":"p","subagent_type":"code-search"}`, true, true},
		{"general-purpose", `{"description":"x","prompt":"p","subagent_type":"general-purpose"}`, false, false},
		{"default-type", `{"description":"x","prompt":"p"}`, false, false},
		{"background", `{"description":"x","prompt":"p","run_in_background":true}`, true, true},
		{"bad-json", `{`, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ro, cs := tool.ClassifyCall(json.RawMessage(tc.input))
			if ro != tc.readOnly || cs != tc.concOK {
				t.Fatalf("ClassifyCall(%s) = (%v,%v), want (%v,%v)", tc.name, ro, cs, tc.readOnly, tc.concOK)
			}
		})
	}
}

// TestSubagentEmitsProgressEvents 验证事件镜像：父界面要在子代理运行期间
// 收到步数与最近工具，否则只能看到一张静止的卡。
func TestSubagentEmitsProgressEvents(t *testing.T) {
	dir := t.TempDir()
	baseReg := tools.NewRegistry()
	_ = baseReg.Register(&builtin.ReadTool{Root: dir})

	mgr := NewManager(baseReg, &recordingModel{})

	var mu sync.Mutex
	var events []SubagentEvent
	mgr.AddSink(func(ev SubagentEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	if _, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "read a file",
		Prompt:       "read it",
		SubagentType: TypeExplore,
	}); err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	var sawStarted, sawToolStart, sawFinished bool
	for _, ev := range events {
		switch ev.Kind {
		case EventStarted:
			sawStarted = true
			if ev.Description != "read a file" {
				t.Errorf("Started event lost description: %+v", ev)
			}
			if ev.MaxSteps != 10 {
				t.Errorf("Started event MaxSteps = %d, want explore threshold 10", ev.MaxSteps)
			}
		case EventToolStart:
			sawToolStart = true
			if ev.Step == 0 {
				t.Errorf("tool_start event has no step number: %+v", ev)
			}
			if ev.Tool == "" {
				t.Errorf("tool_start event has no tool name: %+v", ev)
			}
			if ev.MaxSteps != 10 {
				t.Errorf("tool_start event MaxSteps = %d, want 10", ev.MaxSteps)
			}
		case EventFinished:
			sawFinished = true
			if ev.Status != StatusCompleted {
				t.Errorf("Finished status = %q, want completed", ev.Status)
			}
		}
	}
	if !sawStarted || !sawToolStart || !sawFinished {
		t.Fatalf("missing events (started=%v tool_start=%v finished=%v): %+v",
			sawStarted, sawToolStart, sawFinished, events)
	}
}

// TestSubagentInstanceSnapshotTracksSteps 验证快照里的步数与最近工具，
// 这是子代理卡「第几步 / 在用什么工具」的数据来源。
func TestSubagentInstanceSnapshotTracksSteps(t *testing.T) {
	dir := t.TempDir()
	baseReg := tools.NewRegistry()
	_ = baseReg.Register(&builtin.ReadTool{Root: dir})
	mgr := NewManager(baseReg, &recordingModel{})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "snapshot task",
		Prompt:       "go",
		SubagentType: TypeExplore,
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	snap := inst.Snapshot()
	if snap.Steps < 1 {
		t.Fatalf("snapshot steps = %d, want >= 1", snap.Steps)
	}
	if len(snap.RecentTools) == 0 || snap.RecentTools[0] != "read" {
		t.Fatalf("snapshot recent tools = %v, want read first", snap.RecentTools)
	}
	if snap.Description != "snapshot task" {
		t.Errorf("snapshot description = %q", snap.Description)
	}
}

// TestTaskOutputReportsState 验证 TaskOutput 不阻塞且带出状态与报告。
func TestTaskOutputReportsState(t *testing.T) {
	baseReg := tools.NewRegistry()
	mgr := NewManager(baseReg, &recordingModel{})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "output probe",
		Prompt:       "go",
		SubagentType: TypeGeneralPurpose,
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	out, err := NewTaskOutputTool(mgr, nil).Execute(context.Background(),
		json.RawMessage(fmt.Sprintf(`{"agent_id":%q}`, inst.ID)))
	if err != nil {
		t.Fatalf("TaskOutput failed: %v", err)
	}
	for _, want := range []string{inst.ID, "Status: completed", "=== Final Report ==="} {
		if !strings.Contains(out, want) {
			t.Errorf("TaskOutput missing %q in:\n%s", want, out)
		}
	}
}

// TestTaskOutputUnknownAgent 未知 ID 必须报错而不是返回空摘要，
// 否则父模型会以为查询成功。
func TestTaskOutputUnknownAgent(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &recordingModel{})
	if _, err := NewTaskOutputTool(mgr, nil).Execute(context.Background(),
		json.RawMessage(`{"agent_id":"agent_nope"}`)); err == nil {
		t.Fatal("TaskOutput on unknown agent should error")
	}
}

// TestTaskStopCancelsBackgroundAgent 验证 TaskStop 能停掉后台子代理。
func TestTaskStopCancelsBackgroundAgent(t *testing.T) {
	baseReg := tools.NewRegistry()
	_ = baseReg.Register(&builtin.ReadTool{})
	mgr := NewManager(baseReg, blockingModel{})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:     "long runner",
		Prompt:          "wait",
		RunInBackground: true,
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	// 等待进入 running（Spawn 之后 goroutine 才启动）。
	deadline := time.Now().Add(2 * time.Second)
	for inst.GetStatus() != StatusRunning && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	stopOut, err := NewTaskStopTool(mgr, nil).Execute(context.Background(),
		json.RawMessage(fmt.Sprintf(`{"agent_id":%q}`, inst.ID)))
	if err != nil {
		t.Fatalf("TaskStop failed: %v", err)
	}
	if !strings.Contains(stopOut, "Successfully stopped task") {
		t.Errorf("TaskStop output = %q", stopOut)
	}

	select {
	case <-inst.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("TaskStop did not cancel the background subagent")
	}
	if inst.GetStatus() != StatusKilled {
		t.Errorf("status after stop = %q, want killed", inst.GetStatus())
	}
	// 模型自己停的：停止者标记必须落成 model，killed 通知才能写成
	// 「was stopped by CoFellow」而不是「by user」。
	if got := inst.StopInitiator(); got != StopInitiatorModel {
		t.Errorf("stop initiator = %q, want %q", got, StopInitiatorModel)
	}
}

// TestTaskStopOnFinishedAgentIsNoop 完成后停止是空操作而不是错误：
// 模型可能在结束之后才决定停，那不该变成一次失败。
func TestTaskStopOnFinishedAgentIsNoop(t *testing.T) {
	baseReg := tools.NewRegistry()
	mgr := NewManager(baseReg, &recordingModel{})
	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "quick",
		Prompt:       "go",
		SubagentType: TypeGeneralPurpose,
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	out, err := NewTaskStopTool(mgr, nil).Execute(context.Background(),
		json.RawMessage(fmt.Sprintf(`{"agent_id":%q}`, inst.ID)))
	if err != nil {
		t.Fatalf("TaskStop on finished agent should not error: %v", err)
	}
	if !strings.Contains(out, "nothing to stop") {
		t.Errorf("TaskStop output = %q", out)
	}
}

// TestSpawnRespectsLiveInstanceLimit 验证实例上限：无限派发会耗尽资源，
// 超限必须明确拒绝并提示清理手段。
//
// 用 blockingModel 让实例一直占着名额，才能稳定复现上限。
func TestSpawnRespectsLiveInstanceLimit(t *testing.T) {
	baseReg := tools.NewRegistry()
	mgr := NewManager(baseReg, blockingModel{})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var accepted int
	var lastErr error
	for i := 0; i < maxLiveInstances+2; i++ {
		if _, err := mgr.Spawn(ctx, SpawnOptions{
			Description:     fmt.Sprintf("bg-%d", i),
			Prompt:          "wait",
			RunInBackground: true,
		}); err != nil {
			lastErr = err
			continue
		}
		accepted++
	}
	if accepted != maxLiveInstances {
		t.Fatalf("accepted %d instances, want exactly %d", accepted, maxLiveInstances)
	}
	if lastErr == nil || !strings.Contains(lastErr.Error(), "too many concurrent subagents") {
		t.Fatalf("expected limit error, got: %v", lastErr)
	}

	// 父 ctx 取消不应影响后台子智能体：与原版 ZCode 的 detachParent 语义一致，
	// 后台实例只随 StopTask / CancelAll 结束。
	cancel()
	time.Sleep(50 * time.Millisecond)
	mgr.liveMu.Lock()
	liveAfterParentCancel := mgr.live
	mgr.liveMu.Unlock()
	if liveAfterParentCancel != maxLiveInstances {
		t.Fatalf("parent cancel released background slots: live=%d, want %d", liveAfterParentCancel, maxLiveInstances)
	}

	// 显式取消后名额必须归还：否则一次打满就永久不能派发。
	mgr.CancelAll()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mgr.liveMu.Lock()
		live := mgr.live
		mgr.liveMu.Unlock()
		if live == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("live instance slots were not released after CancelAll")
}

// TestAddSinkSupportsMultipleSubscribers 验证多订阅：后注册者不再覆盖先注册者。
//
// 改造前 SetObserver 是单槽，UI 与日志（或未来的网关）同时订阅时，
// 后注册的一方会让前一方静默失效，且没有任何报错。
func TestAddSinkSupportsMultipleSubscribers(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &recordingModel{})

	var mu sync.Mutex
	var first, second []SubagentEvent
	firstCount := func(ev SubagentEvent) {
		mu.Lock()
		first = append(first, ev)
		mu.Unlock()
	}
	secondCount := func(ev SubagentEvent) {
		mu.Lock()
		second = append(second, ev)
		mu.Unlock()
	}
	removeFirst := mgr.AddSink(firstCount)
	mgr.AddSink(secondCount)

	mgr.observe(SubagentEvent{Kind: EventStarted, AgentID: "a1"})
	mgr.observe(SubagentEvent{Kind: EventFinished, AgentID: "a1"})

	mu.Lock()
	if len(first) != 2 || len(second) != 2 {
		mu.Unlock()
		t.Fatalf("both sinks should receive every event: first=%d second=%d", len(first), len(second))
	}
	mu.Unlock()

	// 取消订阅后该订阅者不再收到事件，另一个不受影响；重复取消是幂等的。
	removeFirst()
	removeFirst()
	mgr.observe(SubagentEvent{Kind: EventToolStart, AgentID: "a1"})

	mu.Lock()
	defer mu.Unlock()
	if len(first) != 2 {
		t.Fatalf("removed sink still received events: %d", len(first))
	}
	if len(second) != 3 {
		t.Fatalf("surviving sink missed events: %d", len(second))
	}
}

// TestAddSinkIsolatesPanics 验证一个订阅者 panic 不影响其它订阅者。
func TestAddSinkIsolatesPanics(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &recordingModel{})

	var mu sync.Mutex
	got := 0
	mgr.AddSink(func(SubagentEvent) { panic("boom") })
	mgr.AddSink(func(SubagentEvent) {
		mu.Lock()
		got++
		mu.Unlock()
	})

	mgr.observe(SubagentEvent{Kind: EventStarted, AgentID: "a1"})

	mu.Lock()
	defer mu.Unlock()
	if got != 1 {
		t.Fatalf("healthy sink should still receive event, got %d", got)
	}
}

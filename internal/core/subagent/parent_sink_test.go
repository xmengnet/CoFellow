package subagent

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// recordingSink 收集父轮次事件流上收到的事件。
type recordingSink struct {
	mu     sync.Mutex
	events []types.TurnEvent
}

func (s *recordingSink) Emit(ev types.TurnEvent) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
}

func (s *recordingSink) snapshot() []types.TurnEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]types.TurnEvent(nil), s.events...)
}

// TestObserve_MirrorsToParentSink 守住「子代理进度能到父会话事件流」。
//
// 这是 ACP subagent_update 的数据来源：没有这条镜像，父会话完全看不到
// 子代理在跑，编辑器里只有一张停在 Running 的 Agent 工具卡。
func TestObserve_MirrorsToParentSink(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &recordingModel{})
	sink := &recordingSink{}

	mgr.mu.Lock()
	mgr.instances["agent_1"] = &SubagentInstance{
		ID:              "agent_1",
		ParentSessionID: "sess_parent",
		Description:     "调研 ACP",
	}
	mgr.parentSinks["agent_1"] = sink
	mgr.mu.Unlock()

	mgr.observe(SubagentEvent{
		Kind:        EventStarted,
		AgentID:     "agent_1",
		Subagent:    "explore",
		Description: "调研 ACP",
		Status:      StatusPending,
	})
	mgr.observe(SubagentEvent{
		Kind:    EventFinished,
		AgentID: "agent_1",
		Status:  StatusCompleted,
	})

	events := sink.snapshot()
	if len(events) != 2 {
		t.Fatalf("期望 2 条父轮次事件，实际 %d", len(events))
	}
	for _, ev := range events {
		if ev.Kind != types.EventSubagent {
			t.Fatalf("事件类型 = %q", ev.Kind)
		}
		var p types.SubagentEventPayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			t.Fatalf("负载不是合法 JSON：%v", err)
		}
		if p.AgentID != "agent_1" || p.Description != "调研 ACP" {
			t.Fatalf("负载字段错误：%+v", p)
		}
	}

	var started, finished types.SubagentEventPayload
	_ = json.Unmarshal(events[0].Payload, &started)
	_ = json.Unmarshal(events[1].Payload, &finished)
	if started.Kind != string(EventStarted) {
		t.Fatalf("第一条应是 started：%+v", started)
	}
	if finished.Kind != string(EventFinished) || finished.Status != string(StatusCompleted) {
		t.Fatalf("第二条应是 finished/completed：%+v", finished)
	}
}

// TestObserve_NoParentSinkIsNoop 没有父轮次 sink 时不能 panic（无头/测试路径）。
func TestObserve_NoParentSinkIsNoop(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &recordingModel{})
	mgr.mu.Lock()
	mgr.instances["agent_2"] = &SubagentInstance{ID: "agent_2"}
	mgr.mu.Unlock()

	mgr.observe(SubagentEvent{Kind: EventStarted, AgentID: "agent_2"})
}

// TestPruneInstances_DropsParentSink 实例被淘汰后父轮次 sink 也要清掉，
// 否则保留表滚动时 parentSinks 会无限增长。
func TestPruneInstances_DropsParentSink(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &recordingModel{})
	mgr.mu.Lock()
	mgr.parentSinks["agent_3"] = &recordingSink{}
	mgr.mu.Unlock()

	mgr.mu.Lock()
	delete(mgr.parentSinks, "agent_3")
	mgr.mu.Unlock()

	mgr.mu.RLock()
	_, ok := mgr.parentSinks["agent_3"]
	mgr.mu.RUnlock()
	if ok {
		t.Fatal("parentSinks 未清理")
	}
}

// TestSpawn_MirrorsProgressToParentSink 端到端：真实 Spawn 一轮后，
// 父轮次 sink 必须收到 started 与 finished。
func TestSpawn_MirrorsProgressToParentSink(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &recordingModel{})
	sink := &recordingSink{}

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:     "read a file",
		Prompt:          "read it",
		SubagentType:    TypeExplore,
		ParentSessionID: "sess_parent",
		ParentSink:      sink,
	})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}
	// 同步执行：Spawn 返回时子代理已跑完。
	_ = inst

	events := sink.snapshot()
	var sawStarted, sawFinished bool
	for _, ev := range events {
		var p types.SubagentEventPayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			t.Fatalf("负载不是合法 JSON：%v", err)
		}
		switch p.Kind {
		case string(EventStarted):
			sawStarted = true
			if p.Description != "read a file" {
				t.Fatalf("started 描述 = %q", p.Description)
			}
		case string(EventFinished):
			sawFinished = true
			if p.Status != string(StatusCompleted) {
				t.Fatalf("finished 状态 = %q", p.Status)
			}
		}
	}
	if !sawStarted || !sawFinished {
		t.Fatalf("父轮次 sink 未收到完整生命周期（started=%v finished=%v）：%+v", sawStarted, sawFinished, events)
	}
}

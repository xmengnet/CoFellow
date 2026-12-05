package session

import (
	"context"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
)

// checkpoint_test.go：锁定「轮次中途落盘」的三条关键语义。
//  1. 只落稳定前缀——绝不能把「已发出、没结果」的 tool call 写进会话；
//  2. 有新增才写——没有新消息的 tick 不产生写盘；
//  3. StablePrefix 在未闭合调用处截断。

// recordingRepo 记录每次保存的消息快照。
type recordingRepo struct {
	mu    sync.Mutex
	saves [][]types.ModelMessage
}

func (r *recordingRepo) SaveSession(rec *SessionRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saves = append(r.saves, append([]types.ModelMessage(nil), rec.Messages...))
	return nil
}

func (r *recordingRepo) RecordTurnUsage(string, types.TurnUsageRecord) error { return nil }

func (r *recordingRepo) snapshot() [][]types.ModelMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]types.ModelMessage(nil), r.saves...)
}

// mutableRunner 的增量可被测试随时追加，模拟轮次进行中陆续产出。
type mutableRunner struct {
	mu    sync.Mutex
	added []types.ModelMessage
}

func (r *mutableRunner) ExecuteTurnWithContent(_ context.Context, _ types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	return history, nil
}

func (r *mutableRunner) TurnAddedMessages() []types.ModelMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]types.ModelMessage(nil), r.added...)
}

func (r *mutableRunner) append(msg types.ModelMessage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.added = append(r.added, msg)
}

func (r *mutableRunner) TurnCompactBoundary() *types.CompactBoundary { return nil }
func (r *mutableRunner) Steer(types.ModelMessageContent) error       { return nil }
func (r *mutableRunner) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	return types.TurnUsageRecord{Status: status}
}
func (r *mutableRunner) LastTurnUsage() types.TokenUsage { return types.TokenUsage{} }
func (r *mutableRunner) LastPromptTokens() int           { return 0 }
func (r *mutableRunner) LastContextBreakdown() types.ContextBreakdown {
	return types.ContextBreakdown{}
}
func (r *mutableRunner) SetModel(loop.ModelClient)                            {}
func (r *mutableRunner) SetModelInfo(string, string)                          {}
func (r *mutableRunner) UpdateOptions(func(*loop.TurnLoopOptions))            {}
func (r *mutableRunner) SetMemory(loop.MemoryRetriever, loop.MemoryExtractor) {}
func (r *mutableRunner) HasMemory() bool                                      { return false }
func (r *mutableRunner) ModelIdentity() (string, string)                      { return "", "" }
func (r *mutableRunner) ResetMachine()                                        {}

var _ TurnRunner = (*mutableRunner)(nil)

// 轮次开始前的历史 + 已产生的新消息都要写进检查点；没有新增时完全不写。
func TestCheckpointLoopWritesOnlyAfterNewMessages(t *testing.T) {
	base := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("问题"), ID: "m0"},
	}
	runner := &mutableRunner{}
	repo := &recordingRepo{}
	stop, wait := checkpointLoop(5*time.Millisecond, &SessionRecord{ID: "s1", Messages: base}, runner, repo)
	defer func() {
		stop()
		wait()
	}()

	// 没有任何新增：不应产生写盘。
	time.Sleep(20 * time.Millisecond)
	if got := len(repo.snapshot()); got != 0 {
		t.Fatalf("no new messages should not checkpoint, got %d saves", got)
	}

	runner.append(types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("答"), ID: "m1"})

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if saves := repo.snapshot(); len(saves) > 0 {
			if len(saves[0]) != 2 || saves[0][1].Content.Text != "答" {
				t.Fatalf("checkpoint must append new message, got %+v", saves[0])
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("checkpoint never wrote new message")
}

// 未闭合的工具调用不能被落盘：历史里留下「只发出、没结果」的 tool call
// 会让下一轮请求被模型侧直接拒绝（AGENTS.md 铁律 2）。
func TestCheckpointLoopTrimsDanglingToolCall(t *testing.T) {
	base := []types.ModelMessage{{Role: types.RoleUser, Content: types.NewTextContent("q")}}
	runner := &mutableRunner{}
	runner.append(types.ModelMessage{
		Role:      types.RoleAssistant,
		Content:   types.NewTextContent("调用中"),
		ToolCalls: []types.ModelToolCall{{ID: "call-1", Name: "bash"}},
	})
	repo := &recordingRepo{}
	stop, wait := checkpointLoop(5*time.Millisecond, &SessionRecord{ID: "s2", Messages: base}, runner, repo)
	defer func() {
		stop()
		wait()
	}()

	time.Sleep(30 * time.Millisecond)
	if got := len(repo.snapshot()); got != 0 {
		t.Fatalf("dangling tool call must not be checkpointed, got %d saves", got)
	}

	// 结果回来后再落一次：这次应当包含完整的一对调用/结果。
	runner.append(types.ModelMessage{Role: types.RoleTool, ToolCallID: "call-1", Content: types.NewTextContent("ok")})

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if saves := repo.snapshot(); len(saves) > 0 {
			if len(saves[0]) != 3 || saves[0][2].Role != types.RoleTool {
				t.Fatalf("expected closed tool pair, got %+v", saves[0])
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("checkpoint never wrote closed tool pair")
}

// StablePrefix：未闭合调用之后的消息不能被算进安全前缀。
func TestStablePrefix(t *testing.T) {
	msgs := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q")},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "bash"}}},
		{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok")},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{ID: "c2", Name: "read"}}},
	}
	if got := StablePrefix(msgs); got != 3 {
		t.Fatalf("StablePrefix = %d, want 3 (stop before dangling c2)", got)
	}
	if got := StablePrefix(nil); got != 0 {
		t.Fatalf("empty StablePrefix = %d, want 0", got)
	}
}

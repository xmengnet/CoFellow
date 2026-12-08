package loop

import (
	"context"
	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/machine"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// mockModelClient 模拟多轮 Agent 推理输出
type mockModelClient struct {
	steps []*ModelStepResponse
	index int
}

func (m *mockModelClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*ModelStepResponse, error) {
	if m.index >= len(m.steps) {
		return &ModelStepResponse{Text: "default fallback response"}, nil
	}
	resp := m.steps[m.index]
	m.index++
	return resp, nil
}

func TestTurnLoop_AutonomousExecution(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-loop-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	testFilePath := filepath.Join(tmpDir, "config.json")

	// 准备工具注册中心
	reg := tools.NewRegistry()
	_ = reg.Register(&builtin.WriteTool{})
	_ = reg.Register(&builtin.ReadTool{})

	// 模拟两步模型对话：
	// 步 1: 返回工具调用 write
	// 步 2: 工具执行完成后，返回最终确认文本
	mock := &mockModelClient{
		steps: []*ModelStepResponse{
			{
				Text: "I will write the initial config file.",
				ToolCalls: []types.ModelToolCall{
					{
						ID:   "call_write_01",
						Name: "write",
						Input: RawJSON(map[string]string{
							"file_path": testFilePath,
							"content":   `{"env":"production","debug":false}`,
						}),
					},
				},
			},
			{
				Text: "Configuration file has been successfully written and verified.",
			},
		},
	}

	loop := NewTurnLoop(reg, mock, TurnLoopOptions{MaxSteps: 5})

	ctx := context.Background()
	initialHistory := []types.ModelMessage{}
	finalHistory, err := loop.ExecuteTurn(ctx, "Please create a production config.json", initialHistory)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	// 验证最终状态机已回到 Idle
	if loop.Machine().Phase() != machine.PhaseIdle {
		t.Fatalf("expected loop machine to return to Idle, got %s", loop.Machine().Phase())
	}

	// 验证历史消息完整性与闭合性 (铁律 2 检验)。
	// 动态上下文公告是 synthetic，先滤掉再按原结构断言。
	finalHistory = nonSyntheticMessages(finalHistory)
	if len(finalHistory) != 4 {
		t.Fatalf("expected 4 messages in history, got %d", len(finalHistory))
	}

	if finalHistory[0].Role != types.RoleUser {
		t.Fatalf("expected message 0 to be user, got %s", finalHistory[0].Role)
	}

	if finalHistory[1].Role != types.RoleAssistant || len(finalHistory[1].ToolCalls) != 1 {
		t.Fatalf("expected message 1 to have tool calls: %+v", finalHistory[1])
	}

	if finalHistory[2].Role != types.RoleTool || finalHistory[2].ToolCallID != "call_write_01" {
		t.Fatalf("expected message 2 to be closed tool result for call_write_01: %+v", finalHistory[2])
	}
	if !strings.Contains(finalHistory[2].Content.Text, "successfully written") {
		t.Fatalf("tool result content mismatch: %s", finalHistory[2].Content.Text)
	}

	if finalHistory[3].Role != types.RoleAssistant || !strings.Contains(finalHistory[3].Content.Text, "verified") {
		t.Fatalf("expected message 3 to be final assistant response: %+v", finalHistory[3])
	}

	// 验证文件在物理磁盘上已被正确创建
	content, err := os.ReadFile(testFilePath)
	if err != nil {
		t.Fatalf("file was not created on disk: %v", err)
	}
	if string(content) != `{"env":"production","debug":false}` {
		t.Fatalf("file content mismatch: %s", string(content))
	}
}

func TestTurnLoop_WithDAGAndMicrocompactIntegration(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-loop-dag-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	fileA := filepath.Join(tmpDir, "A.txt")
	fileB := filepath.Join(tmpDir, "B.txt")
	_ = os.WriteFile(fileA, []byte("package main\n\n// TARGET_LINE_UNIQUE\nvar value = 1\n"), 0644)
	_ = os.WriteFile(fileB, []byte(strings.Repeat("Data B line\n", 200)), 0644)

	reg := tools.NewRegistry()
	_ = reg.Register(&builtin.ReadTool{})
	_ = reg.Register(&builtin.EditTool{})

	// 模拟两步推理：
	// 步 1: 并发读取 A 和 B 两个文件
	// 步 2: 基于已读文件，修改文件 A (唯一匹配替换)
	// 步 3: 给出最终回复
	mock := &mockModelClient{
		steps: []*ModelStepResponse{
			{
				Text: "Reading A and B in parallel.",
				ToolCalls: []types.ModelToolCall{
					{ID: "c1", Name: "read", Input: RawJSON(map[string]any{"file_path": fileA})},
					{ID: "c2", Name: "read", Input: RawJSON(map[string]any{"file_path": fileB})},
				},
			},
			{
				Text: "Editing A based on reading.",
				ToolCalls: []types.ModelToolCall{
					{
						ID:   "c3",
						Name: "edit",
						Input: RawJSON(map[string]any{
							"file_path":  fileA,
							"old_string": "var value = 1",
							"new_string": "var value = 42 // Modified Line",
						}),
					},
				},
			},
			{
				Text: "Task completed successfully with DAG scheduling.",
			},
		},
	}

	// 预算设为 300 Token，保留最近 1 个工具结果，以便验证微压缩触发
	opts := TurnLoopOptions{
		MaxSteps: 5,
		BudgetOpts: corecontext.BudgetOptions{
			MaxTokens:           300,
			KeepRecentToolTurns: 1,
		},
	}
	loop := NewTurnLoop(reg, mock, opts)

	ctx := context.Background()
	history, err := loop.ExecuteTurn(ctx, "Refactor files A and B", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn with DAG failed: %v", err)
	}

	// 验证最终状态机完成回 Idle
	if loop.Machine().Phase() != machine.PhaseIdle {
		t.Fatalf("expected machine phase Idle, got %s", loop.Machine().Phase())
	}

	// 验证步 2 的 edit 成功执行且未触发 pre-read violation (证明 DAG 调度器 tracker 生效)
	contentA, _ := os.ReadFile(fileA)
	if !strings.Contains(string(contentA), "Modified Line") {
		t.Fatalf("file A was not edited: %s", string(contentA))
	}

	// 验证工具历史严格闭合（铁律 2）。
	//
	// 不再断言「c1/c2/c3 都必须出现在最终历史里」：预算只有 300 token，
	// 早期读取（c1/c2）会被本地裁剪或压缩丢出窗口，这是预期行为。
	// 真正的不变式是：留下来的每条 tool 结果都有对应的 assistant toolCall，
	// 留下为每条 assistant toolCall 都有结果——不允许孤儿。
	pending := map[string]bool{}
	for _, m := range history {
		for _, tc := range m.ToolCalls {
			pending[tc.ID] = true
		}
		if m.Role == types.RoleTool {
			if !pending[m.ToolCallID] {
				t.Fatalf("orphan tool result %q: its assistant tool call was trimmed away", m.ToolCallID)
			}
			delete(pending, m.ToolCallID)
		}
	}
	if len(pending) > 0 {
		t.Fatalf("dangling tool calls after turn: %+v", pending)
	}
}

type mockRetriever struct {
	recalled string
}

func (r *mockRetriever) Recall(ctx context.Context, query string) (string, []string, error) {
	return r.recalled, []string{"mock.md"}, nil
}

type mockExtractor struct {
	mu           sync.Mutex
	triggeredLen int
}

func (e *mockExtractor) TriggerAsync(history []types.ModelMessage) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.triggeredLen = len(history)
}

// modelAwareExtractor 实现可选的 ModelAwareMemoryExtractor：loop 必须优先走
// TriggerAsyncWithModel，并把本轮实际生效的客户端传进来。
type modelAwareExtractor struct {
	mu    sync.Mutex
	calls int
	model ModelClient
}

func (e *modelAwareExtractor) TriggerAsync(history []types.ModelMessage) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = -1 // 不应走到旧路径
}

func (e *modelAwareExtractor) TriggerAsyncWithModel(history []types.ModelMessage, model ModelClient) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	e.model = model
}

func TestTurnLoop_MemoryRecallAndExtractionPipeline(t *testing.T) {
	reg := tools.NewRegistry()
	mockM := &mockModelClient{
		steps: []*ModelStepResponse{
			{Text: "Memory-aware response delivered."},
		},
	}

	retriever := &mockRetriever{recalled: "<system-reminder>User preference: prefers pure Go</system-reminder>"}
	extractor := &mockExtractor{}

	loop := NewTurnLoop(reg, mockM, TurnLoopOptions{
		MaxSteps:       3,
		SemanticRecall: true,
		Retriever:      retriever,
		Extractor:      extractor,
		SystemPrompt:   "You are CoFellow.",
	})

	history, err := loop.ExecuteTurn(context.Background(), "How should we compile this project?", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	// 验证系统提示词已被装配；召回正文走尾部公告，不再进 system。
	if len(history) < 3 {
		t.Fatalf("expected at least 3 messages (System, User, Assistant), got %d", len(history))
	}
	if history[0].Role != types.RoleSystem {
		t.Fatalf("expected message 0 to be System, got %s", history[0].Role)
	}
	if strings.Contains(history[0].Content.Text, "prefers pure Go") {
		t.Fatalf("recalled memory must not be in system prompt (it would break the cache prefix)")
	}
	if !strings.Contains(historyText(history), "prefers pure Go") {
		t.Fatalf("recalled memory missing from history announcements")
	}

	// 验证异步提取器已被触发
	extractor.mu.Lock()
	defer extractor.mu.Unlock()
	if extractor.triggeredLen != len(history) {
		t.Fatalf("expected extractor to be triggered with %d messages, got %d", len(history), extractor.triggeredLen)
	}
}

// TestTurnLoop_MemoryExtractionUsesSessionModel 锁定「提炼用本轮实际模型」：
// 会话模型 SetModel 之后，提取器必须收到该客户端，而不是构造期的全局客户端。
func TestTurnLoop_MemoryExtractionUsesSessionModel(t *testing.T) {
	reg := tools.NewRegistry()
	globalModel := &mockModelClient{steps: []*ModelStepResponse{{Text: "global"}}}
	extractor := &modelAwareExtractor{}
	loop := NewTurnLoop(reg, globalModel, TurnLoopOptions{
		MaxSteps:     3,
		Extractor:    extractor,
		SystemPrompt: "You are CoFellow.",
	})
	sessionModel := &mockModelClient{steps: []*ModelStepResponse{{Text: "session"}}}
	loop.SetModel(sessionModel)

	if _, err := loop.ExecuteTurn(context.Background(), "hello", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	extractor.mu.Lock()
	defer extractor.mu.Unlock()
	if extractor.calls != 1 {
		t.Fatalf("expected model-aware extraction called once, got %d", extractor.calls)
	}
	if extractor.model != sessionModel {
		t.Fatal("extractor must receive the session model client, got the construction-time one")
	}
}

type detailedMockRetriever struct {
	recalled    string
	items       []types.RecalledMemoryItem
	sawTurnSink bool
}

func (r *detailedMockRetriever) Recall(ctx context.Context, query string) (string, []string, error) {
	if types.TurnSinkFrom(ctx) != nil {
		r.sawTurnSink = true
	}
	files := make([]string, 0, len(r.items))
	for _, item := range r.items {
		files = append(files, item.Filename)
	}
	return r.recalled, files, nil
}

func (r *detailedMockRetriever) RecallDetails(ctx context.Context, query string) (string, []types.RecalledMemoryItem, error) {
	if types.TurnSinkFrom(ctx) != nil {
		r.sawTurnSink = true
	}
	return r.recalled, r.items, nil
}

func TestTurnLoop_MemoryRecallStripsSinkAndEmitsMemoryEvent(t *testing.T) {
	reg := tools.NewRegistry()
	mockM := &mockModelClient{
		steps: []*ModelStepResponse{
			{Text: "Done."},
		},
	}
	retriever := &detailedMockRetriever{
		recalled: "<system-reminder>recalled</system-reminder>",
		items: []types.RecalledMemoryItem{
			{Filename: "a.md", Title: "记忆 A", Description: "摘要 A", Type: "project"},
			{Filename: "b.md", Title: "记忆 B", Description: "摘要 B", Type: "feedback"},
		},
	}
	loop := NewTurnLoop(reg, mockM, TurnLoopOptions{
		MaxSteps:       3,
		SemanticRecall: true,
		Retriever:      retriever,
		SystemPrompt:   "You are CoFellow.",
	})

	sink := &eventSink{}
	ctx := types.WithTurnSink(context.Background(), sink)
	if _, err := loop.ExecuteTurn(ctx, "hello world", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	if retriever.sawTurnSink {
		t.Fatal("TurnLoop passed parent TurnSink into Retriever")
	}

	sink.mu.Lock()
	defer sink.mu.Unlock()
	var gotPayload types.MemoryRecalledPayload
	found := false
	for _, ev := range sink.events {
		if ev.Kind == types.EventMemoryRecalled {
			if err := ev.DecodePayload(&gotPayload); err != nil {
				t.Fatalf("decode memory.recalled: %v", err)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("expected EventMemoryRecalled, got %v", sink.kinds())
	}
	if len(gotPayload.Items) != 2 || gotPayload.Items[0].Filename != "a.md" || gotPayload.Items[1].Title != "记忆 B" {
		t.Fatalf("unexpected memory payload: %+v", gotPayload)
	}
}

func TestTurnLoop_MemoryRecallEmptyDoesNotEmitMemoryEvent(t *testing.T) {
	reg := tools.NewRegistry()
	mockM := &mockModelClient{
		steps: []*ModelStepResponse{
			{Text: "Done."},
		},
	}
	retriever := &detailedMockRetriever{}
	loop := NewTurnLoop(reg, mockM, TurnLoopOptions{
		MaxSteps:       3,
		SemanticRecall: true,
		Retriever:      retriever,
	})

	sink := &eventSink{}
	ctx := types.WithTurnSink(context.Background(), sink)
	if _, err := loop.ExecuteTurn(ctx, "hello world", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	for _, k := range sink.kinds() {
		if k == types.EventMemoryRecalled {
			t.Fatalf("did not expect EventMemoryRecalled when no memories matched, got %v", sink.kinds())
		}
	}
}

// modelAwareRetriever 只实现 ModelAwareSessionMemoryRetriever，记录 loop 传入的模型。
type modelAwareRetriever struct {
	mu       sync.Mutex
	model    ModelClient
	recalled string
}

func (r *modelAwareRetriever) Recall(context.Context, string) (string, []string, error) {
	return r.recalled, []string{"mock.md"}, nil
}

func (r *modelAwareRetriever) RecallExcluding(context.Context, string, map[string]bool) (string, []types.RecalledMemoryItem, error) {
	return r.recalled, nil, nil
}

func (r *modelAwareRetriever) RecallExcludingWithModel(_ context.Context, _ string, _ map[string]bool, model ModelClient) (string, []types.RecalledMemoryItem, error) {
	r.mu.Lock()
	r.model = model
	r.mu.Unlock()
	return r.recalled, nil, nil
}

func TestTurnLoop_MemoryRecallUsesSessionModel(t *testing.T) {
	reg := tools.NewRegistry()
	globalModel := &mockModelClient{steps: []*ModelStepResponse{{Text: "global"}}}
	retriever := &modelAwareRetriever{recalled: "<system-reminder>memory</system-reminder>"}
	loop := NewTurnLoop(reg, globalModel, TurnLoopOptions{
		MaxSteps:       3,
		SemanticRecall: true,
		Retriever:      retriever,
		SystemPrompt:   "You are CoFellow.",
	})
	sessionModel := &mockModelClient{steps: []*ModelStepResponse{{Text: "session"}}}
	loop.SetModel(sessionModel)

	if _, err := loop.ExecuteTurn(context.Background(), "how should we build this project?", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	retriever.mu.Lock()
	defer retriever.mu.Unlock()
	if retriever.model != sessionModel {
		t.Fatal("memory recall must use the session model, got the construction-time one")
	}
}

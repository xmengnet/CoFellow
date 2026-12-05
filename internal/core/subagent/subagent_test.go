package subagent

import (
	"context"
	"encoding/json"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
	"strings"
	"testing"
	"time"
)

// mockModelClient 模拟模型客户端
type mockModelClient struct {
	chatFunc func(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error)
}

func (m *mockModelClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	return m.chatFunc(ctx, messages, toolDefs)
}

func TestSubagent_SpawnSync(t *testing.T) {
	baseReg := tools.NewRegistry()
	_ = baseReg.Register(&builtin.ReadTool{})
	_ = baseReg.Register(&builtin.WriteTool{})

	var capturedToolDefs []tools.ToolMetadata
	mockModel := &mockModelClient{
		chatFunc: func(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			capturedToolDefs = toolDefs
			return &loop.ModelStepResponse{
				Text: "Exploration complete. Found 3 key structures in the repo.",
			}, nil
		},
	}

	mgr := NewManager(baseReg, mockModel)
	agentTool := NewAgentTool(mgr)

	// 子智能体以 explore 类型运行 (只读，不允许写)
	inputJSON := []byte(`{
		"description": "explore codebase",
		"prompt": "Find all entry points",
		"subagent_type": "explore",
		"run_in_background": false
	}`)

	out, err := agentTool.Execute(context.Background(), inputJSON)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(out, "Found 3 key structures") {
		t.Errorf("expected report in output, got: %s", out)
	}

	// 验证工具隔离白名单：explore 类型仅允许 read 工具，不允许 write
	for _, td := range capturedToolDefs {
		if td.Name == "write" {
			t.Errorf("tool 'write' should not be exposed to explore subagent!")
		}
	}
}

func TestSubagent_SpawnAsync(t *testing.T) {
	baseReg := tools.NewRegistry()
	_ = baseReg.Register(&builtin.ReadTool{})

	mockModel := &mockModelClient{
		chatFunc: func(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			time.Sleep(50 * time.Millisecond)
			return &loop.ModelStepResponse{
				Text: "Async background processing finished.",
			}, nil
		},
	}

	mgr := NewManager(baseReg, mockModel)
	agentTool := NewAgentTool(mgr)

	inputJSON := []byte(`{
		"description": "background indexing",
		"prompt": "Index codebase",
		"subagent_type": "general-purpose",
		"run_in_background": true
	}`)

	out, err := agentTool.Execute(context.Background(), inputJSON)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(out, "launched in background") {
		t.Fatalf("expected async notice, got: %s", out)
	}

	// 提取 Agent ID
	instances := mgr.List()
	if len(instances) != 1 {
		t.Fatalf("expected 1 instance, got %d", len(instances))
	}
	inst := instances[0]

	// 等待完成
	select {
	case <-inst.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("subagent async execution timed out")
	}

	if inst.GetStatus() != StatusCompleted {
		t.Errorf("expected status completed, got %v", inst.GetStatus())
	}

	rep, subErr := inst.GetReport()
	if subErr != "" {
		t.Errorf("expected no error, got %s", subErr)
	}
	if !strings.Contains(rep, "Async background processing finished") {
		t.Errorf("unexpected report: %s", rep)
	}
}

func TestSubagent_SendMessage(t *testing.T) {
	baseReg := tools.NewRegistry()

	step := 0
	mockModel := &mockModelClient{
		chatFunc: func(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
			step++
			if step == 1 {
				return &loop.ModelStepResponse{
					Text: "Initial response from subagent.",
				}, nil
			}
			return &loop.ModelStepResponse{
				Text: "Follow-up response answering your question.",
			}, nil
		},
	}

	mgr := NewManager(baseReg, mockModel)
	agentTool := NewAgentTool(mgr)
	sendMsgTool := NewSendMessageTool(mgr)

	// 1. 启动子 Agent
	startInput, _ := json.Marshal(SpawnOptions{
		Description:  "init task",
		Prompt:       "hello subagent",
		SubagentType: TypeGeneralPurpose,
	})
	_, err := agentTool.Execute(context.Background(), startInput)
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}

	inst := mgr.List()[0]

	// 2. 发送追问消息
	sendInput, _ := json.Marshal(SendMessageInput{
		To:      inst.ID,
		Message: "can you explain more?",
	})
	reply, err := sendMsgTool.Execute(context.Background(), sendInput)
	if err != nil {
		t.Fatalf("send message failed: %v", err)
	}

	if !strings.Contains(reply, "Follow-up response") {
		t.Errorf("expected follow-up reply, got: %s", reply)
	}
}

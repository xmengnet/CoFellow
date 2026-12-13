package loop

import (
	"context"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 2026-12-13 报障：上下文容量面板出现 20% 的「其他」，用户无法判断成分。
// 根因：拆解把「供应商真实 prompt tokens - 字符估算」当成了第 7 个来源，
// 于是 DeepSeek V4 回放的 reasoning、图片与分词器误差全部落进「其他」。
// 这里的测试钉住新口径：只有已识别来源，占比收敛到真实 Total。
func TestComputeContextBreakdown_ClassifiesKnownSourcesOnly(t *testing.T) {
	history := []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("system prompt")},
		{Role: types.RoleUser, Content: types.NewTextContent("用户输入")},
		// 合成注记（项目指令 / 技能清单 / 提醒）= 原版 meta_user_context。
		{Role: types.RoleUser, Content: types.NewTextContent("[System Note: 项目指令]"), Synthetic: true},
		// tool-call 续轮会把当前轮 reasoning 原样回放，必须计入占用。
		{Role: types.RoleAssistant, Content: types.NewTextContent(""),
			ToolCalls: []types.ModelToolCall{{ID: "tc1", Name: "read", Input: []byte(`{"path":"a.go"}`)}},
			Reasoning: "这里是模型本轮的思考"},
		{Role: types.RoleTool, ToolCallID: "tc1", Content: types.NewTextContent("file body")},
	}
	usage := &types.TokenUsage{PromptTokens: 100000}

	got := computeContextBreakdown(history, nil, TurnLoopOptions{}, usage)

	if got.Other != 0 {
		t.Fatalf("拆解不应再有残差类「其他」: %+v", got)
	}
	if got.Total != 100000 || got.Sum() != 100000 {
		t.Fatalf("占比分母必须收敛到真实 prompt tokens: %+v", got)
	}
	if got.MetaUserContext <= 0 {
		t.Fatalf("合成注记应归入「上下文注入」而不是消息: %+v", got)
	}
	if got.Messages <= 0 {
		t.Fatalf("真实对话应留在「消息」: %+v", got)
	}
	// reasoning 计入消息：把它拿掉后消息占比应明显变小。
	withoutReasoning := append([]types.ModelMessage(nil), history...)
	withoutReasoning[3].Reasoning = ""
	base := computeContextBreakdown(withoutReasoning, nil, TurnLoopOptions{}, usage)
	if got.Messages <= base.Messages {
		t.Fatalf("回放的 reasoning 必须计入消息: with=%d without=%d", got.Messages, base.Messages)
	}
}

// 投影剥掉的 reasoning 不算占用：没有发出去的内容不该出现在面板上。
func TestComputeContextBreakdown_SkipsOmittedReasoning(t *testing.T) {
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("answer"),
			Reasoning: "old reasoning", ReasoningOmitted: true},
	}
	got := computeContextBreakdown(history, nil, TurnLoopOptions{}, &types.TokenUsage{PromptTokens: 500})
	without := computeContextBreakdown([]types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("answer")},
	}, nil, TurnLoopOptions{}, &types.TokenUsage{PromptTokens: 500})
	if got.Messages != without.Messages {
		t.Fatalf("被投影剥掉的 reasoning 不应计入: with=%d without=%d", got.Messages, without.Messages)
	}
}

// 空拆解（没有任何分类）时保持全零，交给 UI 走「已知占用归入消息」的兜底。
func TestComputeContextBreakdown_EmptyHistory(t *testing.T) {
	got := computeContextBreakdown(nil, nil, TurnLoopOptions{}, nil)
	if !got.IsZero() {
		t.Fatalf("空历史不应造出分类: %+v", got)
	}
}

// 实现 RequestProjector 的客户端让拆解基于真正发送的序列。
type projectingClient struct {
	mu       sync.Mutex
	lastSent []types.ModelMessage
	project  func([]types.ModelMessage) []types.ModelMessage
}

func (c *projectingClient) Chat(_ context.Context, messages []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	c.mu.Lock()
	c.lastSent = messages
	c.mu.Unlock()
	return &ModelStepResponse{}, nil
}

func (c *projectingClient) ProjectRequest(messages []types.ModelMessage) []types.ModelMessage {
	if c.project == nil {
		return messages
	}
	return c.project(messages)
}

// requestHistoryForBreakdown 优先使用客户端的投影；不支持时原样返回。
func TestRequestHistoryForBreakdown_UsesProjector(t *testing.T) {
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a")},
	}
	client := &projectingClient{project: func(in []types.ModelMessage) []types.ModelMessage {
		return in[:1]
	}}
	got := requestHistoryForBreakdown(client, history)
	if len(got) != 1 {
		t.Fatalf("应使用客户端投影后的历史: %+v", got)
	}
	if plain := requestHistoryForBreakdown(nil, history); len(plain) != len(history) {
		t.Fatalf("没有投影能力时应原样返回: %+v", plain)
	}
}

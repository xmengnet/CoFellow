package agent

import (
	"context"
	"fmt"
	"strings"

	corecontext "zcode-go/internal/core/context"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
)

// modelSummarizer 用当前会话模型生成压缩摘要。
//
// 三条不变量：
//  1. 不带工具（ToolDefsForSummary 返回 nil），从根上避免「压缩时执行工具」；
//  2. ctx 不挂 TurnSink，模型输出因此静默，不会把摘要刷进聊天流
//     （model 层对无 sink 的调用是 fail-closed，见 openai.go 的 emitText）；
//  3. 模型返回 tool call 一律判失败，即使 provider 忽略了「不要调工具」的指令。
type modelSummarizer struct {
	client loop.ModelClient
}

func newModelSummarizer(client loop.ModelClient) *modelSummarizer {
	if client == nil {
		return nil
	}
	return &modelSummarizer{client: client}
}

func (s *modelSummarizer) Summarize(ctx context.Context, messages []types.ModelMessage) (string, error) {
	if s == nil || s.client == nil {
		return "", fmt.Errorf("no model client for compaction")
	}
	// 静默：显式剥离 sink，避免调用方 ctx 里残留的订阅把摘要当正文播出去。
	ctx = types.WithoutTurnSink(ctx)
	resp, err := s.client.Chat(ctx, corecontext.CompactMessages(messages), corecontext.ToolDefsForSummary())
	if err != nil {
		return "", fmt.Errorf("compaction model request failed: %w", err)
	}
	if resp == nil {
		return "", fmt.Errorf("compaction model returned no response")
	}
	if err := corecontext.EnsureNoToolCalls(resp.ToolCalls); err != nil {
		return "", err
	}
	summary := corecontext.FormatSummary(resp.Text)
	if strings.TrimSpace(summary) == "" {
		return "", fmt.Errorf("compaction model returned empty summary")
	}
	return summary, nil
}

var _ corecontext.Summarizer = (*modelSummarizer)(nil)

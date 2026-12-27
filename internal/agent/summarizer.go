package agent

import (
	"context"
	"fmt"
	"strings"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/logging"
)

// modelSummarizer 用当前会话模型生成压缩摘要。
//
// 三条不变量：
//  1. 不带工具（ToolDefsForSummary 返回 nil），从根上避免「压缩时执行工具」；
//  2. ctx 不挂 TurnSink，模型输出因此静默，不会把摘要刷进聊天流
//     （model 层对无 sink 的调用是 fail-closed，见 openai.go 的 emitText）；
//  3. 模型返回 tool call 一律判失败，即使 provider 忽略了「不要调工具」的指令。
//
// client 与 provider 二选一：每会话 runner 用 provider 取「此刻」的模型，
// SetModel 热切换后摘要也跟着走；静态 client 只用于模型固定的宿主（自动化）。
type modelSummarizer struct {
	client   loop.ModelClient
	provider func() loop.ModelClient
}

func newModelSummarizer(client loop.ModelClient) *modelSummarizer {
	if client == nil {
		return nil
	}
	return &modelSummarizer{client: client}
}

// newModelSummarizerFor 创建跟随 provider 的摘要器（provider 每次调用时解析）。
func newModelSummarizerFor(provider func() loop.ModelClient) *modelSummarizer {
	if provider == nil {
		return nil
	}
	return &modelSummarizer{provider: provider}
}

func (s *modelSummarizer) clientNow() loop.ModelClient {
	if s == nil {
		return nil
	}
	if s.provider != nil {
		if client := s.provider(); client != nil {
			return client
		}
	}
	return s.client
}

func (s *modelSummarizer) Summarize(ctx context.Context, messages []types.ModelMessage, instructions string) (string, error) {
	client := s.clientNow()
	if client == nil {
		return "", fmt.Errorf("no model client for compaction")
	}
	// 静默：显式剥离 sink，避免调用方 ctx 里残留的订阅把摘要当正文播出去。
	ctx = types.WithoutTurnSink(ctx)
	resp, err := client.Chat(ctx, corecontext.CompactMessages(messages, instructions), corecontext.ToolDefsForSummary())
	if err != nil && isMediaTooLargeError(err) {
		// 图片/文件块对摘要没有价值，但会让整个压缩失败：
		// 去掉媒体后重试一次。
		stripped := corecontext.StripMediaForCompact(messages)
		resp, err = client.Chat(ctx, corecontext.CompactMessages(stripped, instructions), corecontext.ToolDefsForSummary())
	}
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
	// 摘要被输出上限截断时告警：压缩本身成功，但摘要可能丢了后半段，
	// 摘要被输出上限截断时告警。
	if strings.EqualFold(strings.TrimSpace(resp.FinishReason), "length") {
		logging.New("agent.summarizer").Warn("compact.summary.output_limit", "Compaction summary hit the output limit", logging.Fields{
			Context: map[string]any{
				"finishReason": resp.FinishReason,
				"summaryChars": len(summary),
			},
		})
	}
	return summary, nil
}

var _ corecontext.Summarizer = (*modelSummarizer)(nil)

// isMediaTooLargeError 判断摘要请求是否因图片/文件过大被拒。
//
// 各家文案不同（image too large / exceeds the maximum / invalid image size），
// 只认「媒体 + 大小」的组合，避免把普通 400 误判成可去媒体重试。
func isMediaTooLargeError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	media := strings.Contains(msg, "image") || strings.Contains(msg, "media") ||
		strings.Contains(msg, "attachment") || strings.Contains(msg, "file")
	size := strings.Contains(msg, "too large") || strings.Contains(msg, "exceed") ||
		strings.Contains(msg, "size") || strings.Contains(msg, "limit")
	return media && size
}

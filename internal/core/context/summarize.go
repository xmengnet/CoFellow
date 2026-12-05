package context

import (
	"context"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// Summarizer 生成压缩摘要。
//
// 与 loop.ModelClient 解耦：Core 只声明「给我一段总结」，
// 具体走哪个模型由 Runtime 注入（当前实现见 internal/agent/model_summarizer.go）。
type Summarizer interface {
	Summarize(ctx context.Context, messages []types.ModelMessage) (string, error)
}

// CompactPrompt 是对齐原版的压缩指令。
//
// 为什么不是「一句话总结」：长任务压缩后模型只能靠这段文本继续，
// 必须保住用户约束、文件路径、已做/未做的事；否则会出现「摘要说做完了」的幻觉。
const CompactPrompt = `CRITICAL: Respond with TEXT ONLY. Do NOT call any tools.

Your task is to create a detailed summary of the conversation so far, paying close attention to the user's explicit requests and constraints and your previous actions.

Wrap your analysis in <analysis> tags, then produce the final summary inside <summary> tags with these sections:

1. Primary Request and Intent
2. Key Technical Concepts
3. Files and Code Sections
4. Errors and fixes
5. Problem Solving
6. All user messages (verbatim constraints and security rules must be preserved exactly)
7. Pending Tasks
8. Current Work
9. Optional Next Step

REMINDER: Do NOT call any tools. Respond with plain text only — an <analysis> block followed by a <summary> block. Tool calls will be rejected and you will fail the task.`

// FormatSummary 去掉分析块，保留 summary 正文。
//
// 与模型输出格式解耦：模型没按标签输出时，非空正文原样接受，
// 避免「格式差一点就整轮压缩失败」。
func FormatSummary(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	if start := strings.Index(text, "<analysis>"); start >= 0 {
		if end := strings.Index(text[start:], "</analysis>"); end >= 0 {
			text = strings.TrimSpace(text[:start] + text[start+end+len("</analysis>"):])
		}
	}
	if start := strings.Index(text, "<summary>"); start >= 0 {
		if end := strings.Index(text[start:], "</summary>"); end >= 0 {
			inner := strings.TrimSpace(text[start+len("<summary>") : start+end])
			text = strings.TrimSpace(text[:start] + "Summary:\n" + inner + text[start+end+len("</summary>"):])
		}
	}
	return strings.TrimSpace(text)
}

// CompactMessages 把待总结的历史组织成摘要请求的输入。
//
// 保留原始 context prefix（system 提示词）——原版同样把它作为前缀，
// 否则摘要会丢掉「当前工作目录/工具能力」这类长期事实。
func CompactMessages(history []types.ModelMessage) []types.ModelMessage {
	out := make([]types.ModelMessage, 0, len(history)+1)
	out = append(out, history...)
	out = append(out, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent(CompactPrompt),
	})
	return out
}

// EnsureNoToolCalls 拒绝摘要返回工具调用。
//
// prompt 里已经写了「不要调用工具」，但模型仍可能返回 tool call；
// 代码层面必须硬拒绝，否则会出现「压缩时执行了工具」这种不可接受的副作用。
func EnsureNoToolCalls(toolCalls []types.ModelToolCall) error {
	if len(toolCalls) > 0 {
		return fmt.Errorf("compaction summarizer returned %d tool call(s); tool use is not allowed during compaction", len(toolCalls))
	}
	return nil
}

// ToolDefsForSummary 返回摘要请求使用的工具目录。
//
// 当前选择空工具：原版带全量工具是为了命中主循环的 prompt cache，
// Go 侧尚无该缓存链路，空工具更省 token 也更安全。
func ToolDefsForSummary() []tools.ToolMetadata { return nil }

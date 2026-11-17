package context

import (
	"strings"
	"unicode/utf8"

	"zcode-go/internal/core/types"
)

const (
	ClearedToolResultMarker = "[Old tool result content cleared]"
)

// BudgetOptions 上下文预算与压缩策略配置
type BudgetOptions struct {
	MaxTokens           int // 最大上下文预算 (达到后触发压缩)
	KeepRecentToolTurns int // 保持最近几轮工具输出不被清除 (默认 2)
}

// DefaultBudgetOptions 默认预算配置
func DefaultBudgetOptions() BudgetOptions {
	return BudgetOptions{
		MaxTokens:           32000,
		KeepRecentToolTurns: 2,
	}
}

// EstimateTokens 估算消息切片的总 Token 数量
func EstimateTokens(messages []types.ModelMessage) int {
	total := 0
	for _, m := range messages {
		total += estimateStringTokens(m.Content.Text)
		for _, b := range m.Content.Blocks {
			total += estimateStringTokens(b.Text)
		}
		for _, tc := range m.ToolCalls {
			total += estimateStringTokens(tc.Name) + estimateStringTokens(string(tc.Input))
		}
	}
	return total
}

func estimateStringTokens(s string) int {
	if s == "" {
		return 0
	}
	charCount := utf8.RuneCountInString(s)
	// 中英混合平摊：大约 3.5 字符 ~ 1 Token
	tokens := charCount / 3
	if tokens == 0 {
		return 1
	}
	return tokens
}

// EstimateStringTokens 暴露单段文本的估算口径，供上下文占用分类统计使用。
func EstimateStringTokens(s string) int { return estimateStringTokens(s) }

// Microcompact 对历史消息进行微压缩：
// 仅清除超出保留窗口且已被消费完毕的早期工具输出，将正文替换为 ClearedToolResultMarker；
// 严格保留 ToolCallID、ToolName、参数与结构拓扑不变！
func Microcompact(messages []types.ModelMessage, opts BudgetOptions) ([]types.ModelMessage, bool) {
	if opts.MaxTokens <= 0 {
		opts.MaxTokens = 32000
	}
	if opts.KeepRecentToolTurns <= 0 {
		opts.KeepRecentToolTurns = 2
	}

	currentTokens := EstimateTokens(messages)
	if currentTokens <= opts.MaxTokens {
		return messages, false
	}

	// 找出所有 RoleTool 的位置
	var toolIndices []int
	for i, m := range messages {
		if m.Role == types.RoleTool {
			toolIndices = append(toolIndices, i)
		}
	}

	if len(toolIndices) <= opts.KeepRecentToolTurns {
		// 工具结果总数在保护窗口内，无需压缩
		return messages, false
	}

	// 浅拷贝切片
	compacted := make([]types.ModelMessage, len(messages))
	copy(compacted, messages)

	cutoffIndex := len(toolIndices) - opts.KeepRecentToolTurns
	modified := false

	for k := 0; k < cutoffIndex; k++ {
		idx := toolIndices[k]
		targetMsg := &compacted[idx]

		// 若当前工具输出未被清除且长度显著
		if targetMsg.Content.Text != ClearedToolResultMarker && len(targetMsg.Content.Text) > len(ClearedToolResultMarker) {
			targetMsg.Content = types.ModelMessageContent{
				IsText: true,
				Text:   ClearedToolResultMarker,
			}
			modified = true
		}
	}

	return compacted, modified
}

// EnforceBudget 执行全套上下文预算管理：
// 1. 先做 Microcompact 清除过期工具输出；
// 2. 若 token 仍超过 MaxTokens，安全执行滑动窗口修剪（保留 System 提示词与最近活跃交互，绝不破坏 ToolCall-ToolResult 闭合拓扑）；
func EnforceBudget(messages []types.ModelMessage, opts BudgetOptions) ([]types.ModelMessage, bool) {
	compacted, modified := Microcompact(messages, opts)
	currentTokens := EstimateTokens(compacted)
	if currentTokens <= opts.MaxTokens || len(compacted) <= 4 {
		return compacted, modified
	}

	// 保留 SystemPrompt (如果有)
	startOffset := 0
	var sysMsg *types.ModelMessage
	if len(compacted) > 0 && compacted[0].Role == types.RoleSystem {
		startOffset = 1
		sysMsg = &compacted[0]
	}

	keepTailCount := 4
	if len(compacted)-startOffset <= keepTailCount {
		return compacted, modified
	}

	dropEndIdx := len(compacted) - keepTailCount
	// 避免切断在孤立的 RoleTool 前面
	for dropEndIdx < len(compacted) && compacted[dropEndIdx].Role == types.RoleTool {
		dropEndIdx++
	}

	var result []types.ModelMessage
	if sysMsg != nil {
		result = append(result, *sysMsg)
	}

	noticeMsg := types.ModelMessage{
		Role: types.RoleUser,
		Content: types.ModelMessageContent{
			IsText: true,
			Text:   "[System Note: Earlier conversation turns truncated to fit model context window budget.]",
		},
	}
	result = append(result, noticeMsg)
	result = append(result, compacted[dropEndIdx:]...)

	return result, true
}

// AssembleSystemPrompt 动态组装高命中率系统提示词 (Prompt Caching 友好设计)
func AssembleSystemPrompt(baseSystemPrompt, workspacePath string, recalledMemoriesBlock string) types.ModelMessage {
	return AssembleSystemPromptWithSkills(baseSystemPrompt, workspacePath, recalledMemoriesBlock, "")
}

// AssembleSystemPromptWithSkills 动态组装包含记忆与技能清单的系统提示词
func AssembleSystemPromptWithSkills(baseSystemPrompt, workspacePath string, recalledMemoriesBlock, skillsBlock string) types.ModelMessage {
	var sb strings.Builder
	sb.WriteString(strings.TrimSpace(baseSystemPrompt))
	sb.WriteString("\n\n")

	sb.WriteString("## Environment Context\n")
	sb.WriteString("- Working Directory: " + workspacePath + "\n\n")

	if recalledMemoriesBlock != "" {
		sb.WriteString(strings.TrimSpace(recalledMemoriesBlock))
		sb.WriteString("\n\n")
	}

	if skillsBlock != "" {
		sb.WriteString(strings.TrimSpace(skillsBlock))
		sb.WriteString("\n")
	}

	return types.ModelMessage{
		Role: types.RoleSystem,
		Content: types.ModelMessageContent{
			IsText: true,
			Text:   sb.String(),
		},
	}
}

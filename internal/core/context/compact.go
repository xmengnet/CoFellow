package context

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/core/types"
)

const (
	ClearedToolResultMarker = "[Old tool result content cleared]"
)

// BudgetOptions 上下文预算与压缩策略配置
type BudgetOptions struct {
	MaxTokens           int // 最大上下文预算 (达到后触发压缩)
	KeepRecentToolTurns int // 保持最近几轮工具输出不被清除 (默认 2)
	// KeepRecentGroups 是摘要压缩时保留的最近 assistant 轮次数（默认 1）。
	// 原版 Auto/Reactive 默认保留最后 1 组；Go 沿用同一语义。
	KeepRecentGroups int
	// KeepRecentGroupsSet 为 true 时，KeepRecentGroups 的 0 表示「连保留段一起总结」。
	// 用于 reactive 的二次压缩：第一次压完可能只剩一轮，此时必须允许清空保留段。
	KeepRecentGroupsSet bool
	// ForceTrim 让本地裁剪在「已低于预算」时也执行一次。
	// 模型明确报超窗说明估算低估，reactive 必须能真正缩短历史。
	ForceTrim bool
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
		// ModelMessageContent 是联合体：IsText 时只有 Text，块内容时只有 Blocks。
		// 旧实现把两者相加，附件/多模态消息会被重复计一遍。
		if m.Content.HasBlocks() {
			for _, b := range m.Content.Blocks {
				total += estimateStringTokens(b.Text)
			}
		} else {
			total += estimateStringTokens(m.Content.Text)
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
	trimmed, _, modified := EnforceBudgetWithTrim(messages, opts)
	return trimmed, modified
}

// BudgetTrim 描述一次预算裁剪丢弃了哪一段历史。
//
// 用途：循环把它转换成 CompactBoundary，让投影能按稳定 ID 重建，
// 而不是靠「丢中间消息」直接覆盖 transcript。
// 只在真的发生了裁剪时返回；System 提示词与尾部保留段都不算被覆盖。
type BudgetTrim struct {
	// DroppedFromID/DroppedToID 是被丢掉的原始消息 ID（闭区间）。
	// 为空表示调用方传入的历史本身缺少 ID（旧数据），调用方应保守跳过边界写入。
	DroppedFromID string
	DroppedToID   string
	// KeptFromID 是尾部保留段的第一条消息 ID。
	KeptFromID string
	PreTokens  int
	PostTokens int
}

// EnforceBudgetWithTrim 与 EnforceBudget 相同，但额外返回被裁剪区间。
// modified 为 true 且 trim 有效时，调用方应据此生成压缩边界。
func EnforceBudgetWithTrim(messages []types.ModelMessage, opts BudgetOptions) ([]types.ModelMessage, *BudgetTrim, bool) {
	preTokens := EstimateTokens(messages)
	compacted, modified := Microcompact(messages, opts)
	currentTokens := EstimateTokens(compacted)
	if !opts.ForceTrim && (currentTokens <= opts.MaxTokens || len(compacted) <= 4) {
		return compacted, nil, modified
	}

	// 保留 SystemPrompt (如果有)
	startOffset := 0
	var sysMsg *types.ModelMessage
	if len(compacted) > 0 && compacted[0].Role == types.RoleSystem {
		startOffset = 1
		sysMsg = &compacted[0]
	}

	keepTailCount := 4
	if opts.ForceTrim {
		// 强制压缩时只保系统提示词 + 最近 2 条，否则「已低于预算」的
		// 小历史永远挤不出空间（模型却仍报超窗）。
		keepTailCount = 2
	}
	if len(compacted)-startOffset <= keepTailCount {
		return compacted, nil, modified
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

	trim := &BudgetTrim{
		PreTokens:  preTokens,
		PostTokens: EstimateTokens(result),
	}
	if dropEndIdx > startOffset && dropEndIdx <= len(compacted) {
		trim.DroppedFromID = compacted[startOffset].ID
		trim.DroppedToID = compacted[dropEndIdx-1].ID
	}
	if dropEndIdx < len(compacted) {
		trim.KeptFromID = compacted[dropEndIdx].ID
	}
	return result, trim, true
}

// CompactWithSummary 用模型摘要替换中段历史。
//
// 这是原版 full compact 的语义：保留 context prefix（system 提示词）与最近 N 个
// assistant 轮次，其余交给 Summarizer 总结；返回值只用于本次请求的投影，
// 调用方不得用它覆盖 transcript。
//
// 失败时返回 error，由调用方回退到 EnforceBudgetWithTrim（压缩不能中断用户轮次）。
func CompactWithSummary(
	ctx context.Context,
	history []types.ModelMessage,
	opts BudgetOptions,
	summarizer Summarizer,
	trigger string,
) ([]types.ModelMessage, *types.CompactBoundary, error) {
	if summarizer == nil {
		return history, nil, fmt.Errorf("no summarizer configured")
	}
	keepGroups := 1
	if opts.KeepRecentGroups > 0 || opts.KeepRecentGroupsSet {
		keepGroups = opts.KeepRecentGroups
	}

	prefix, body := splitContextPrefix(history)
	groups := groupByRound(body)
	// 正常路径要求 ≥2 轮且有 assistant（否则没有可总结的内容）。
	// reactive 显式放宽：它面对的是「上一段摘要 + 当前提问」，
	// 原来的 assistant 已被折进摘要，严格校验会把唯一救援路径堵死。
	if len(groups) == 0 || (!opts.ForceTrim && (len(groups) < 2 || !hasAssistant(groups))) {
		return history, nil, fmt.Errorf("not enough history to compact")
	}

	keep := keepGroups
	if keep > len(groups)-1 {
		keep = len(groups) - 1
	}
	// keep==0 是显式要求「连保留段一起总结」，仅供 reactive 二次压缩使用；
	// 普通路径恒 >=1，不会把最新一轮用户请求总结掉。
	if keep < 0 {
		return history, nil, fmt.Errorf("not enough history to compact")
	}
	summarized := groups[:len(groups)-keep]
	preserved := groups[len(groups)-keep:]

	toSummarize := append([]types.ModelMessage(nil), prefix...)
	for _, g := range summarized {
		toSummarize = append(toSummarize, g...)
	}
	preservedMsgs := make([]types.ModelMessage, 0, len(preserved))
	for _, g := range preserved {
		preservedMsgs = append(preservedMsgs, g...)
	}

	rawSummary, err := summarizer.Summarize(ctx, toSummarize)
	if err != nil {
		return history, nil, err
	}
	summary := FormatSummary(rawSummary)
	if summary == "" {
		return history, nil, fmt.Errorf("empty compaction summary")
	}

	boundary := &types.CompactBoundary{
		ID:        fmt.Sprintf("cmp_%d", time.Now().UnixNano()),
		Summary:   summary,
		PreTokens: EstimateTokens(history),
		Trigger:   trigger,
		CreatedAt: time.Now(),
	}
	// 覆盖区间只取正文消息：system 前缀属于保留上下文，不是「被摘要覆盖」的历史。
	// 不再按 len(body)-len(preservedMsgs) 反推——那样在 keep=0（全部总结）时会算错。
	var summarizedBody []types.ModelMessage
	for _, g := range summarized {
		summarizedBody = append(summarizedBody, g...)
	}
	if len(summarizedBody) > 0 {
		boundary.CoverFromID = summarizedBody[0].ID
		boundary.CoverToID = summarizedBody[len(summarizedBody)-1].ID
	}
	if len(preservedMsgs) > 0 {
		boundary.PreservedFromID = preservedMsgs[0].ID
	}

	projected := make([]types.ModelMessage, 0, len(preservedMsgs)+len(prefix)+1)
	projected = append(projected, prefix...)
	projected = append(projected, types.ModelMessage{
		Role:    types.RoleSystem,
		Content: types.NewTextContent(summary),
	})
	projected = append(projected, preservedMsgs...)
	boundary.PostTokens = EstimateTokens(projected)
	return projected, boundary, nil
}

// splitContextPrefix 拆出 system 提示词前缀。
//
// 只认 RoleSystem：Go 的模型消息没有「synthetic 前缀」概念，
// 把 user 消息当前缀会让摘要请求丢历史。
func splitContextPrefix(history []types.ModelMessage) ([]types.ModelMessage, []types.ModelMessage) {
	i := 0
	for i < len(history) && history[i].Role == types.RoleSystem {
		i++
	}
	return history[:i], history[i:]
}

// groupByRound 按「用户消息开始一个新轮次」分组。
//
// 为什么不是按 assistant 起始：assistant 起始会把「下一轮的用户提问」
// 留在上一组里，导致保留最后 1 组时把当前请求一起总结掉，模型就丢了
// 最新意图。按用户起始分组后，一轮 = 用户提问 + assistant 回复 + 其工具结果，
// 既保住当前请求，也不会切断 ToolCall/ToolResult 闭合。
func groupByRound(messages []types.ModelMessage) [][]types.ModelMessage {
	var groups [][]types.ModelMessage
	var current []types.ModelMessage
	for _, m := range messages {
		if m.Role == types.RoleUser && len(current) > 0 {
			groups = append(groups, current)
			current = nil
		}
		current = append(current, m)
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}
	return groups
}

func hasAssistant(groups [][]types.ModelMessage) bool {
	for _, g := range groups {
		for _, m := range g {
			if m.Role == types.RoleAssistant {
				return true
			}
		}
	}
	return false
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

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
	// CompactPromptTooLongRetryMarker 是摘要请求超窗重试时插入的标记。
	// 告诉模型「更早的对话已为压缩重试截断」，避免它以为历史完整。
	CompactPromptTooLongRetryMarker = "[earlier conversation truncated for compaction retry]"
)

// isCompactPromptTooLong 判断摘要请求是否因输入超窗被拒。
//
// 与 loop.isContextOverflowError 同口径，但放在 core/context 内避免反向依赖；
// 必须排除 output token 截断（那是摘要被截短，不是输入超窗）。
func isCompactPromptTooLong(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "max_tokens") || strings.Contains(msg, "output token") {
		return false
	}
	for _, c := range []string{
		"context_length_exceeded",
		"context window exceeded",
		"context_window_exceeded",
		"prompt is too long",
		"prompt too long",
		"input is too long",
		"context exceeded",
		"too many tokens",
	} {
		if strings.Contains(msg, c) {
			return true
		}
	}
	return strings.Contains(msg, "context") &&
		(strings.Contains(msg, "too long") || strings.Contains(msg, "exceed"))
}

// BudgetOptions 上下文预算与压缩策略配置
type BudgetOptions struct {
	MaxTokens           int // 最大上下文预算 (达到后触发压缩)
	KeepRecentToolTurns int // 微压缩保留的最近工具批次组数（默认 5；旧字段名保留兼容）
	// KeepRecentGroups 是摘要压缩时保留的最近 assistant 轮次数（默认 1）。
	// 原版 Auto/Reactive 默认保留最后 1 组；Go 沿用同一语义。
	KeepRecentGroups int
	// KeepRecentGroupsSet 为 true 时，KeepRecentGroups 的 0 表示「连保留段一起总结」。
	// 用于 reactive 的二次压缩：第一次压完可能只剩一轮，此时必须允许清空保留段。
	KeepRecentGroupsSet bool
	// ForceTrim 让本地裁剪在「已低于预算」时也执行一次。
	// 模型明确报超窗说明估算低估，reactive 必须能真正缩短历史。
	ForceTrim bool
	// AutoCompactEnabled 控制模型总结式自动压缩。nil 视为启用。
	AutoCompactEnabled *bool
	// MicrocompactEnabled 控制微压缩（清旧工具输出）。nil 视为关闭（原版同语义）。
	MicrocompactEnabled *bool
	// ContextWindow 是模型声明的上下文窗口（input + output 共享）。
	// 0 表示未知；preflight max_tokens 收缩需要它。
	ContextWindow int
	// MaxOutputTokens 是模型允许的最大输出 token（未声明时默认 32000）。
	MaxOutputTokens int
	// OutputReserveTokens 是自动压缩为输出预留的窗口。
	// 口径：min(maxOutput, max(21000, floor(window*0.08)))。
	OutputReserveTokens int
	// BufferTokens 是阈值与有效窗口之间的安全余量（13000）。
	BufferTokens int
}

// DefaultBudgetOptions 默认预算配置
func DefaultBudgetOptions() BudgetOptions {
	keep := DefaultMicrocompactKeepRecentGroups
	return BudgetOptions{
		MaxTokens:           32000,
		KeepRecentToolTurns: keep,
	}
}

// AutoCompactOn 报告自动压缩是否启用（未显式配置时启用）。
func (o BudgetOptions) AutoCompactOn() bool {
	return o.AutoCompactEnabled == nil || *o.AutoCompactEnabled
}

// MicrocompactOn 报告微压缩是否启用（未显式配置时关闭）。
func (o BudgetOptions) MicrocompactOn() bool {
	return o.MicrocompactEnabled != nil && *o.MicrocompactEnabled
}

// MicrocompactOptions 由预算配置推导微压缩策略。
//
// 阈值不是 MaxTokens：原版从自动压缩阈值乘 0.9 再减 2000 推导，
// 让微压缩先于全量压缩动手（更便宜、损失更小）。
func (o BudgetOptions) MicrocompactOptions() MicrocompactOptions {
	return MicrocompactOptions{
		Enabled:          o.MicrocompactOn(),
		ThresholdTokens:  DefaultMicrocompactThreshold(o.MaxTokens),
		KeepRecentGroups: o.KeepRecentToolTurns,
		// 会话放置超过一小时，即使 token 未到阈值也清一次旧工具输出。
		IdleThresholdMinutes: 60,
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

// EnforceBudget 执行上下文预算管理：超过预算时用滑动窗口修剪历史。
//
// 它不再隐式调用 Microcompact：微压缩是有损操作、有独立阈值与开关，
// 由调用方（TurnLoop）按配置显式决定是否先跑一次。
// 这样「清旧工具输出」与「丢历史」两件事的责任分开了。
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
	compacted := messages
	modified := false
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
	// 保留段必须从「非 tool」消息开始。
	//
	// 为什么：保留段若以 RoleTool 开头，产生它的 assistant（带 toolCalls）
	// 已被裁掉，于是投影里出现一条没有任何调用来源的 tool 结果——
	// 既违反铁律 2（工具历史严格闭合），provider 也会直接拒绝
	// （Anthropic 要求 tool_result 必须紧跟对应的 tool_use）。
	//
	// 两个方向都试：先往后推（把它留在保留段里），推到尾部仍不行
	// 就往前收（把它一起裁掉）。只往后推会在「尾部全是 tool」时失效。
	for dropEndIdx < len(compacted) && compacted[dropEndIdx].Role == types.RoleTool {
		dropEndIdx++
	}
	if dropEndIdx >= len(compacted) {
		// 尾部全是工具结果：改成整段丢弃，保留段退化为「只有提示」。
		// 这比留下孤儿 tool_result 安全（模型会看到一条明确的中断提示）。
		dropEndIdx = len(compacted)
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

// HasEnoughMessagesToCompact 报告历史是否够压缩：≥2 轮且至少一条 assistant。
//
// 旧实现用 len(history) <= 4 粗判，会把「只有一条用户消息 + 一条思考型
// assistant」误判成可压缩，也会把「多条工具结果但只有一轮」误判成可压缩。
func HasEnoughMessagesToCompact(history []types.ModelMessage) bool {
	_, body := splitContextPrefix(history)
	groups := groupByRound(body)
	return len(groups) >= 2 && hasAssistant(groups)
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
	instructions string,
) ([]types.ModelMessage, *types.CompactBoundary, error) {
	if summarizer == nil {
		return history, nil, fmt.Errorf("no summarizer configured")
	}
	keepGroups := 1
	if opts.KeepRecentGroups > 0 || opts.KeepRecentGroupsSet {
		keepGroups = opts.KeepRecentGroups
	}

	prefix, body := splitContextPrefix(history)
	// 旧摘要不是系统提示词：它是「更早对话的压缩结果」，必须参与本次总结，
	// 否则二次压缩会产出两条并列的摘要（旧摘要当前缀留下 + 新摘要），
	// 模型会读到两份互相独立的历史叙述。
	//
	// 也不能直接丢掉：那样最早那段历史就永久消失了。
	var priorSummaries []types.ModelMessage
	priorSummaries, prefix = extractCompactSummaries(prefix)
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

	preservedMsgs := make([]types.ModelMessage, 0, len(preserved))
	for _, g := range preserved {
		preservedMsgs = append(preservedMsgs, g...)
	}

	// 摘要请求的输出上限用 outputReserve（同一口径）：摘要本身也是
	// input + output 共享窗口的一部分，不能沿用主请求的 max_tokens。
	if opts.OutputReserveTokens > 0 {
		ctx = types.WithMaxOutputTokens(ctx, opts.OutputReserveTokens)
	}
	buildSummaryInput := func(groupsToSummarize [][]types.ModelMessage, truncated bool) []types.ModelMessage {
		out := append([]types.ModelMessage(nil), prefix...)
		if truncated {
			out = append(out, types.ModelMessage{
				Role:    types.RoleUser,
				Content: types.NewTextContent(CompactPromptTooLongRetryMarker),
			})
		}
		for _, g := range groupsToSummarize {
			out = append(out, g...)
		}
		// 旧摘要放在待总结内容的最后：它描述的是「这段历史之前发生了什么」，
		// 位置靠后能让摘要模型把它当作背景而不是最新进展。
		out = append(out, priorSummaries...)
		return out
	}
	toSummarize := buildSummaryInput(summarized, false)
	rawSummary, err := summarizer.Summarize(ctx, toSummarize, instructions)
	// prompt-too-long 重试：摘要请求本身也可能超窗（1M 上下文 + 128K 输出）。
	// 丢最旧的一组、加 marker，最多 3 次；丢到只剩 2 组仍失败就放弃。
	for attempt := 1; err != nil && isCompactPromptTooLong(err) && attempt < 3 && len(summarized) > 2; attempt++ {
		summarized = summarized[1:]
		toSummarize = buildSummaryInput(summarized, true)
		rawSummary, err = summarizer.Summarize(ctx, toSummarize, instructions)
	}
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
	// 边界靠 ID 定位（投影重建、加载自愈、编辑/分支失效都读它）。
	// 调用方传进来的历史若缺 ID，这里必须直接失败而不是写出一条
	// 无法定位的边界：那种边界会让投影丢掉整段保留段，或被下次加载
	// 判为失效而静默作废压缩——两种结果都只能靠猜。
	if err := validateBoundaryAnchors(boundary); err != nil {
		return history, nil, err
	}

	projected := make([]types.ModelMessage, 0, len(preservedMsgs)+len(prefix)+1)
	projected = append(projected, prefix...)
	// 摘要消息正文结构：header + 摘要 +
	// 保留段提醒 + 自动/超窗压缩的「直接继续」指令。手动压缩不要求模型继续，
	// 因此 suppressFollowup 只在 auto/reactive 打开。
	summaryText := BuildCompactSummaryMessage(summary, CompactSummaryOptions{
		PreservedMessagesKept: len(preservedMsgs) > 0,
		SuppressFollowup:      trigger != "manual",
	})
	projected = append(projected, types.NewCompactSummaryMessageRaw(summaryText))
	projected = append(projected, preservedMsgs...)
	boundary.PostTokens = EstimateTokens(projected)
	return projected, boundary, nil
}

// validateBoundaryAnchors 校验压缩边界的 ID 锚点是否可用于投影重建。
//
// 覆盖区间两端必须是真实消息 ID；缺任何一个都说明调用方传进来的历史
// 没有补齐 ID（见 agent/service 的提交路径与 types.EnsureMessageIDs 的注释），
// 此时宁可让压缩失败并回退到本地裁剪，也不能写出一条无法定位的边界。
//
// 保留段起点为空是合法的：keep=0（reactive 二次压缩、手动 /compact）
// 会把全部正文总结掉，投影只剩摘要。但「有保留段却没 ID」不合法。
func validateBoundaryAnchors(b *types.CompactBoundary) error {
	if b == nil {
		return nil
	}
	if b.CoverFromID == "" || b.CoverToID == "" {
		return fmt.Errorf("compaction boundary missing cover anchors; history has no message IDs")
	}
	return nil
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

// extractCompactSummaries 把 system 前缀里的压缩摘要摘出来。
//
// 返回（被摘出的摘要, 剩余的真正系统提示词）。摘要按原顺序返回，
// 调用方把它接在待总结内容之后，让新摘要吸收旧摘要。
//
// 为什么必须区分：摘要与系统提示词同为 system 角色（Anthropic 只接受
// 顶层 system），但语义完全相反——提示词是恒定的指令，摘要是可被
// 再次总结的历史。混在一起会导致二次压缩产出两条并列摘要。
func extractCompactSummaries(prefix []types.ModelMessage) ([]types.ModelMessage, []types.ModelMessage) {
	if len(prefix) == 0 {
		return nil, prefix
	}
	var summaries, rest []types.ModelMessage
	for _, m := range prefix {
		if m.CompactSummary {
			summaries = append(summaries, m)
			continue
		}
		rest = append(rest, m)
	}
	return summaries, rest
}

// groupByRound 按「assistant 消息开始一个新轮次」分组。
//
// 对齐原版 ZCode 的 groupByAssistantStartedRounds（compact/rounds.ts）：
// 一组 = 一条 assistant 回复 + 它产生的全部工具结果 + 之后用户说的话，
// 直到下一条 assistant。
//
// 为什么不能按 user 起始：TurnLoop 每轮都会往历史末尾追加 synthetic 公告
// （日期/项目指令/技能/召回/后台通知，见 loop.sessionContextState.announcements），
// 那些公告的 Role 也是 user。按 user 分组时公告会独占最后一组，
// 「保留最近 1 组」保住的就是公告，当前用户提问反而被摘要吃掉——
// 模型于是看不到用户刚刚说的话。
//
// 按 assistant 起始还有一个好处：组的边界天然落在 assistant 上，
// 不会把「assistant 的 tool_calls」与「它的 tool 结果」切开（铁律 2）。
func groupByRound(messages []types.ModelMessage) [][]types.ModelMessage {
	var groups [][]types.ModelMessage
	var current []types.ModelMessage
	for _, m := range messages {
		if m.Role == types.RoleAssistant && len(current) > 0 {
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

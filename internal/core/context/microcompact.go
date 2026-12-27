package context

import (
	"strings"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件对齐原版 ZCode 的 microcompact（compact/microcompact.ts）：
// 「把早已被消费过的工具输出换成一句占位文本」，在不破坏 ToolCall/ToolResult
// 闭合拓扑的前提下腾出上下文。
//
// 与原版一致的几条规则（每条都有明确的失败教训）：
//   - 只清**工具批次组**，且整组保留最近 N 组。按「工具结果条数」保留会把
//     同一批并行调用拆开（读一半留一半），模型会以为自己没读过。
//   - 只清白名单里的工具。清掉一条关键的错误输出或检索结果会让模型
//     反复重试同一个失败调用。
//   - 错误结果默认保留：错误文本通常很短，但它是「别再这样做」的唯一证据。
//   - 带媒体的结果（图片/视频/文件）一律跳过：占位文本会把视觉内容整个抹掉，
//     而模型后续还要用它。
//   - 省不到 minTokenSavings 就整体回滚：为了 20 个 token 改一排消息不值得。
//   - 默认关闭（enabled 显式打开才生效）：原版同样是 opt-in，
//     因为它是有损操作，且需要独立阈值判断。

// Microcompact 相关常量（与原版同名同值）。
const (
	// DefaultMicrocompactKeepRecentGroups 是保留的最近工具批次组数。
	// 原版 DEFAULT_MICROCOMPACT_KEEP_RECENT_TOOL_RESULTS = 5。
	DefaultMicrocompactKeepRecentGroups = 5
	// DefaultMicrocompactMinTokenSavings 是最小收益（原版同名常量 256）。
	DefaultMicrocompactMinTokenSavings = 256
	// MicrocompactThresholdRatio / Buffer 用来从自动压缩阈值推导微压缩阈值。
	// 原版：min(autoThreshold*0.9, autoThreshold-2000)。
	MicrocompactThresholdRatio  = 0.9
	MicrocompactThresholdBuffer = 2000
)

// DefaultMicrocompactToolNames 是可被清理的工具白名单。
//
// 可清理工具白名单：Read/Bash/Grep/Glob/WebFetch/WebSearch/Edit/Write/ApplyPatch。
// CoFellow 的工具名是全小写，且没有 ApplyPatch（用 edit 代替）。
// 早期版本刻意不收 edit/write，理由是「输出体量小、清掉收益低」；
// 保留它们是为了覆盖「大段 diff 回执」的场景。
var DefaultMicrocompactToolNames = []string{
	"read",
	"bash",
	"grep",
	"glob",
	"web_fetch",
	"WebSearch",
	"edit",
	"write",
	"diff",
}

// MicrocompactOptions 是微压缩的完整策略。
type MicrocompactOptions struct {
	// Enabled 是总开关。默认关闭：有损操作必须显式开启（原版一致）。
	Enabled bool
	// ThresholdTokens 是触发阈值；0 表示用 DefaultMicrocompactThreshold(MaxTokens) 推导。
	ThresholdTokens int
	// KeepRecentGroups 是保留的最近工具批次组数；0 用默认值 5。
	KeepRecentGroups int
	// MinTokenSavings 是最小收益；0 用默认值 256。
	MinTokenSavings int
	// ToolNames 是白名单；空表示用 DefaultMicrocompactToolNames。
	ToolNames []string
	// ClearErrorResults 为 true 时连失败结果一起清（原版默认 false）。
	ClearErrorResults bool
	// IdleThresholdMinutes 是空闲触发阈值：最后一条 assistant 距今超过它时，
	// 即使未到 token 阈值也执行一次微压缩（60 分钟）。
	IdleThresholdMinutes int
	// LastAssistantCompletedAtMs 是最后一条 assistant 的完成时刻（毫秒）。
	LastAssistantCompletedAtMs int64
	// NowMs 是当前时刻（毫秒）；0 表示 time.Now()，测试可注入。
	NowMs int64
}

// DefaultMicrocompactThreshold 从自动压缩阈值推导微压缩阈值。
//
// 为什么乘 0.9 再减 2000 取小：微压缩要比全量压缩更早触发（它更便宜、更无损），
// 但也不能在窗口很小时过早动手。原版 buildDefaultMicrocompactThreshold
// 就是 Math.min(ratio, buffer) 再取 max(0)。
func DefaultMicrocompactThreshold(autoThreshold int) int {
	if autoThreshold <= 0 {
		return 0
	}
	ratio := autoThreshold * 9 / 10
	buffer := autoThreshold - MicrocompactThresholdBuffer
	// 0.9 与 -2000 都可能把阈值压到 0 以下（极小窗口），此时不触发。
	threshold := ratio
	if buffer < threshold {
		threshold = buffer
	}
	if threshold < 0 {
		return 0
	}
	return threshold
}

// Microcompact 按工具批次组清理过期工具输出。
//
// 返回（新历史, 是否修改）。未修改时返回入参本身（不做无谓拷贝）。
// 严格保留 ToolCallID / ToolCalls / 消息顺序：只替换 RoleTool 的正文。
func Microcompact(messages []types.ModelMessage, opts MicrocompactOptions) ([]types.ModelMessage, bool) {
	if len(messages) == 0 {
		return messages, false
	}
	threshold := opts.ThresholdTokens
	if threshold <= 0 {
		return messages, false
	}
	preTokens := EstimateTokens(messages)
	triggered := preTokens >= threshold
	// 空闲触发：会话放置超过阈值后，即使 token 未到阈值也清一次旧工具输出。
	// 空闲触发阈值 60 分钟。
	if !triggered && opts.IdleThresholdMinutes > 0 && opts.LastAssistantCompletedAtMs > 0 {
		now := opts.NowMs
		if now <= 0 {
			now = time.Now().UnixMilli()
		}
		if now-opts.LastAssistantCompletedAtMs >= int64(opts.IdleThresholdMinutes)*60*1000 {
			triggered = true
		}
	}
	if !triggered {
		return messages, false
	}

	toolNames := opts.ToolNames
	if len(toolNames) == 0 {
		toolNames = DefaultMicrocompactToolNames
	}
	allowed := make(map[string]bool, len(toolNames))
	for _, name := range toolNames {
		allowed[name] = true
	}

	groups := collectToolResultGroups(messages, allowed, opts.ClearErrorResults)
	if len(groups) == 0 {
		return messages, false
	}

	keep := opts.KeepRecentGroups
	if keep <= 0 {
		keep = DefaultMicrocompactKeepRecentGroups
	}
	// 至少保留 1 组：全清等于「把刚刚做的事全部忘掉」，那应该是压缩而不是微压缩。
	if keep < 1 {
		keep = 1
	}
	if len(groups) <= keep {
		return messages, false
	}

	next := make([]types.ModelMessage, len(messages))
	copy(next, messages)
	for _, group := range groups[:len(groups)-keep] {
		for _, idx := range group {
			next[idx].Content = types.NewTextContent(ClearedToolResultMarker)
			// Artifacts 是工具产物的展示侧通道，不参与模型请求；
			// 清正文不动它，UI 的产物卡仍然可见。
		}
	}

	minSavings := opts.MinTokenSavings
	if minSavings <= 0 {
		minSavings = DefaultMicrocompactMinTokenSavings
	}
	if preTokens-EstimateTokens(next) < minSavings {
		// 收益不够就整体放弃：改一排消息只省几十个 token 不值得。
		return messages, false
	}
	return next, true
}

// collectToolResultGroups 收集「可清理的工具结果」下标，按 assistant 批次组分组。
//
// 分组依据是 assistant 消息：一条 assistant 的多个 toolCalls 产生的结果属于同一组。
// 只有整组都可清理时才返回，避免把一批并行调用拆开。
func collectToolResultGroups(messages []types.ModelMessage, allowed map[string]bool, clearErrors bool) [][]int {
	// callID -> 工具名（从 assistant 的 toolCalls 反查；Tool 消息本身不存名字）。
	callNames := make(map[string]string)
	var groups [][]int
	var current []int
	// tainted 表示当前组里出现过一个「不可清理」的结果。
	// 整组要么一起清、要么一起留：只清一半会让模型以为
	// 被清掉的那条调用没执行过，于是重跑一遍。
	tainted := false

	flush := func() {
		if len(current) > 0 && !tainted {
			groups = append(groups, current)
		}
		current = nil
		tainted = false
	}

	for i, m := range messages {
		switch m.Role {
		case types.RoleAssistant:
			flush()
			for _, tc := range m.ToolCalls {
				callNames[tc.ID] = tc.Name
			}
		case types.RoleTool:
			name := callNames[m.ToolCallID]
			if name == "" || !allowed[name] {
				tainted = true
				continue
			}
			if m.Content.HasBlocks() {
				// 带媒体块（图片/视频/文件）：占位文本会抹掉视觉内容。
				tainted = true
				continue
			}
			if isClearedMarker(m.Content.PlainText()) {
				// 已经是占位文本：仍计入所属组，但收益计算会自然为 0。
				// 不能因此中断分组——否则「一半已清、一半未清」的批次
				// 会被当成两组，未清的那半可能被错误保留或清理。
				current = append(current, i)
				continue
			}
			if !clearErrors && looksLikeToolError(m) {
				tainted = true
				continue
			}
			current = append(current, i)
		}
	}
	flush()
	return groups
}

// isClearedMarker 判断正文是否已经是占位文本。
func isClearedMarker(text string) bool {
	return strings.TrimSpace(text) == ClearedToolResultMarker
}

// looksLikeToolError 判断工具结果是否是一次失败。
//
// 为什么不能只看前缀：CoFellow 的工具失败结果由调度器写成
//
//	Error: <原因>  或  <原因> [interrupted by user]
//
// 这类文本没有统一结构，只能按常见失败特征判断。误判方向要保守：
// 只把「明显像错误」的结果当成错误保留，宁可少清一条，也不要清掉
// 关键失败证据（原版同样默认保留错误结果）。
func looksLikeToolError(m types.ModelMessage) bool {
	text := strings.TrimSpace(m.Content.PlainText())
	if text == "" {
		return false
	}
	lower := strings.ToLower(text)
	for _, prefix := range []string{"error", "failed", "fatal", "panic:", "exception"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return strings.Contains(lower, "interrupted by user")
}

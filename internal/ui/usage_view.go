package ui

import (
	"fmt"

	corecontext "zcode-go/internal/core/context"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
)

// estimateContextTokens 用统一的字符启发式估算历史占用；只在切换会话时调用，
// 不使用 API 返回的 usage（那需要一次真实请求）。
func estimateContextTokens(history []types.ModelMessage) int {
	return corecontext.EstimateTokens(history)
}

// estimatedBreakdown 在没有真实请求数据时，把历史全部归入「消息」。
func estimatedBreakdown(history []types.ModelMessage) loop.ContextBreakdown {
	n := estimateContextTokens(history)
	return loop.ContextBreakdown{Messages: n, Total: n}
}

// formatTokens 把 token 数格式化成紧凑的中文展示。
func formatTokens(n int) string {
	if n <= 0 {
		return "0"
	}
	if n >= 10000 {
		return fmt.Sprintf("%.1f万", float64(n)/10000)
	}
	return fmt.Sprintf("%d", n)
}

// contextUsage 返回上下文占用与窗口。窗口未知时回落到配置默认预算。
func (app *ChatApp) contextUsage() (used, window int, pct float64) {
	used = app.LastBreakdown.Total
	if used <= 0 {
		used = app.LastPromptTokens
	}
	if used < 0 {
		used = 0
	}
	window = app.CurrentContextWindow
	if window <= 0 {
		window = 64000
	}
	pct = float64(used) / float64(window) * 100
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return used, window, pct
}

// cachedRatio 返回最近一轮的缓存命中率；没有缓存用量时返回 -1。
func (app *ChatApp) cachedRatio() float64 {
	prompt := app.LastPromptTokens
	cached := app.LastCachedTokens
	if prompt <= 0 || cached <= 0 {
		return -1
	}
	ratio := float64(cached) / float64(prompt) * 100
	if ratio > 100 {
		ratio = 100
	}
	return ratio
}

// sessionUsageTotals 汇总所有会话的 token 用量，供设置页“使用统计”展示。
func (app *ChatApp) sessionUsageTotals() (prompt, completion, total int) {
	if app.SessionStore == nil {
		return 0, 0, 0
	}
	list, err := app.SessionStore.ListSessions()
	if err != nil {
		return 0, 0, 0
	}
	for _, meta := range list {
		sess, err := app.SessionStore.LoadSession(meta.ID)
		if err != nil || sess.Usage == nil {
			continue
		}
		prompt += sess.Usage.PromptTokens
		completion += sess.Usage.CompletionTokens
		total += sess.Usage.TotalTokens
	}
	return prompt, completion, total
}

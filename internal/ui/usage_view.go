package ui

import (
	"fmt"
	"time"

	corecontext "zcode-go/internal/core/context"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
	"zcode-go/internal/usage"
)

// usageStatsState 是「设置 → 使用统计」的数据状态。
//
// 修复：设置页每次渲染都会重建界面，旧实现在渲染函数里直接 ListSessions +
// 逐会话 LoadSession（渲染路径上两次全量读盘），会话一多设置页就掉帧。
// 现在渲染只读 Snapshot，扫描在后台协程里做，结果经 Dispatcher 回写；
// 失效条件见 invalidateUsageStats。
type usageStatsState struct {
	Loaded   bool        // 快照是否已就绪
	Range    usage.Range // 当前范围（7d / 30d / all）
	Snapshot usage.Snapshot
	Scanning bool   // 后台扫描进行中
	ScanErr  string // 扫描失败原因
}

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

// breakdownForSession 返回打开某个会话时应展示的上下文分类。
//
// 取值的唯一优先级：会话里落盘的真实请求拆分 > 字符估算兜底。
// 落盘值来自 computeContextBreakdown（含系统提示词 / 工具 / 技能 / 消息四类），
// 只有旧会话或从未完成过真实请求的会话才退化成「全部归入消息」。
func breakdownForSession(sess *session.Session) loop.ContextBreakdown {
	if sess == nil {
		return loop.ContextBreakdown{}
	}
	if sess.LastBreakdown != nil && !sess.LastBreakdown.IsZero() {
		return *sess.LastBreakdown
	}
	return estimatedBreakdown(sess.Messages)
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
	// 优先使用内核统一计算的本轮 Metrics（整轮多步总 Cached / 总 Input）
	if app.LastMetrics != nil && app.LastMetrics.InputTokens > 0 && app.LastMetrics.CachedTokens > 0 {
		return app.LastMetrics.CacheRate * 100
	}
	// 统一统计维度：整轮总 cached 比整轮总 input；无整轮总输入时（如单步测试用例），回退使用 LastPromptTokens
	denom := app.LastTotalInputTokens
	if denom <= 0 {
		denom = app.LastPromptTokens
	}
	cached := app.LastCachedTokens
	if denom <= 0 || cached <= 0 {
		return -1
	}
	ratio := float64(cached) / float64(denom) * 100
	if ratio > 100 {
		ratio = 100
	}
	return ratio
}

// invalidateUsageStats 丢弃快照，让下次进入统计页重扫。
// 失效点：轮次结束、删除会话、切换范围、点刷新。
func (app *ChatApp) invalidateUsageStats() {
	app.SettingsDraft.UsageStats.Loaded = false
}

// ensureUsageStats 保证快照就绪；未就绪时发起一次后台扫描。
// 渲染路径只读 st，不读盘：扫描结果在扫描协程里组装好，经 Dispatcher 回写。
func (app *ChatApp) ensureUsageStats(st *usageStatsState) {
	if st.Loaded || st.Scanning {
		return
	}
	app.startUsageScan(st)
}

// startUsageScan 后台扫描全部会话并聚合快照。
//
// 为什么放后台：会话多时读盘 + JSON 反序列化可能几十毫秒以上，
// 放在渲染帧里会直接表现为掉帧。扫描期间保留上一份快照，不清空界面。
func (app *ChatApp) startUsageScan(st *usageStatsState) {
	if app.SessionStore == nil {
		st.Snapshot = usage.Snapshot{Range: st.Range}
		st.ScanErr = ""
		st.Loaded = true
		return
	}

	rangeAtStart := st.Range
	if rangeAtStart == "" {
		rangeAtStart = usage.Range7d
		st.Range = rangeAtStart
	}
	store := app.SessionStore
	st.Scanning = true
	st.ScanErr = ""

	go func() {
		inputs, err := loadUsageInputs(store)
		snapshot := usage.Snapshot{}
		if err == nil {
			snapshot = usage.Aggregate(inputs, usage.Options{
				Range:    rangeAtStart,
				TimeZone: time.Local,
				Now:      time.Now(),
			})
		}

		apply := func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			// 扫描期间用户可能又切了范围：结果与当前范围不一致就丢弃，
			// 由下一帧按新范围重新发起（避免把旧范围的快照当新范围用）。
			if st.Range != rangeAtStart {
				st.Scanning = false
				return
			}
			st.Scanning = false
			if err != nil {
				st.ScanErr = err.Error()
				return // 失败不置 Loaded，下次进入重试
			}
			st.Snapshot = snapshot
			st.ScanErr = ""
			st.Loaded = true
		}
		if app.Dispatcher != nil {
			app.Dispatcher(apply)
		} else {
			apply()
		}
	}()
}

// loadUsageInputs 一次性读出全部会话的轮次明细。
// 单个会话读取失败时跳过，不让整页统计失败。
func loadUsageInputs(store session.Store) ([]usage.SessionInput, error) {
	list, err := store.ListSessions()
	if err != nil {
		return nil, err
	}
	inputs := make([]usage.SessionInput, 0, len(list))
	for _, meta := range list {
		sess, err := store.LoadSession(meta.ID)
		if err != nil {
			continue
		}
		inputs = append(inputs, usage.SessionInput{ID: sess.ID, Turn: sess.TurnUsages})
	}
	return inputs, nil
}

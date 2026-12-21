package ui

import (
	"fmt"
	"sync"
	"time"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/usage"
	"liyp.cc/cofellow/locales"
)

// usageStatsState 是「设置 → 使用统计」的数据状态。
//
// 修复：设置页每次渲染都会重建界面，旧实现在渲染函数里直接 ListSessions +
// 逐会话 LoadSession（渲染路径上两次全量读盘），会话一多设置页就掉帧。
// 现在渲染只读 Snapshot，扫描在后台协程里做，结果经 Dispatcher 回写；
// 失效条件见 invalidateUsageStats。
//
// 并发约定：本结构被三处访问——渲染路径（UI 线程）、扫描协程、轮次收尾回调，
// 三者不保证同一线程（Dispatcher 为 nil 时扫描协程会直接改状态，测试与
// 无窗口模式即如此）。因此状态自带一把锁，**所有字段读写都必须经方法**，
// 不要绕过它直接摸字段：数据竞争检测会因此报错（go test -race）。
type usageStatsState struct {
	mu       sync.Mutex
	loaded   bool        // 快照是否已就绪
	rang     usage.Range // 当前范围（7d / 30d / all）
	snapshot usage.Snapshot
	scanning bool   // 后台扫描进行中
	scanErr  string // 扫描失败原因
}

// usageStatsView 是渲染路径使用的一次性快照，避免渲染期间被扫描协程改动。
type usageStatsView struct {
	Loaded   bool
	Range    usage.Range
	Snapshot usage.Snapshot
	Scanning bool
	ScanErr  string
}

// view 取一致性快照（渲染路径只调它，不直接读字段）。
func (s *usageStatsState) view() usageStatsView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return usageStatsView{
		Loaded:   s.loaded,
		Range:    s.rang,
		Snapshot: s.snapshot,
		Scanning: s.scanning,
		ScanErr:  s.scanErr,
	}
}

// setRangeIfEmpty 在范围为未设置时补默认值，返回最终生效的范围。
func (s *usageStatsState) setRangeIfEmpty(def usage.Range) usage.Range {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rang == "" {
		s.rang = def
	}
	return s.rang
}

// setRange 切换范围（用户点 tab）。
func (s *usageStatsState) setRange(r usage.Range) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rang = r
}

// beginScan 标记扫描开始，返回本次扫描使用的范围与是否真的接管了扫描。
//
// 返回 false 表示已有扫描在跑（或已加载），调用方不应重复起协程。
func (s *usageStatsState) beginScan(def usage.Range) (usage.Range, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rang == "" {
		s.rang = def
	}
	if s.scanning {
		return s.rang, false
	}
	s.scanning = true
	s.scanErr = ""
	return s.rang, true
}

// finishScan 回写扫描结果。
//
// rangeAtStart 是发起扫描时的范围；若用户期间切了范围则丢弃结果，
// 由下一帧按新范围重扫——避免把旧范围的快照当成新范围的。
func (s *usageStatsState) finishScan(rangeAtStart usage.Range, snapshot usage.Snapshot, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rang != rangeAtStart {
		s.scanning = false
		return
	}
	s.scanning = false
	if err != nil {
		s.scanErr = err.Error()
		return // 失败不置 loaded，下次进入重试
	}
	s.snapshot = snapshot
	s.scanErr = ""
	s.loaded = true
}

// markLoaded 直接置为已加载（无 SessionStore 时的空快照路径）。
func (s *usageStatsState) markLoaded(r usage.Range) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot = usage.Snapshot{Range: r}
	s.scanErr = ""
	s.loaded = true
}

// invalidate 丢弃快照，让下次进入统计页重扫。
func (s *usageStatsState) invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded = false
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
		// 落盘数据可能来自旧版本（分类估算大于真实 Total）。读取时再归一，
		// 让历史会话也能恢复一致口径，不需要迁移整张表。
		return sess.LastBreakdown.Normalize()
	}
	return estimatedBreakdown(sess.Messages)
}

// formatTokens 把 token 数格式化成紧凑的中文展示。
//
// 万级用「万」、亿级用「亿」：累计用量会到十亿量级，继续用「万」会得到
// 「112475.3万」这种既长又难读的数字。阈值取 9995 万而不是 1 亿，
// 是因为四舍五入到 0.1 万时 9995 万会进位成「10000.0 万」，提前切到亿。
func formatTokens(n int) string {
	if n <= 0 {
		return "0"
	}
	if n >= 99_950_000 {
		return locales.UsageViewHundredMillion(fmt.Sprintf("%.1f", float64(n)/100_000_000))
	}
	if n >= 10_000 {
		return locales.UsageViewTenThousand(fmt.Sprintf("%.1f", float64(n)/10_000))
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
//
// 双口径：轮次运行中按单步刷新（LastStep*，随 model.step 事件更新）；
// 整轮收尾后按整轮平均（LastMetrics 或 LastTotalInputTokens+LastCachedTokens）。
// 判定依据：LastStepInputTokens 只在 step 事件里写入，收尾时被清零——
// 非零即「运行中刚收到过 step」，单步口径优先。
func (app *ChatApp) cachedRatio() float64 {
	// 运行中：单步口径（该步 cached / 该步 input）。
	if app.LastStepInputTokens > 0 {
		if app.LastStepCachedTokens <= 0 {
			return -1
		}
		ratio := float64(app.LastStepCachedTokens) / float64(app.LastStepInputTokens) * 100
		if ratio > 100 {
			ratio = 100
		}
		return ratio
	}
	// 优先使用内核统一计算的本轮 Metrics（整轮多步总 Cached / 总 Input）
	if app.LastMetrics != nil && app.LastMetrics.InputTokens > 0 && app.LastMetrics.CachedTokens > 0 {
		return app.LastMetrics.CacheRate * 100
	}
	// 统一统计维度：整轮总 cached 比整轮总输入；无整轮总输入时（如单步测试用例），回退使用 LastPromptTokens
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

// contextBreakdownDenom 返回分类占比的分母。
//
// 分类是估算值，真实总量是供应商 prompt tokens；旧会话可能缺 Total 或
// 分类超量。UI 必须用真实总量归一，而不是用分类和自己当分母——后者会把
// 「消息估算过大」直接显示成接近 100%，与顶部 used/window 自相矛盾。
func (app *ChatApp) contextBreakdownDenom() int {
	return contextBreakdownDenomOf(app.LastBreakdown)
}

// contextBreakdownDenomOf 是 contextBreakdownDenom 的纯函数形态。
//
// 渲染路径用「本帧归一后的局部 breakdown」算分母，不读也不写应用状态：
// View 里读 app.LastBreakdown 会与后台收尾协程的写入并发（-race 实测），
// 写回更是把展示口径污染成下一次请求的事实来源。
func contextBreakdownDenomOf(b loop.ContextBreakdown) int {
	if b.Total > 0 {
		return b.Total
	}
	if n := b.Sum(); n > 0 {
		return n
	}
	return 0
}

// invalidateUsageStats 丢弃快照，让下次进入统计页重扫。
// 失效点：轮次结束、删除会话、切换范围、点刷新。
func (app *ChatApp) invalidateUsageStats() {
	app.SettingsDraft.UsageStats.invalidate()
}

// ensureUsageStats 保证快照就绪；未就绪时发起一次后台扫描。
// 渲染路径只读快照，不读盘：扫描结果在扫描协程里组装好，经 Dispatcher 回写。
func (app *ChatApp) ensureUsageStats(st *usageStatsState) {
	if v := st.view(); v.Loaded || v.Scanning {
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
		rangeAtStart := st.setRangeIfEmpty(usage.Range7d)
		st.markLoaded(rangeAtStart)
		return
	}

	store := app.SessionStore
	rangeAtStart, started := st.beginScan(usage.Range7d)
	if !started {
		return
	}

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

		// 状态回写自带锁（finishScan），不依赖 Dispatcher 的线程语义：
		// Dispatcher 为 nil 时它会直接在本协程执行，而渲染路径同时在读。
		apply := func() {
			st.finishScan(rangeAtStart, snapshot, err)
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

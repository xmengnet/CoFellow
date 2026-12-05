// Package usage 把逐轮用量明细聚合为设置页「使用统计」需要的快照。
//
// 设计约束：
//   - 纯函数、无 IO：调用方负责把会话读出来，这里只做计算，便于用固定时区与
//     固定「现在」写确定性测试；
//   - 不导入 internal/ui 或 internal/session 的写路径，只依赖 core/types；
//   - 归日一律按「本地自然日」：同一份数据在不同时区会落在不同日期桶。
package usage

import (
	"sort"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// Range 统计范围。
type Range string

const (
	// Range7d 含今天在内的最近 7 个自然日。
	Range7d Range = "7d"
	// Range30d 最近 30 个自然日。
	Range30d Range = "30d"
	// RangeAll 全部记录（摘要指标用，热力图仍只画最近 52 周）。
	RangeAll Range = "all"
)

// DateLayout 归日键格式（本地日期）。
const DateLayout = "2006-01-02"

// Option 聚合参数。
type Options struct {
	Range    Range
	TimeZone *time.Location
	Now      time.Time
}

func (o Options) normalize() Options {
	if o.Range == "" {
		o.Range = Range7d
	}
	if o.TimeZone == nil {
		o.TimeZone = time.Local
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	return o
}

// rangeDays 返回范围的自然日数；RangeAll 返回 -1 表示不限制。
func (o Options) rangeDays() int {
	switch o.Range {
	case Range7d:
		return 7
	case Range30d:
		return 30
	default:
		return -1
	}
}

// turn 是聚合的中间形态：一轮记录加上它所属的会话。
type turn struct {
	sessionID string
	rec       types.TurnUsageRecord
	day       string
}

// Snapshot 是页面所需的全部派生数据。
type Snapshot struct {
	Range           Range        `json:"range"`
	TimeZone        string       `json:"timeZone"`
	GeneratedAt     time.Time    `json:"generatedAt"`
	Summary         Summary      `json:"summary"`
	Heatmap         Heatmap      `json:"heatmap"`
	DailyModelUsage []DayModels  `json:"dailyModelUsage"`
	Models          []ModelUsage `json:"models"`
	Tools           []ToolUsage  `json:"tools"`
	// HasEstimated 表示参与聚合的记录里含估算值（供应商未返回 usage）。
	HasEstimated bool `json:"hasEstimated"`
	// HasData 表示 range 内是否存在任何轮次记录，用于区分空态。
	HasData bool `json:"hasData"`
}

// Summary 摘要条指标。
type Summary struct {
	TotalTokens   int     `json:"totalTokens"`
	InputTokens   int     `json:"inputTokens"`
	OutputTokens  int     `json:"outputTokens"`
	CacheHitRate  float64 `json:"cacheHitRate"` // 0..1；无实测输入 token 时为 0
	TotalSessions int     `json:"totalSessions"`
	TotalTurns    int     `json:"totalTurns"`
	ToolCallCount int     `json:"toolCallCount"`
	ToolErrorRate float64 `json:"toolErrorRate"` // 0..1
	ActiveDays    int     `json:"activeDays"`

	// === 缓存命中率的构成（用于在 UI 上把口径说清楚）===
	//
	// 口径与 OpenAI 官方建议、OpenCode/OpenUsage、Claude Code statusline
	// 的 hit_ratio 一致：
	//
	//	命中率 = 缓存读 / (缓存读 + 缓存写 + 未命中输入)
	//
	// 三条事实必须同时可展示，否则用户无法判断这个百分比能不能信：
	//   - 分母包含缓存写入：刚写进缓存不是命中，但它确实是这次请求的输入；
	//   - 只统计供应商真实返回用量的轮次，估算轮被排除（否则机械性拉低命中率）；
	//   - 没有任何实测轮次时命中率「未知」，不能显示成 0%。
	CacheReadTokens int `json:"cacheReadTokens"`
	// CacheWriteTokens 是写入缓存的输入，计入分母、不计入分子。
	CacheWriteTokens int `json:"cacheWriteTokens"`
	// CacheMeasuredTurns 是贡献命中率的实测轮次数。
	CacheMeasuredTurns int `json:"cacheMeasuredTurns"`
	// CacheExcludedTurns 是因缺少供应商 usage 被排除出命中率的轮次数。
	CacheExcludedTurns int `json:"cacheExcludedTurns"`
	// CacheHitRateKnown 表示命中率有真实数据支撑。
	// false 时 UI 必须显示「暂无数据」而不是 0%。
	CacheHitRateKnown bool `json:"cacheHitRateKnown"`

	// CurrentStreakDays 从「今天」往回连续有记录的天数；今天没有记录时为 0。
	CurrentStreakDays int         `json:"currentStreakDays"`
	LongestStreakDays int         `json:"longestStreakDays"`
	PeakDayTokens     int         `json:"peakDayTokens"`
	LongestSessionMs  int64       `json:"longestSessionMs"`
	AvgTurnDurationMs int64       `json:"avgTurnDurationMs"`
	FavoriteModel     *ModelUsage `json:"favoriteModel"`
}

// Heatmap 52 周 Token 活动网格。
type Heatmap struct {
	StartDate string        `json:"startDate"` // 首列周日日期
	EndDate   string        `json:"endDate"`   // 末列周六日期
	MaxTokens int           `json:"maxTokens"` // 单日峰值，用于分级
	Weeks     []HeatmapWeek `json:"weeks"`
}

// HeatmapWeek 一周 7 格；日期超出数据范围时补零格，不出现 nil。
type HeatmapWeek struct {
	WeekIndex int            `json:"weekIndex"`
	Days      [7]HeatmapCell `json:"days"`
}

// HeatmapCell 单日格子。
type HeatmapCell struct {
	Date      string `json:"date"`
	Level     int    `json:"level"` // 0..4
	Tokens    int    `json:"tokens"`
	Turns     int    `json:"turns"`
	ToolCalls int    `json:"toolCalls"`
	// Empty 表示该日期没有任何记录（level=0 但可能是真实的 0 token）。
	Empty bool `json:"empty"`
}

// DayModels 某一天按模型的 token 分布。
type DayModels struct {
	Date   string        `json:"date"`
	Models []ModelTokens `json:"models"`
	Total  int           `json:"total"`
}

// ModelTokens 单模型单日的 token。
type ModelTokens struct {
	ModelID string `json:"modelId"`
	Tokens  int    `json:"tokens"`
}

// ModelUsage 区间内单模型汇总。
type ModelUsage struct {
	ModelID  string `json:"modelId"`
	Tokens   int    `json:"tokens"`
	Input    int    `json:"input"`
	Output   int    `json:"output"`
	Requests int    `json:"requests"` // 步骤数
}

// Share 返回占区间总量的比例。
func (m ModelUsage) Share(total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(m.Tokens) / float64(total)
}

// ToolUsage 区间内单工具汇总。
type ToolUsage struct {
	Name        string `json:"name"`
	Calls       int    `json:"calls"`
	Errors      int    `json:"errors"`
	TotalTimeMs int64  `json:"totalTimeMs"`
}

// ErrorRate 返回失败率（0..1）。
func (t ToolUsage) ErrorRate() float64 {
	if t.Calls <= 0 {
		return 0
	}
	return float64(t.Errors) / float64(t.Calls)
}

// AvgDurationMs 返回平均耗时。
func (t ToolUsage) AvgDurationMs() int64 {
	if t.Calls <= 0 {
		return 0
	}
	return t.TotalTimeMs / int64(t.Calls)
}

// sessionInput 聚合输入：一个会话及其轮次。
type SessionInput struct {
	ID   string
	Turn []types.TurnUsageRecord
}

// Aggregate 计算快照。输入按会话组织，内部按 range 与本地自然日过滤/归桶。
func Aggregate(sessions []SessionInput, opts Options) Snapshot {
	opts = opts.normalize()
	loc := opts.TimeZone
	today := dayKey(opts.Now.In(loc))

	snapshot := Snapshot{
		Range:       opts.Range,
		TimeZone:    loc.String(),
		GeneratedAt: opts.Now,
	}

	// 1. 归一化输入：跳过零值时间与未来记录，计算本地日期键。
	all := make([]turn, 0, len(sessions))
	for _, s := range sessions {
		for _, rec := range s.Turn {
			if rec.StartedAt.IsZero() {
				continue
			}
			started := rec.StartedAt.In(loc)
			// 未来时间通常来自时钟回拨；归桶会画到「还没到的那天」，直接跳过。
			if started.After(opts.Now) {
				continue
			}
			all = append(all, turn{sessionID: s.ID, rec: rec, day: dayKey(started)})
		}
	}

	// 2. 按 range 过滤。RangeAll 保留全部。
	days := opts.rangeDays()
	// cutoffKey 是 range 的起始自然日键；days<=0（RangeAll）时为空，表示不设下界。
	cutoffKey := ""
	if days > 0 {
		cutoffKey = dayKey(opts.Now.In(loc).AddDate(0, 0, -(days - 1)))
	}
	inRange := all
	if days > 0 {
		inRange = all[:0]
		for _, t := range all {
			if t.day >= cutoffKey && t.day <= today {
				inRange = append(inRange, t)
			}
		}
	}

	snapshot.HasData = len(inRange) > 0

	// 3. 逐轮累计摘要与维度聚合。
	dayTokens := map[string]int{}
	dayTurns := map[string]int{}
	dayTools := map[string]int{}
	dayModelTokens := map[string]map[string]int{}
	modelUsage := map[string]*ModelUsage{}
	modelOrder := []string{}
	toolUsage := map[string]*ToolUsage{}
	toolOrder := []string{}
	sessionIDs := map[string]struct{}{}
	sessionSpan := map[string][2]time.Time{} // 会话首末轮次时刻
	totalDurationMs := int64(0)

	for _, t := range inRange {
		rec := t.rec
		snapshot.Summary.InputTokens += rec.InputTokens
		snapshot.Summary.OutputTokens += rec.OutputTokens
		snapshot.Summary.TotalTokens += rec.TotalTokens
		snapshot.Summary.TotalTurns++
		// ToolCalls 是轮次级计数；若记录只带明细数组（旧数据或部分调用方），
		// 回退按明细条数计，避免明细存在却统计为 0。
		toolCalls := rec.ToolCalls
		if toolCalls == 0 && len(rec.Tools) > 0 {
			toolCalls = len(rec.Tools)
		}
		snapshot.Summary.ToolCallCount += toolCalls
		totalDurationMs += rec.DurationMs
		snapshot.HasEstimated = snapshot.HasEstimated || rec.Estimated
		sessionIDs[t.sessionID] = struct{}{}

		dayTokens[t.day] += rec.TotalTokens
		dayTurns[t.day]++
		dayTools[t.day] += toolCalls

		// 会话跨度：用于「最长聊天时长」。
		if span, ok := sessionSpan[t.sessionID]; ok {
			if rec.StartedAt.Before(span[0]) {
				span[0] = rec.StartedAt
			}
			if rec.CompletedAt.After(span[1]) {
				span[1] = rec.CompletedAt
			}
			sessionSpan[t.sessionID] = span
		} else {
			sessionSpan[t.sessionID] = [2]time.Time{rec.StartedAt, rec.CompletedAt}
		}

		// 模型归属按步骤，不按轮次：流式中切模型时每步各归各的模型。
		for _, step := range rec.Steps {
			// 步骤时间可能为零值（旧记录或测试构造），回落到轮次日期。
			stepDay := t.day
			if !step.StartedAt.IsZero() {
				stepDay = dayKey(step.StartedAt.In(loc))
			}
			if days > 0 {
				if stepDay < cutoffKey || stepDay > today {
					continue
				}
			}

			if dayModelTokens[stepDay] == nil {
				dayModelTokens[stepDay] = map[string]int{}
			}
			modelID := step.ModelID
			dayModelTokens[stepDay][modelID] += step.TotalTokens

			mu, ok := modelUsage[modelID]
			if !ok {
				mu = &ModelUsage{ModelID: modelID}
				modelUsage[modelID] = mu
				modelOrder = append(modelOrder, modelID)
			}
			mu.Tokens += step.TotalTokens
			mu.Input += step.InputTokens
			mu.Output += step.OutputTokens
			mu.Requests++
		}

		for _, tool := range rec.Tools {
			tu, ok := toolUsage[tool.Name]
			if !ok {
				tu = &ToolUsage{Name: tool.Name}
				toolUsage[tool.Name] = tu
				toolOrder = append(toolOrder, tool.Name)
			}
			tu.Calls++
			if tool.Failed {
				tu.Errors++
			}
			tu.TotalTimeMs += tool.DurationMs
		}
	}

	snapshot.Summary.TotalSessions = len(sessionIDs)
	// 缓存命中率：口径见 Summary 的注释。
	//
	// 分母 = 缓存读 + 缓存写 + 未命中输入，实现上直接用 rec.InputTokens：
	//   - OpenAI 的 prompt_tokens 本身包含 cached_tokens；
	//   - Anthropic 的适配器已经把 input + cache_creation + cache_read 相加
	//     （internal/model/anthropic.go）。
	// 因此不需要再额外加 CacheWriteTokens——加了会重复计算，把命中率压低。
	//
	// 估算轮必须排除：它们没有 cache 字段，放进分母会把 84.5% 的真实命中率
	// 机械性拉成 77.3%（本机 7 个估算轮的历史故障）。估算轮仍计入 token 总量，
	// 由 HasEstimated 徽标提示。
	{
		measuredInput, measuredRead, measuredWrite, measuredTurns, excluded := 0, 0, 0, 0, 0
		for _, t := range inRange {
			if t.rec.Estimated {
				excluded++
				continue
			}
			measuredTurns++
			measuredInput += t.rec.InputTokens
			measuredRead += t.rec.CachedTokens
			measuredWrite += t.rec.CacheWriteTokens
		}
		snapshot.Summary.CacheReadTokens = measuredRead
		snapshot.Summary.CacheWriteTokens = measuredWrite
		snapshot.Summary.CacheMeasuredTurns = measuredTurns
		snapshot.Summary.CacheExcludedTurns = excluded
		if measuredInput > 0 {
			rate := float64(measuredRead) / float64(measuredInput)
			if rate > 1 {
				// 超过 100% 只可能是上游把 cached 算进了别的口径（或重复上报），
				// 夹住而不是原样显示，否则 UI 会出现「命中 137%」。
				rate = 1
			}
			snapshot.Summary.CacheHitRate = rate
			snapshot.Summary.CacheHitRateKnown = true
		}
	}
	if snapshot.Summary.ToolCallCount > 0 {
		toolErrors := 0
		for _, t := range inRange {
			toolErrors += t.rec.ToolErrors
		}
		snapshot.Summary.ToolErrorRate = float64(toolErrors) / float64(snapshot.Summary.ToolCallCount)
	}
	if n := snapshot.Summary.TotalTurns; n > 0 {
		snapshot.Summary.AvgTurnDurationMs = totalDurationMs / int64(n)
	}
	for _, span := range sessionSpan {
		if d := span[1].Sub(span[0]).Milliseconds(); d > snapshot.Summary.LongestSessionMs {
			snapshot.Summary.LongestSessionMs = d
		}
	}

	snapshot.Summary.ActiveDays = len(dayTokens)
	for _, tokens := range dayTokens {
		if tokens > snapshot.Summary.PeakDayTokens {
			snapshot.Summary.PeakDayTokens = tokens
		}
	}

	// 4. 连续天数：以「今天」为锚，往回数连续有记录的天数；最长段扫全部活跃日。
	snapshot.Summary.CurrentStreakDays = currentStreak(dayTokens, loc, opts.Now)
	snapshot.Summary.LongestStreakDays = longestStreak(dayTokens)

	// 5. 模型汇总排序：token 降序，同量按 ID 稳定排序。
	models := make([]ModelUsage, 0, len(modelOrder))
	for _, id := range modelOrder {
		models = append(models, *modelUsage[id])
	}
	sort.SliceStable(models, func(i, j int) bool {
		if models[i].Tokens != models[j].Tokens {
			return models[i].Tokens > models[j].Tokens
		}
		return models[i].ModelID < models[j].ModelID
	})
	snapshot.Models = models
	if len(models) > 0 && models[0].Tokens > 0 {
		top := models[0]
		snapshot.Summary.FavoriteModel = &top
	}

	// 6. 工具汇总排序：调用次数降序。
	tools := make([]ToolUsage, 0, len(toolOrder))
	for _, name := range toolOrder {
		tools = append(tools, *toolUsage[name])
	}
	sort.SliceStable(tools, func(i, j int) bool {
		if tools[i].Calls != tools[j].Calls {
			return tools[i].Calls > tools[j].Calls
		}
		return tools[i].Name < tools[j].Name
	})
	snapshot.Tools = tools

	// 7. 每日×模型：range 内空白日期补 0 值日，供折线连续。
	snapshot.DailyModelUsage = buildDailyModelUsage(dayModelTokens, opts, today, days)

	// 8. 热力图：固定 52 周网格，首行周日，缺失日补零格。
	snapshot.Heatmap = buildHeatmap(dayTokens, dayTurns, dayTools, loc, opts.Now)

	return snapshot
}

// dayKey 返回时刻在 loc 下的本地日期键。
func dayKey(t time.Time) string { return t.Format(DateLayout) }

// dayKeyToTime 把日期键解释为 loc 下的当地零点。
func dayKeyToTime(key string, loc *time.Location) (time.Time, bool) {
	t, err := time.ParseInLocation(DateLayout, key, loc)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// currentStreak 从今天往回数连续有记录的天数。
// 今天没有记录但昨天有，视为断档（返回 0）：这与原版一致——
// 「当前连续」表达的是截至此刻仍在延续的活跃。
func currentStreak(dayTokens map[string]int, loc *time.Location, now time.Time) int {
	cur := now.In(loc)
	streak := 0
	for i := 0; i < 3660; i++ {
		key := dayKey(cur.AddDate(0, 0, -i))
		if dayTokens[key] > 0 {
			streak++
			continue
		}
		break
	}
	return streak
}

// longestStreak 扫描全部活跃日，返回最长连续段。
func longestStreak(dayTokens map[string]int) int {
	if len(dayTokens) == 0 {
		return 0
	}
	keys := make([]string, 0, len(dayTokens))
	for key, tokens := range dayTokens {
		if tokens > 0 {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)

	longest, run := 0, 0
	var prev time.Time
	for _, key := range keys {
		t, ok := dayKeyToTime(key, time.UTC) // 只用日期算差，UTC 足够
		if !ok {
			continue
		}
		if !prev.IsZero() && t.Sub(prev) == 24*time.Hour {
			run++
		} else {
			run = 1
		}
		if run > longest {
			longest = run
		}
		prev = t
	}
	return longest
}

// buildDailyModelUsage 生成 range 内连续的自然日序列（含空白日）。
func buildDailyModelUsage(dayModelTokens map[string]map[string]int, opts Options, today string, days int) []DayModels {
	// 数据范围：range 有界时用 range；RangeAll 用数据最早一天到今天。
	var startKey string
	if days > 0 {
		if t, ok := dayKeyToTime(today, opts.TimeZone); ok {
			startKey = dayKey(t.AddDate(0, 0, -(days - 1)))
		}
	} else {
		earliest := ""
		for key := range dayModelTokens {
			if earliest == "" || key < earliest {
				earliest = key
			}
		}
		startKey = earliest
	}
	if startKey == "" {
		return nil
	}

	start, ok := dayKeyToTime(startKey, opts.TimeZone)
	if !ok {
		return nil
	}
	end, ok := dayKeyToTime(today, opts.TimeZone)
	if !ok || end.Before(start) {
		return nil
	}

	out := make([]DayModels, 0, days)
	for cur := start; !cur.After(end); cur = cur.AddDate(0, 0, 1) {
		key := dayKey(cur)
		modelsByID := dayModelTokens[key]
		day := DayModels{Date: key}
		if len(modelsByID) > 0 {
			ids := make([]string, 0, len(modelsByID))
			for id := range modelsByID {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			for _, id := range ids {
				tokens := modelsByID[id]
				day.Models = append(day.Models, ModelTokens{ModelID: id, Tokens: tokens})
				day.Total += tokens
			}
		}
		out = append(out, day)
	}
	return out
}

// heatmapWeeks 热力图固定周数。
const heatmapWeeks = 52

// heatmapLevel 按单日/峰值比例分级：>0.75→4、>0.5→3、>0.25→2、>0→1。
func heatmapLevel(tokens, max int) int {
	if tokens <= 0 || max <= 0 {
		return 0
	}
	ratio := float64(tokens) / float64(max)
	switch {
	case ratio > 0.75:
		return 4
	case ratio > 0.5:
		return 3
	case ratio > 0.25:
		return 2
	default:
		return 1
	}
}

// buildHeatmap 生成 52×7 网格。
// 末列是「今天所在周」，首列向前推 51 周；每行 7 天从周日开始，与周内任意位置对齐。
// 缺失日补零格（Empty=true），保证网格没有空洞，月份标签才能对齐。
func buildHeatmap(dayTokens, dayTurns, dayTools map[string]int, loc *time.Location, now time.Time) Heatmap {
	max := 0
	for _, tokens := range dayTokens {
		if tokens > max {
			max = tokens
		}
	}

	cur := now.In(loc)
	// 本周周日：Go 的 Weekday 里 Sunday=0，直接减即可。
	weekStart := cur.AddDate(0, 0, -int(cur.Weekday()))
	weekStart = time.Date(weekStart.Year(), weekStart.Month(), weekStart.Day(), 0, 0, 0, 0, loc)
	firstSunday := weekStart.AddDate(0, 0, -(heatmapWeeks-1)*7)
	lastSaturday := weekStart.AddDate(0, 0, 6)

	hm := Heatmap{
		StartDate: dayKey(firstSunday),
		EndDate:   dayKey(lastSaturday),
		MaxTokens: max,
		Weeks:     make([]HeatmapWeek, 0, heatmapWeeks),
	}
	for w := 0; w < heatmapWeeks; w++ {
		week := HeatmapWeek{WeekIndex: w}
		for d := 0; d < 7; d++ {
			day := firstSunday.AddDate(0, 0, w*7+d)
			key := dayKey(day)
			tokens := dayTokens[key]
			cell := HeatmapCell{
				Date:      key,
				Level:     heatmapLevel(tokens, max),
				Tokens:    tokens,
				Turns:     dayTurns[key],
				ToolCalls: dayTools[key],
			}
			if tokens == 0 && cell.Turns == 0 && cell.ToolCalls == 0 {
				cell.Empty = true
			}
			week.Days[d] = cell
		}
		hm.Weeks = append(hm.Weeks, week)
	}
	return hm
}

package usage

import (
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// fixedZone 用固定时区让归日与连续天数可确定断言（不依赖运行机器时区）。
func fixedZone(t *testing.T) *time.Location {
	t.Helper()
	return time.FixedZone("TST", 8*3600)
}

// turnAt 构造一条指定本地时刻的轮次记录。
func turnAt(loc *time.Location, y int, m time.Month, d, hour int, tokens, tools, toolErrors int) types.TurnUsageRecord {
	now := time.Date(y, m, d, hour, 0, 0, 0, loc)
	return types.TurnUsageRecord{
		StartedAt:   now,
		CompletedAt: now.Add(time.Minute),
		Status:      types.TurnUsageCompleted,
		InputTokens: tokens,
		TotalTokens: tokens,
		ToolCalls:   tools,
		ToolErrors:  toolErrors,
	}
}

// TestAggregateRangeBoundaries 7d / 30d / all 的边界严格按本地自然日。
func TestAggregateRangeBoundaries(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, time.November, 19, 12, 0, 0, 0, loc)

	sessions := []SessionInput{{
		ID: "s1",
		Turn: []types.TurnUsageRecord{
			turnAt(loc, 2026, time.November, 19, 10, 100, 0, 0), // 今天
			turnAt(loc, 2026, time.November, 13, 10, 200, 0, 0), // 第 7 天
			turnAt(loc, 2026, time.November, 12, 10, 400, 0, 0), // 第 8 天：7d 之外、30d 之内
			turnAt(loc, 2026, time.October, 21, 10, 800, 0, 0),  // 第 30 天
			turnAt(loc, 2026, time.October, 20, 10, 1600, 0, 0), // 第 31 天：30d 之外
		},
	}}

	o := Options{Range: Range7d, TimeZone: loc, Now: now}
	snap := Aggregate(sessions, o)
	if got, want := snap.Summary.TotalTokens, 100+200; got != want {
		t.Fatalf("7d total = %d, want %d", got, want)
	}
	if snap.Summary.TotalTurns != 2 {
		t.Fatalf("7d turns = %d, want 2", snap.Summary.TotalTurns)
	}

	o.Range = Range30d
	snap = Aggregate(sessions, o)
	if got, want := snap.Summary.TotalTokens, 100+200+400+800; got != want {
		t.Fatalf("30d total = %d, want %d", got, want)
	}

	o.Range = RangeAll
	snap = Aggregate(sessions, o)
	if got, want := snap.Summary.TotalTokens, 100+200+400+800+1600; got != want {
		t.Fatalf("all total = %d, want %d", got, want)
	}
}

// TestAggregateTimeZoneBucketsByLocalDay 同一 UTC 时刻在不同时区落到不同本地日，
// 归桶必须按传入时区，而不是 UTC。
func TestAggregateTimeZoneBucketsByLocalDay(t *testing.T) {
	utc := time.UTC
	east := time.FixedZone("UTC+9", 9*3600)

	// 2026-11-18 20:00 UTC == 2026-11-19 05:00 UTC+9，本地日不同。
	rec := types.TurnUsageRecord{
		StartedAt:   time.Date(2026, time.November, 18, 20, 0, 0, 0, utc),
		CompletedAt: time.Date(2026, time.November, 18, 20, 1, 0, 0, utc),
		TotalTokens: 50,
	}
	sessions := []SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{rec}}}
	now := time.Date(2026, time.November, 19, 12, 0, 0, 0, east)

	snapEast := Aggregate(sessions, Options{Range: Range7d, TimeZone: east, Now: now})
	if len(snapEast.DailyModelUsage) == 0 {
		t.Fatal("daily series should not be empty")
	}
	// 以东八/九区视角，这条记录属于 19 日，应落在最后一天。
	last := snapEast.DailyModelUsage[len(snapEast.DailyModelUsage)-1]
	if last.Date != "2026-11-19" {
		t.Fatalf("last day = %s, want 2026-11-19", last.Date)
	}
	if last.Total != 0 {
		// 该记录没有 Steps，模型维度为 0；但 dayTokens 里 19 日有 50。
		t.Fatalf("last day model total = %d, want 0 (record has no steps)", last.Total)
	}
	if snapEast.Summary.PeakDayTokens != 50 {
		t.Fatalf("peak day tokens = %d, want 50", snapEast.Summary.PeakDayTokens)
	}
}

// TestAggregateModelAttributionByStep 一轮两步两模型：token 按步骤分别归属。
func TestAggregateModelAttributionByStep(t *testing.T) {
	loc := fixedZone(t)
	base := time.Date(2026, time.November, 19, 10, 0, 0, 0, loc)
	rec := types.TurnUsageRecord{
		StartedAt:   base,
		CompletedAt: base.Add(2 * time.Minute),
		TotalTokens: 300,
		Steps: []types.StepUsage{
			{StartedAt: base, ModelID: "model-a", InputTokens: 100, OutputTokens: 20, TotalTokens: 120},
			{StartedAt: base.Add(time.Minute), ModelID: "model-b", InputTokens: 150, OutputTokens: 30, TotalTokens: 180},
		},
	}

	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{rec}}},
		Options{Range: Range7d, TimeZone: loc, Now: base.Add(time.Hour)},
	)
	if len(snap.Models) != 2 {
		t.Fatalf("models = %d, want 2", len(snap.Models))
	}
	// 排序按 token 降序：model-b(180) 在前。
	if snap.Models[0].ModelID != "model-b" || snap.Models[0].Tokens != 180 {
		t.Fatalf("first model = %+v", snap.Models[0])
	}
	if snap.Models[1].ModelID != "model-a" || snap.Models[1].Tokens != 120 {
		t.Fatalf("second model = %+v", snap.Models[1])
	}
	if snap.Summary.FavoriteModel == nil || snap.Summary.FavoriteModel.ModelID != "model-b" {
		t.Fatalf("favorite model = %+v, want model-b", snap.Summary.FavoriteModel)
	}
	if got := snap.Summary.FavoriteModel.Share(snap.Summary.TotalTokens); got < 0.59 || got > 0.61 {
		t.Fatalf("share = %f, want ~0.6", got)
	}
}

// TestAggregateStreaks 当前连续 / 最长连续按本地自然日计算。
func TestAggregateStreaks(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, time.November, 19, 12, 0, 0, 0, loc)

	turns := []types.TurnUsageRecord{
		turnAt(loc, 2026, time.November, 19, 9, 10, 0, 0),
		turnAt(loc, 2026, time.November, 18, 9, 10, 0, 0),
		turnAt(loc, 2026, time.November, 17, 9, 10, 0, 0),
		// 断一天
		turnAt(loc, 2026, time.November, 15, 9, 10, 0, 0),
		turnAt(loc, 2026, time.November, 14, 9, 10, 0, 0),
		turnAt(loc, 2026, time.November, 13, 9, 10, 0, 0),
		turnAt(loc, 2026, time.November, 12, 9, 10, 0, 0),
	}

	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: turns}},
		Options{Range: RangeAll, TimeZone: loc, Now: now},
	)
	if snap.Summary.CurrentStreakDays != 3 {
		t.Fatalf("current streak = %d, want 3", snap.Summary.CurrentStreakDays)
	}
	if snap.Summary.LongestStreakDays != 4 {
		t.Fatalf("longest streak = %d, want 4", snap.Summary.LongestStreakDays)
	}
	if snap.Summary.ActiveDays != 7 {
		t.Fatalf("active days = %d, want 7", snap.Summary.ActiveDays)
	}
}

// TestAggregateCurrentStreakZeroWhenTodayIdle 今天没有记录时「当前连续」为 0。
func TestAggregateCurrentStreakZeroWhenTodayIdle(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, time.November, 19, 12, 0, 0, 0, loc)

	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{
			turnAt(loc, 2026, time.November, 18, 9, 10, 0, 0),
			turnAt(loc, 2026, time.November, 17, 9, 10, 0, 0),
		}}},
		Options{Range: Range7d, TimeZone: loc, Now: now},
	)
	if snap.Summary.CurrentStreakDays != 0 {
		t.Fatalf("current streak = %d, want 0 when today has no usage", snap.Summary.CurrentStreakDays)
	}
	if snap.Summary.LongestStreakDays != 2 {
		t.Fatalf("longest streak = %d, want 2", snap.Summary.LongestStreakDays)
	}
}

// TestAggregateHeatmapGrid 热力图固定 52 周、每行 7 格、首行周日、缺失日补零。
func TestAggregateHeatmapGrid(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, time.November, 19, 12, 0, 0, 0, loc) // 2026-11-19 是周四

	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{
			turnAt(loc, 2026, time.November, 19, 9, 100, 1, 0),
			turnAt(loc, 2026, time.November, 15, 9, 50, 0, 0), // 周日
		}}},
		Options{Range: Range7d, TimeZone: loc, Now: now},
	)

	hm := snap.Heatmap
	if len(hm.Weeks) != 52 {
		t.Fatalf("weeks = %d, want 52", len(hm.Weeks))
	}
	// 末周的周日应是 2026-11-15（该周从周日开始）。
	lastWeek := hm.Weeks[len(hm.Weeks)-1]
	if lastWeek.Days[0].Date != "2026-11-15" {
		t.Fatalf("last week sunday = %s, want 2026-11-15", lastWeek.Days[0].Date)
	}
	// 今天（周四）位于本周第 4 格（索引 4）。
	if lastWeek.Days[4].Date != "2026-11-19" {
		t.Fatalf("thursday cell date = %s, want 2026-11-19", lastWeek.Days[4].Date)
	}
	if lastWeek.Days[4].Tokens != 100 || lastWeek.Days[4].Turns != 1 {
		t.Fatalf("thursday cell = %+v", lastWeek.Days[4])
	}
	// 周日有 50 token。
	if lastWeek.Days[0].Tokens != 50 {
		t.Fatalf("sunday cell tokens = %d, want 50", lastWeek.Days[0].Tokens)
	}
	// 缺失日补零格。
	if lastWeek.Days[1].Empty && lastWeek.Days[1].Tokens != 0 {
		t.Fatalf("missing day must be zero: %+v", lastWeek.Days[1])
	}
	if !lastWeek.Days[1].Empty {
		t.Fatalf("2026-11-16 has no usage, want Empty cell: %+v", lastWeek.Days[1])
	}
	// 级别按峰值 100 分档：100→4，50→2（0.5 恰好落在 >0.25 档）。
	if lastWeek.Days[4].Level != 4 {
		t.Fatalf("peak cell level = %d, want 4", lastWeek.Days[4].Level)
	}
	if lastWeek.Days[0].Level != 2 {
		t.Fatalf("half-peak cell level = %d, want 2", lastWeek.Days[0].Level)
	}
	if hm.MaxTokens != 100 {
		t.Fatalf("max tokens = %d, want 100", hm.MaxTokens)
	}
	// 首列日期与末列日期跨度恰好 52 周 - 1 天。
	start, ok1 := dayKeyToTime(hm.StartDate, loc)
	end, ok2 := dayKeyToTime(hm.EndDate, loc)
	if !ok1 || !ok2 {
		t.Fatalf("heatmap range invalid: %q..%q", hm.StartDate, hm.EndDate)
	}
	if got := int(end.Sub(start).Hours()/24) + 1; got != 52*7 {
		t.Fatalf("heatmap span days = %d, want %d", got, 52*7)
	}
}

// TestAggregateToolStats 工具调用次数、错误率与平均耗时。
func TestAggregateToolStats(t *testing.T) {
	loc := fixedZone(t)
	base := time.Date(2026, time.November, 19, 10, 0, 0, 0, loc)
	rec := types.TurnUsageRecord{
		StartedAt:   base,
		CompletedAt: base.Add(time.Minute),
		ToolCalls:   3,
		ToolErrors:  1,
		Tools: []types.ToolCallStat{
			{Name: "write", DurationMs: 100},
			{Name: "write", DurationMs: 300},
			{Name: "bash", DurationMs: 50, Failed: true},
		},
	}

	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{rec}}},
		Options{Range: Range7d, TimeZone: loc, Now: base.Add(time.Hour)},
	)
	if len(snap.Tools) != 2 {
		t.Fatalf("tools = %d, want 2", len(snap.Tools))
	}
	// write 调用 2 次排前。
	if snap.Tools[0].Name != "write" || snap.Tools[0].Calls != 2 {
		t.Fatalf("first tool = %+v", snap.Tools[0])
	}
	if got := snap.Tools[0].AvgDurationMs(); got != 200 {
		t.Fatalf("write avg = %d, want 200", got)
	}
	if snap.Tools[1].Name != "bash" || snap.Tools[1].ErrorRate() != 1 {
		t.Fatalf("bash = %+v, errorRate=%f", snap.Tools[1], snap.Tools[1].ErrorRate())
	}
	// 轮次级错误率 = 1/3。
	if got := snap.Summary.ToolErrorRate; got < 0.33 || got > 0.34 {
		t.Fatalf("tool error rate = %f, want ~0.333", got)
	}
}

// TestAggregateEmpty 无记录时快照不 panic，且 HasData=false。
func TestAggregateEmpty(t *testing.T) {
	loc := fixedZone(t)
	snap := Aggregate(nil, Options{Range: Range7d, TimeZone: loc, Now: time.Date(2026, 11, 19, 12, 0, 0, 0, loc)})
	if snap.HasData {
		t.Fatal("empty input must set HasData=false")
	}
	if snap.Summary.TotalTokens != 0 || snap.Summary.FavoriteModel != nil {
		t.Fatalf("unexpected summary: %+v", snap.Summary)
	}
	// 热力图仍然有 52 周（空数据画空网格），但全部是 Empty 格。
	if len(snap.Heatmap.Weeks) != 52 {
		t.Fatalf("weeks = %d, want 52", len(snap.Heatmap.Weeks))
	}
	if !snap.Heatmap.Weeks[0].Days[0].Empty {
		t.Fatal("empty data must produce Empty cells")
	}
	// 每日序列：有界 range 仍补齐连续自然日。
	if len(snap.DailyModelUsage) != 7 {
		t.Fatalf("daily series = %d, want 7", len(snap.DailyModelUsage))
	}
}

// TestAggregateLongestSessionAndDurations 最长会话时长与平均轮次耗时。
func TestAggregateLongestSessionAndDurations(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, time.November, 19, 12, 0, 0, 0, loc)

	rec1 := types.TurnUsageRecord{
		StartedAt:   time.Date(2026, 11, 19, 9, 0, 0, 0, loc),
		CompletedAt: time.Date(2026, 11, 19, 9, 5, 0, 0, loc), // 5 分钟
		DurationMs:  5 * 60000,
	}
	rec2 := types.TurnUsageRecord{
		StartedAt:   time.Date(2026, 11, 19, 10, 0, 0, 0, loc),
		CompletedAt: time.Date(2026, 11, 19, 10, 20, 0, 0, loc), // 20 分钟
		DurationMs:  20 * 60000,
	}
	snap := Aggregate(
		[]SessionInput{
			{ID: "s1", Turn: []types.TurnUsageRecord{rec1, rec2}},
		},
		Options{Range: Range7d, TimeZone: loc, Now: now},
	)
	// 会话跨度 = 09:00 → 10:20 = 80 分钟。
	if snap.Summary.LongestSessionMs != 80*60000 {
		t.Fatalf("longest session = %d, want %d", snap.Summary.LongestSessionMs, 80*60000)
	}
	// 平均轮次耗时 = (5 + 20)/2 = 12.5 分钟 = 750000ms。
	if snap.Summary.AvgTurnDurationMs != 750000 {
		t.Fatalf("avg turn duration = %d, want 750000", snap.Summary.AvgTurnDurationMs)
	}
}

// TestAggregateEstimatedFlag 任一轮次含估算值时快照标记 HasEstimated。
func TestAggregateEstimatedFlag(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, loc)
	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{
			{StartedAt: now.Add(-time.Hour), CompletedAt: now, TotalTokens: 10, Estimated: true},
		}}},
		Options{Range: Range7d, TimeZone: loc, Now: now},
	)
	if !snap.HasEstimated {
		t.Fatal("snapshot must flag estimated usage")
	}
}

// TestAggregateCacheRateExcludesEstimatedTurns 钉住真实故障：
// 估算轮没有可信 cache 字段，不能进入命中率分母。本机 7 个估算轮
// 曾把 84.5% 的真实命中率拉低到 77.3%。
func TestAggregateCacheRateExcludesEstimatedTurns(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, loc)
	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{
			{StartedAt: now.Add(-time.Hour), CompletedAt: now.Add(-time.Minute), InputTokens: 1000, CachedTokens: 900, TotalTokens: 1000},
			{StartedAt: now.Add(-time.Hour), CompletedAt: now.Add(-time.Minute), InputTokens: 1000, CachedTokens: 800, TotalTokens: 1000},
			{StartedAt: now.Add(-time.Hour), CompletedAt: now.Add(-time.Minute), InputTokens: 500000, TotalTokens: 500000, Estimated: true},
		}}},
		Options{Range: RangeAll, TimeZone: loc, Now: now},
	)
	if snap.Summary.InputTokens != 502000 {
		t.Fatalf("estimated tokens should still count in totals: %+v", snap.Summary)
	}
	if got := snap.Summary.CacheHitRate; got < 0.849 || got > 0.851 {
		t.Fatalf("cache hit rate = %f, want 85%% from measured turns only", got)
	}
	if !snap.HasEstimated {
		t.Fatal("HasEstimated must remain true")
	}
	// 口径必须可解释：UI 要显示「排除了几轮」，否则用户无法判断可信度。
	if snap.Summary.CacheMeasuredTurns != 2 {
		t.Errorf("measured turns = %d, want 2", snap.Summary.CacheMeasuredTurns)
	}
	if snap.Summary.CacheExcludedTurns != 1 {
		t.Errorf("excluded turns = %d, want 1", snap.Summary.CacheExcludedTurns)
	}
	if !snap.Summary.CacheHitRateKnown {
		t.Error("有实测轮次时 CacheHitRateKnown 必须为 true")
	}
}

// TestAggregateCacheRateIncludesWriteInDenominator 钉住 Anthropic 口径。
//
// Anthropic 适配器把 input + cache_creation + cache_read 相加作为 InputTokens，
// 因此分母天然包含缓存写入。命中率必须是「读/(读+写+未命中)」：
// 刚写进缓存的 token 不是命中，但它确实是这次请求的输入。
// 若实现里再额外加一次 CacheWriteTokens，会重复计算并把命中率压低。
func TestAggregateCacheRateIncludesWriteInDenominator(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, loc)
	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{
			// 一轮 Anthropic 请求：60 读 + 20 写 + 20 未命中 = 100 输入。
			// 期望 60/100 = 60%，而不是 60/(60+20) = 75%。
			{StartedAt: now, CompletedAt: now, InputTokens: 100, CachedTokens: 60, CacheWriteTokens: 20, TotalTokens: 100},
		}}},
		Options{Range: RangeAll, TimeZone: loc, Now: now},
	)
	if got := snap.Summary.CacheHitRate; got < 0.599 || got > 0.601 {
		t.Fatalf("cache hit rate = %f, want 60%% (读/(读+写+未命中))", got)
	}
	if snap.Summary.CacheReadTokens != 60 {
		t.Errorf("cache read = %d, want 60", snap.Summary.CacheReadTokens)
	}
	if snap.Summary.CacheWriteTokens != 20 {
		t.Errorf("cache write = %d, want 20", snap.Summary.CacheWriteTokens)
	}
}

// TestAggregateCacheRateUnknownWithoutMeasuredTurns 钉住「无数据 ≠ 0%」。
//
// 全部轮次都是估算时命中率没有任何真实数据支撑。显示 0% 会让用户以为
// 「缓存完全没命中」，真相是「我们没拿到用量」。
func TestAggregateCacheRateUnknownWithoutMeasuredTurns(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, loc)
	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{
			{StartedAt: now, CompletedAt: now, InputTokens: 1000, TotalTokens: 1000, Estimated: true},
		}}},
		Options{Range: RangeAll, TimeZone: loc, Now: now},
	)
	if snap.Summary.CacheHitRateKnown {
		t.Error("没有实测轮次时 CacheHitRateKnown 必须为 false")
	}
	if snap.Summary.CacheHitRate != 0 {
		t.Errorf("命中率应为 0（表示未知），got %f", snap.Summary.CacheHitRate)
	}
	if snap.Summary.CacheExcludedTurns != 1 {
		t.Errorf("excluded turns = %d, want 1", snap.Summary.CacheExcludedTurns)
	}
	if snap.Summary.CacheMeasuredTurns != 0 {
		t.Errorf("measured turns = %d, want 0", snap.Summary.CacheMeasuredTurns)
	}
}

// TestAggregateFutureRecordsSkipped 未来时间的记录不计入（时钟回拨保护）。
func TestAggregateFutureRecordsSkipped(t *testing.T) {
	loc := fixedZone(t)
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, loc)
	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{
			{StartedAt: now.Add(48 * time.Hour), CompletedAt: now.Add(48 * time.Hour), TotalTokens: 999},
		}}},
		Options{Range: RangeAll, TimeZone: loc, Now: now},
	)
	if snap.Summary.TotalTokens != 0 || snap.HasData {
		t.Fatalf("future record must be skipped: %+v", snap.Summary)
	}
}

// TestAggregateToolCallsFallbackFromDetail 轮次只带工具明细、ToolCalls 为 0 时，
// 统计必须按明细条数回退，否则会出现「有工具明细但工具调用 0」的矛盾。
func TestAggregateToolCallsFallbackFromDetail(t *testing.T) {
	loc := fixedZone(t)
	base := time.Date(2026, time.November, 19, 10, 0, 0, 0, loc)
	rec := types.TurnUsageRecord{
		StartedAt:   base,
		CompletedAt: base.Add(time.Minute),
		ToolCalls:   0, // 未填
		Tools: []types.ToolCallStat{
			{Name: "read", DurationMs: 10},
			{Name: "write", DurationMs: 20},
		},
	}
	snap := Aggregate(
		[]SessionInput{{ID: "s1", Turn: []types.TurnUsageRecord{rec}}},
		Options{Range: Range7d, TimeZone: loc, Now: base.Add(time.Hour)},
	)
	if snap.Summary.ToolCallCount != 2 {
		t.Fatalf("tool calls = %d, want 2 (fallback to detail length)", snap.Summary.ToolCallCount)
	}
}

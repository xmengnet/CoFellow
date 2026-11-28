package automation

import (
	"testing"
	"time"
)

// 调度规则计算：锚点不漂移、日历规则正确、endAt 边界与非法规则拒绝。
func TestScheduleRuleComputation(t *testing.T) {
	// 分钟间隔必须从锚点推进，不能按墙钟刻度提前命中（§2.2 #1）。
	t.Run("minute anchors from creation time", func(t *testing.T) {
		anchor := time.Date(2026, 11, 27, 11, 46, 0, 0, time.Local)
		rule := &ScheduleRule{Unit: UnitMinute, Interval: 10, AnchorAt: anchor.UnixMilli()}

		next, ok := ComputeScheduleRuleNextRunAt(rule, anchor)
		if !ok {
			t.Fatal("expected a next run")
		}
		want := anchor.Add(10 * time.Minute)
		if !next.Equal(want) {
			t.Fatalf("next = %s, want %s (must not align to 11:50 wall clock)", next, want)
		}

		// 晚派发不累积漂移：从 12:07 计算仍然落在 12:16 而非 12:17。
		lateFrom := anchor.Add(21 * time.Minute) // 12:07
		nextLate, _ := ComputeScheduleRuleNextRunAt(rule, lateFrom)
		wantLate := anchor.Add(30 * time.Minute) // 12:16
		if !nextLate.Equal(wantLate) {
			t.Fatalf("late next = %s, want %s (no drift)", nextLate, wantLate)
		}
	})

	// 每日 09:00 使用本地日历。
	t.Run("daily uses local calendar", func(t *testing.T) {
		anchor := time.Date(2026, 11, 27, 20, 0, 0, 0, time.Local)
		rule := &ScheduleRule{Unit: UnitDaily, Interval: 1, Hour: 9, Minute: 0, AnchorAt: anchor.UnixMilli()}
		next, ok := ComputeScheduleRuleNextRunAt(rule, anchor)
		if !ok {
			t.Fatal("expected a next run")
		}
		if next.Hour() != 9 || next.Minute() != 0 {
			t.Fatalf("next = %s, want 09:00", next)
		}
		if next.Day() != 28 {
			t.Fatalf("next day = %d, want 28", next.Day())
		}
	})

	// 每周指定星期几。
	t.Run("weekly respects weekdays", func(t *testing.T) {
		anchor := time.Date(2026, 11, 27, 10, 0, 0, 0, time.Local) // 周五
		rule := &ScheduleRule{
			Unit: UnitWeekly, Interval: 1, Hour: 9, Minute: 0,
			Weekdays: []int{int(time.Monday)}, AnchorAt: anchor.UnixMilli(),
		}
		next, ok := ComputeScheduleRuleNextRunAt(rule, anchor)
		if !ok {
			t.Fatal("expected a next run")
		}
		if next.Weekday() != time.Monday {
			t.Fatalf("weekday = %s, want Monday", next.Weekday())
		}
	})

	// 月度规则跳过不存在的日期（2 月 30 日）。
	t.Run("monthly skips invalid dates", func(t *testing.T) {
		anchor := time.Date(2026, 1, 31, 0, 0, 0, 0, time.Local)
		rule := &ScheduleRule{
			Unit: UnitMonthly, Interval: 1, Hour: 9, Minute: 0,
			MonthDays: []int{30}, MonthlyMode: "date", AnchorAt: anchor.UnixMilli(),
		}
		next, ok := ComputeScheduleRuleNextRunAt(rule, anchor)
		if !ok {
			t.Fatal("expected a next run")
		}
		// 1 月 30 日已过 → 应给 3 月 30 日（2 月没有 30 日）。
		if next.Month() != time.March || next.Day() != 30 {
			t.Fatalf("next = %s, want 2026-03-30 09:00", next)
		}
	})

	// 年间隔：每 2 年 6 月 15 日。
	t.Run("yearly interval", func(t *testing.T) {
		anchor := time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)
		rule := &ScheduleRule{
			Unit: UnitYearly, Interval: 2, Hour: 9, Minute: 0,
			Months: []int{6}, MonthDays: []int{15}, AnchorAt: anchor.UnixMilli(),
		}
		next, ok := ComputeScheduleRuleNextRunAt(rule, anchor)
		if !ok {
			t.Fatal("expected a next run")
		}
		if next.Year() != 2026 || next.Month() != time.June || next.Day() != 15 {
			t.Fatalf("next = %s, want 2026-06-15", next)
		}
	})
}

// 非法规则必须在写库前拒绝，不能静默取整成合法值。
func TestScheduleRuleValidation(t *testing.T) {
	invalid := []*ScheduleRule{
		{Unit: "bogus", Interval: 1},
		{Unit: UnitMinute, Interval: 0},
		{Unit: UnitDaily, Interval: 1, Hour: 24, Minute: 0},
		{Unit: UnitDaily, Interval: 1, Hour: 9, Minute: 60},
		{Unit: UnitWeekly, Interval: 1, Hour: 9, Minute: 0},                          // 缺 weekdays
		{Unit: UnitMonthly, Interval: 1, Hour: 9, Minute: 0, MonthlyMode: "date"},    // 缺 monthDays
		{Unit: UnitMonthly, Interval: 1201, Hour: 9, Minute: 0, MonthDays: []int{1}}, // 超过月度上限
		{Unit: UnitDaily, Interval: 1, Hour: 9, Minute: 0, Months: []int{13}},        // 月越界
		{Unit: UnitDaily, Interval: 1, Hour: 9, Minute: 0, MonthDays: []int{32}},     // 日越界
	}
	for _, rule := range invalid {
		if err := ValidateScheduleRule(rule); err == nil {
			t.Fatalf("invalid rule accepted: %+v", rule)
		}
	}

	valid := &ScheduleRule{
		Unit: UnitMonthly, Interval: 1200, Hour: 23, Minute: 59,
		MonthDays: []int{31}, MonthlyMode: "date", AnchorAt: time.Now().UnixMilli(),
	}
	if err := ValidateScheduleRule(valid); err != nil {
		t.Fatalf("boundary-valid rule rejected: %v", err)
	}
}

// interval carrier 归一化：1..200 合法，超出或与一次性混用拒绝。
func TestBuildIntervalScheduleRule(t *testing.T) {
	anchor := time.Now()
	rule, err := BuildIntervalScheduleRule(UnitHourly, 31, "49 * * * *", anchor)
	if err != nil {
		t.Fatalf("build hourly 31: %v", err)
	}
	if rule.Unit != UnitHourly || rule.Interval != 31 || rule.Minute != 49 {
		t.Fatalf("unexpected rule: %+v", rule)
	}

	if _, err := BuildIntervalScheduleRule(UnitHourly, 0, "* * * * *", anchor); err == nil {
		t.Fatal("interval 0 must be rejected")
	}
	if _, err := BuildIntervalScheduleRule(UnitHourly, 201, "* * * * *", anchor); err == nil {
		t.Fatal("interval 201 must be rejected")
	}
}

// 相对延迟生成确定目标时刻，并且是纯一次性规则。
func TestBuildRelativeDelaySchedule(t *testing.T) {
	from := time.Date(2026, 11, 27, 11, 46, 0, 0, time.Local)
	cronExpr, rule := BuildRelativeDelaySchedule(8, from)

	target := from.Add(8 * time.Minute)
	if rule.Unit != UnitMinute || rule.Interval != 8 {
		t.Fatalf("unexpected rule: %+v", rule)
	}
	if rule.AnchorAt != from.UnixMilli() {
		t.Fatalf("anchor = %d, want %d", rule.AnchorAt, from.UnixMilli())
	}
	if rule.Hour != target.Hour() || rule.Minute != target.Minute() {
		t.Fatalf("rule time = %02d:%02d, want %02d:%02d", rule.Hour, rule.Minute, target.Hour(), target.Minute())
	}

	next, ok := ComputeScheduleRuleNextRunAt(rule, from)
	if !ok {
		t.Fatal("expected a next run")
	}
	if !next.Equal(target) {
		t.Fatalf("next = %s, want %s", next, target)
	}

	// 兼容 cron 是可解析的固定日历表达式（只作展示）。
	if !IsValidCronExpr(cronExpr) {
		t.Fatalf("compat cron is not valid: %q", cronExpr)
	}
}

// 一次性日历任务刚跨过目标分钟：<60s 立即执行，60s..30m 拒绝写库。
func TestInitialNextRunStaleOneShot(t *testing.T) {
	// 目标分钟 = 10:30，现在 10:30:20（刚过 20 秒，仍在宽限内）。
	now := time.Date(2026, 11, 27, 10, 30, 20, 0, time.Local)
	next, err := ComputeInitialNextRunAt("30 10 27 11 *", false, nil, 0, now)
	if err != nil {
		t.Fatalf("grace window should execute immediately, got error: %v", err)
	}
	if !next.Equal(now) {
		t.Fatalf("next = %s, want immediate execution at %s", next, now)
	}

	// 现在 10:45（已过 15 分钟）：必须拒绝，避免静默滚到下一年。
	late := time.Date(2026, 11, 27, 10, 45, 0, 0, time.Local)
	if _, err := ComputeInitialNextRunAt("30 10 27 11 *", false, nil, 0, late); err == nil {
		t.Fatal("stale one-shot target must be rejected before persisting")
	}
}

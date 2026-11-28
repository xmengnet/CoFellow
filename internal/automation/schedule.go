package automation

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

const (
	oneShotMissedGraceWindow = 60 * time.Second
	oneShotStaleTargetWindow = 30 * time.Minute
)

var (
	stdCronParser     = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	fixedCalendarCron = regexp.MustCompile(`^(\d+)\s+(\d+)\s+(\d+)\s+(\d+)\s+\*$`)
	minuteStepCron    = regexp.MustCompile(`^\*/([1-9]\d*)\s+\*\s+\*\s+\*\s+\*$`)
)

// IsValidCronExpr 校验 5 段标准本地时区 cron 表达式。
func IsValidCronExpr(expr string) bool {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" || strings.HasPrefix(trimmed, "@") {
		return false
	}
	_, err := stdCronParser.Parse(trimmed)
	return err == nil
}

// ComputeCronNextRunAt 计算 cron 表达式严格晚于 from 的下一次本地触发时间。
func ComputeCronNextRunAt(expr string, from time.Time) (time.Time, bool) {
	sched, err := stdCronParser.Parse(strings.TrimSpace(expr))
	if err != nil {
		return time.Time{}, false
	}
	next := sched.Next(from)
	if next.IsZero() {
		return time.Time{}, false
	}
	return next, true
}

// IsOneShotAutomation 判断任务是否为纯一次性任务（非循环且上限 <= 1）。
// 相对延迟与一次性定时均属确定目标时刻，错过窗口后必须终态，不能推导下一周期。
func IsOneShotAutomation(recurring bool, maxRuns int) bool {
	return !recurring && maxRuns <= 1
}

// BuildRelativeDelaySchedule 将相对延迟（分钟）锚定为基于服务端真实时钟的一次性规则。
func BuildRelativeDelaySchedule(delayMinutes int, from time.Time) (string, *ScheduleRule) {
	target := from.Add(time.Duration(delayMinutes) * time.Minute)
	cronExpr := fmt.Sprintf("%d %d %d %d *", target.Minute(), target.Hour(), target.Day(), int(target.Month()))
	rule := &ScheduleRule{
		Unit:     UnitMinute,
		Interval: delayMinutes,
		Hour:     target.Hour(),
		Minute:   target.Minute(),
		AnchorAt: from.UnixMilli(),
	}
	return cronExpr, rule
}

// InferMinuteIntervalScheduleRule 将 "*/N * * * *" 识别为带创建时刻锚点的分钟间隔规则。
func InferMinuteIntervalScheduleRule(cronExpr string, anchorAt time.Time) *ScheduleRule {
	matches := minuteStepCron.FindStringSubmatch(strings.TrimSpace(cronExpr))
	if len(matches) != 2 {
		return nil
	}
	n, err := strconv.Atoi(matches[1])
	if err != nil || n < 1 {
		return nil
	}
	return &ScheduleRule{
		Unit:     UnitMinute,
		Interval: n,
		Hour:     anchorAt.Hour(),
		Minute:   anchorAt.Minute(),
		AnchorAt: anchorAt.UnixMilli(),
	}
}

// BuildIntervalScheduleRule 将 intervalUnit + interval + 兼容 cron 归一化为权威 ScheduleRule。
func BuildIntervalScheduleRule(unit ScheduleUnit, interval int, cronExpr string, anchorAt time.Time) (*ScheduleRule, error) {
	if interval < 1 || interval > MaxSessionInterval {
		return nil, fmt.Errorf("interval must be between 1 and %d", MaxSessionInterval)
	}
	fields := parseCronFields(cronExpr)
	minute := anchorAt.Minute()
	if fields.hasMinute {
		minute = fields.minute
	}
	hour := anchorAt.Hour()
	if fields.hasHour {
		hour = fields.hour
	}
	monthDays := []int{anchorAt.Day()}
	if len(fields.monthDays) > 0 {
		monthDays = fields.monthDays
	}
	months := []int{int(anchorAt.Month())}
	if len(fields.months) > 0 {
		months = fields.months
	}
	weekdays := []int{1}
	if len(fields.weekdays) > 0 {
		weekdays = fields.weekdays
	}

	var rule *ScheduleRule
	switch unit {
	case UnitMinute:
		rule = &ScheduleRule{
			Unit:     UnitMinute,
			Interval: interval,
			Hour:     anchorAt.Hour(),
			Minute:   anchorAt.Minute(),
			AnchorAt: anchorAt.UnixMilli(),
		}
	case UnitHourly:
		rule = &ScheduleRule{
			Unit:     UnitHourly,
			Interval: interval,
			Hour:     0,
			Minute:   minute,
			AnchorAt: anchorAt.UnixMilli(),
		}
	case UnitDaily:
		rule = &ScheduleRule{
			Unit:     UnitDaily,
			Interval: interval,
			Hour:     hour,
			Minute:   minute,
			AnchorAt: anchorAt.UnixMilli(),
		}
	case UnitWeekly:
		rule = &ScheduleRule{
			Unit:     UnitWeekly,
			Interval: interval,
			Hour:     hour,
			Minute:   minute,
			Weekdays: weekdays,
			AnchorAt: anchorAt.UnixMilli(),
		}
	case UnitMonthly:
		rule = &ScheduleRule{
			Unit:        UnitMonthly,
			Interval:    interval,
			Hour:        hour,
			Minute:      minute,
			MonthDays:   monthDays,
			MonthlyMode: "date",
			AnchorAt:    anchorAt.UnixMilli(),
		}
	case UnitYearly:
		rule = &ScheduleRule{
			Unit:      UnitYearly,
			Interval:  interval,
			Hour:      hour,
			Minute:    minute,
			Months:    months,
			MonthDays: monthDays,
			AnchorAt:  anchorAt.UnixMilli(),
		}
	default:
		return nil, fmt.Errorf("unsupported interval unit %q", unit)
	}
	if err := ValidateScheduleRule(rule); err != nil {
		return nil, err
	}
	return rule, nil
}

// ValidateScheduleRule 校验自定义调度规则合法性，防止非法规则持久化后算不出下次执行时间。
func ValidateScheduleRule(rule *ScheduleRule) error {
	if rule == nil {
		return fmt.Errorf("schedule rule is nil")
	}
	if rule.Interval < 1 {
		return fmt.Errorf("schedule rule interval must be >= 1")
	}
	if rule.Unit == UnitMonthly && rule.Interval > 1200 {
		return fmt.Errorf("monthly schedule rule interval cannot exceed 1200")
	}
	if rule.Hour < 0 || rule.Hour > 23 {
		return fmt.Errorf("schedule rule hour must be 0..23")
	}
	if rule.Minute < 0 || rule.Minute > 59 {
		return fmt.Errorf("schedule rule minute must be 0..59")
	}
	if rule.MonthlyMode != "" && rule.MonthlyMode != "date" && rule.MonthlyMode != "weekday" {
		return fmt.Errorf("unsupported monthlyMode %q", rule.MonthlyMode)
	}
	if len(rule.Weekdays) > 0 && !intsInRange(rule.Weekdays, 0, 6) {
		return fmt.Errorf("weekdays must be integers in 0..6")
	}
	if rule.Unit == UnitWeekly && !intsInRange(rule.Weekdays, 0, 6) {
		return fmt.Errorf("weekly schedule rule requires valid weekdays")
	}
	if rule.Unit == UnitMonthly {
		if rule.MonthlyMode == "weekday" && !intsInRange(rule.Weekdays, 0, 6) {
			return fmt.Errorf("monthly weekday rule requires valid weekdays")
		}
		if rule.MonthlyMode != "weekday" && !intsInRange(rule.MonthDays, 1, 31) {
			return fmt.Errorf("monthly date rule requires valid month_days")
		}
	}
	if len(rule.Months) > 0 && !intsInRange(rule.Months, 1, 12) {
		return fmt.Errorf("months must be integers in 1..12")
	}
	if len(rule.MonthDays) > 0 && !intsInRange(rule.MonthDays, 1, 31) {
		return fmt.Errorf("month_days must be integers in 1..31")
	}
	switch rule.Unit {
	case UnitMinute, UnitHourly, UnitDaily, UnitWeekly, UnitMonthly, UnitYearly:
		return nil
	default:
		return fmt.Errorf("unsupported schedule unit %q", rule.Unit)
	}
}

// ComputeScheduleRuleNextRunAt 按权威 ScheduleRule 计算严格晚于 from 的下一次触发时间。
func ComputeScheduleRuleNextRunAt(rule *ScheduleRule, from time.Time) (time.Time, bool) {
	if rule == nil || ValidateScheduleRule(rule) != nil {
		return time.Time{}, false
	}
	loc := from.Location()
	if loc == nil {
		loc = time.Local
	}
	anchor := time.UnixMilli(rule.AnchorAt).In(loc)
	interval := rule.Interval
	if interval < 1 {
		interval = 1
	}

	switch rule.Unit {
	case UnitMinute:
		step := time.Duration(interval) * time.Minute
		elapsed := from.Sub(anchor)
		var steps int64
		if elapsed < 0 {
			steps = 1
		} else {
			steps = int64(elapsed/step) + 1
		}
		return anchor.Add(time.Duration(steps) * step), true

	case UnitHourly:
		base := time.Date(anchor.Year(), anchor.Month(), anchor.Day(), anchor.Hour(), rule.Minute, 0, 0, loc)
		step := time.Duration(interval) * time.Hour
		elapsed := from.Sub(base)
		var steps int64
		if elapsed >= 0 {
			steps = int64(elapsed/step) + 1
		}
		cand := base.Add(time.Duration(steps) * step)
		if !cand.After(from) {
			cand = cand.Add(step)
		}
		return cand, true

	case UnitDaily:
		for i := 0; i < 36600; i++ {
			d := time.Date(anchor.Year(), anchor.Month(), anchor.Day()+i*interval, rule.Hour, rule.Minute, 0, 0, loc)
			if d.After(from) {
				return d, true
			}
		}
		return time.Time{}, false

	case UnitWeekly:
		// 锚点所在周的周一作为 week 0 起点。
		offsetToMonday := (int(anchor.Weekday()) + 6) % 7
		anchorWeekStart := time.Date(anchor.Year(), anchor.Month(), anchor.Day()-offsetToMonday, 0, 0, 0, 0, loc)
		weekdays := append([]int(nil), rule.Weekdays...)
		if len(weekdays) == 0 {
			weekdays = []int{1}
		}
		sort.Ints(weekdays)
		for week := 0; week < 5220; week += interval {
			for _, wd := range weekdays {
				dayOffset := (wd + 6) % 7
				cand := time.Date(
					anchorWeekStart.Year(),
					anchorWeekStart.Month(),
					anchorWeekStart.Day()+week*7+dayOffset,
					rule.Hour,
					rule.Minute,
					0,
					0,
					loc,
				)
				if cand.After(from) {
					return cand, true
				}
			}
		}
		return time.Time{}, false

	case UnitMonthly:
		for offset := 0; offset <= 1200; offset += interval {
			monthStart := time.Date(anchor.Year(), anchor.Month()+time.Month(offset), 1, 0, 0, 0, 0, loc)
			var cands []time.Time
			if rule.MonthlyMode == "weekday" {
				wd := 1
				if len(rule.Weekdays) > 0 {
					wd = rule.Weekdays[0]
				}
				cands = append(cands, firstWeekdayOfMonth(monthStart.Year(), monthStart.Month(), time.Weekday(wd), rule.Hour, rule.Minute, loc))
			} else {
				days := append([]int(nil), rule.MonthDays...)
				if len(days) == 0 {
					days = []int{1}
				}
				sort.Ints(days)
				for _, day := range days {
					d := time.Date(monthStart.Year(), monthStart.Month(), day, rule.Hour, rule.Minute, 0, 0, loc)
					// 溢出守卫：如 2 月 30 日滚到了 3 月，跳过该月。
					if d.Month() != monthStart.Month() {
						continue
					}
					cands = append(cands, d)
				}
			}
			for _, cand := range cands {
				if cand.After(from) {
					return cand, true
				}
			}
		}
		return time.Time{}, false

	case UnitYearly:
		targetMonth := anchor.Month()
		if len(rule.Months) > 0 {
			m := ((rule.Months[0]-1)%12 + 12) % 12
			targetMonth = time.Month(m + 1)
		}
		targetDay := anchor.Day()
		if len(rule.MonthDays) > 0 {
			targetDay = rule.MonthDays[0]
		}
		for offset := 0; offset < 400; offset += interval {
			d := time.Date(anchor.Year()+offset, targetMonth, targetDay, rule.Hour, rule.Minute, 0, 0, loc)
			if d.Month() != targetMonth {
				continue
			}
			if d.After(from) {
				return d, true
			}
		}
		return time.Time{}, false

	default:
		return time.Time{}, false
	}
}

// ComputeAutomationNextRunAt 按权威优先级（ScheduleRule 优先，其次 Cron，其次 IntervalMinutes）计算下次触发时间。
func ComputeAutomationNextRunAt(a *Automation, from time.Time) (time.Time, bool) {
	if a == nil {
		return time.Time{}, false
	}
	if a.ScheduleRule != nil {
		return ComputeScheduleRuleNextRunAt(a.ScheduleRule, from)
	}
	if strings.TrimSpace(a.Cron) != "" {
		return ComputeCronNextRunAt(a.Cron, from)
	}
	if a.IntervalMinutes > 0 {
		return from.Add(time.Duration(a.IntervalMinutes) * time.Minute), true
	}
	return from.Add(time.Hour), true
}

// ComputeInitialNextRunAt 计算新建任务的首次触发时间；
// 若一次性固定日历 cron 刚错过目标分钟（60s..30m 内），拒绝写入避免错滚到下一年。
func ComputeInitialNextRunAt(cronExpr string, recurring bool, rule *ScheduleRule, intervalMinutes int, from time.Time) (time.Time, error) {
	if rule != nil {
		next, ok := ComputeScheduleRuleNextRunAt(rule, from)
		if !ok {
			return time.Time{}, fmt.Errorf("unable to compute next run from schedule rule")
		}
		return next, nil
	}
	if strings.TrimSpace(cronExpr) != "" {
		next, ok := ComputeCronNextRunAt(cronExpr, from)
		if !ok {
			return time.Time{}, fmt.Errorf("invalid cron expression %q", cronExpr)
		}
		if !recurring {
			if m := fixedCalendarCron.FindStringSubmatch(strings.TrimSpace(cronExpr)); len(m) == 5 {
				minVal, _ := strconv.Atoi(m[1])
				hourVal, _ := strconv.Atoi(m[2])
				domVal, _ := strconv.Atoi(m[3])
				monthVal, _ := strconv.Atoi(m[4])
				if prev, hasPrev := previousFixedCalendarTarget(minVal, hourVal, domVal, monthVal, from); hasPrev {
					age := from.Sub(prev)
					rolledToNextYear := next.Sub(from) > oneShotStaleTargetWindow
					if age >= 0 && age <= oneShotStaleTargetWindow && rolledToNextYear {
						if age < oneShotMissedGraceWindow {
							return from, nil
						}
						return time.Time{}, fmt.Errorf("%w: target %s already passed; use delay_minutes for relative scheduling",
							ErrStaleOneShotSchedule, prev.Format(time.RFC3339))
					}
				}
			}
		}
		return next, nil
	}
	if intervalMinutes > 0 {
		return from.Add(time.Duration(intervalMinutes) * time.Minute), nil
	}
	return from.Add(time.Minute), nil
}

func previousFixedCalendarTarget(minute, hour, dom, month int, from time.Time) (time.Time, bool) {
	loc := from.Location()
	if loc == nil {
		loc = time.Local
	}
	for _, year := range []int{from.Year(), from.Year() - 1} {
		cand := time.Date(year, time.Month(month), dom, hour, minute, 0, 0, loc)
		if int(cand.Month()) != month || cand.Day() != dom {
			continue
		}
		if !cand.After(from) {
			return cand, true
		}
	}
	return time.Time{}, false
}

func firstWeekdayOfMonth(year int, month time.Month, weekday time.Weekday, hour, minute int, loc *time.Location) time.Time {
	first := time.Date(year, month, 1, hour, minute, 0, 0, loc)
	diff := (int(weekday) - int(first.Weekday()) + 7) % 7
	return first.AddDate(0, 0, diff)
}

func intsInRange(values []int, minVal, maxVal int) bool {
	if len(values) == 0 {
		return false
	}
	for _, v := range values {
		if v < minVal || v > maxVal {
			return false
		}
	}
	return true
}

type parsedCronFields struct {
	minute    int
	hasMinute bool
	hour      int
	hasHour   bool
	monthDays []int
	months    []int
	weekdays  []int
}

func parseCronFields(expr string) parsedCronFields {
	parts := strings.Fields(strings.TrimSpace(expr))
	if len(parts) < 5 {
		return parsedCronFields{}
	}
	parseSingle := func(tok string) (int, bool) {
		if tok == "*" || tok == "?" {
			return 0, false
		}
		v, err := strconv.Atoi(tok)
		if err != nil {
			return 0, false
		}
		return v, true
	}
	parseList := func(tok string) []int {
		if tok == "*" || tok == "?" {
			return nil
		}
		segs := strings.Split(tok, ",")
		out := make([]int, 0, len(segs))
		for _, s := range segs {
			if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				out = append(out, v)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}

	minV, hasMin := parseSingle(parts[0])
	hourV, hasHour := parseSingle(parts[1])
	return parsedCronFields{
		minute:    minV,
		hasMinute: hasMin,
		hour:      hourV,
		hasHour:   hasHour,
		monthDays: parseList(parts[2]),
		months:    parseList(parts[3]),
		weekdays:  parseList(parts[4]),
	}
}

func scheduleRuleDefinitionKey(rule *ScheduleRule) string {
	if rule == nil {
		return ""
	}
	cp := rule.Clone()
	cp.AnchorAt = 0
	sort.Ints(cp.Weekdays)
	sort.Ints(cp.MonthDays)
	sort.Ints(cp.Months)
	b, _ := json.Marshal(cp)
	return string(b)
}

// DescribeSchedule 生成人类可读的调度周期描述（供工具输出与展示共用）。
func DescribeSchedule(a *Automation) string {
	if a == nil {
		return ""
	}
	if a.ScheduleRule != nil {
		r := a.ScheduleRule
		if !a.Recurring && a.MaxRuns <= 1 && a.DelayMinutes > 0 {
			return fmt.Sprintf("in %d min", a.DelayMinutes)
		}
		if r.Interval == 1 {
			switch r.Unit {
			case UnitMinute:
				return "every 1 min"
			case UnitHourly:
				return "hourly"
			case UnitDaily:
				return fmt.Sprintf("daily at %02d:%02d", r.Hour, r.Minute)
			case UnitWeekly:
				return fmt.Sprintf("weekly at %02d:%02d", r.Hour, r.Minute)
			case UnitMonthly:
				return fmt.Sprintf("monthly at %02d:%02d", r.Hour, r.Minute)
			case UnitYearly:
				return fmt.Sprintf("yearly at %02d:%02d", r.Hour, r.Minute)
			}
		}
		return fmt.Sprintf("every %d %s", r.Interval, r.Unit)
	}
	if strings.TrimSpace(a.Cron) != "" {
		return "cron: " + strings.TrimSpace(a.Cron)
	}
	if a.Recurring && a.IntervalMinutes > 0 {
		return fmt.Sprintf("every %d min", a.IntervalMinutes)
	}
	if a.DelayMinutes > 0 {
		return fmt.Sprintf("in %d min", a.DelayMinutes)
	}
	if a.Recurring {
		return "recurring"
	}
	return "one-shot"
}

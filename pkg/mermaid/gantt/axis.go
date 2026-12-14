package gantt

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Time axis helpers: a port of the d3-time/d3-axis pieces ganttRenderer.js
// uses (d3.timeTicks with the default count of 10, d3.timeFormat for
// `axisFormat`, and d3's tick placement inside the grid).

const (
	durationSecond = 1000.0
	durationMinute = 60000.0
	durationHour   = 3600000.0
	durationDay    = 86400000.0
	durationWeek   = 604800000.0
	durationMonth  = 2592000000.0  // d3 uses 30 days for tick spacing
	durationYear   = 31536000000.0 // d3 uses 365 days for tick spacing
)

// tickInterval is one row of d3's tickIntervals table.
type tickInterval struct {
	unit string
	step int
	dur  float64
}

var tickIntervals = []tickInterval{
	{"ms", 1, 1}, {"ms", 5, 5}, {"ms", 15, 15}, {"ms", 30, 30},
	{"s", 1, durationSecond}, {"s", 5, 5 * durationSecond}, {"s", 15, 15 * durationSecond}, {"s", 30, 30 * durationSecond},
	{"m", 1, durationMinute}, {"m", 5, 5 * durationMinute}, {"m", 15, 15 * durationMinute}, {"m", 30, 30 * durationMinute},
	{"h", 1, durationHour}, {"h", 3, 3 * durationHour}, {"h", 6, 6 * durationHour}, {"h", 12, 12 * durationHour},
	{"d", 1, durationDay}, {"d", 2, 2 * durationDay},
	{"w", 1, durationWeek},
	{"M", 1, durationMonth}, {"M", 3, 3 * durationMonth},
	{"y", 1, durationYear},
}

// maxTicks bounds the tick count so a pathological domain or tickInterval
// cannot make us allocate forever (d3 lets mermaid hang instead).
const maxTicks = 5000

// timeTicks ports d3.timeTicks(start, stop, count == nil) — d3's default
// count is 10 for a scale without explicit ticks.
func timeTicks(start, stop time.Time) []time.Time {
	if !stop.After(start) {
		return []time.Time{start}
	}
	unit, step := chooseTickInterval(start, stop, 10)
	return generateTicks(start, stop, unit, step)
}

// chooseTickInterval ports tickInterval() from d3-time's ticker.
func chooseTickInterval(start, stop time.Time, count int) (string, int) {
	target := msDuration(stop.Sub(start)) / float64(count)
	// bisector(...).right: the first index whose duration is > target.
	i := sort.Search(len(tickIntervals), func(k int) bool { return tickIntervals[k].dur > target })
	switch {
	case i == len(tickIntervals):
		span := msDuration(stop.Sub(start)) / durationYear
		return "y", int(tickStep(0, span, count))
	case i == 0:
		return "ms", int(tickStep(msDuration(stop.Sub(start)), 0, count))
	}
	// d3 picks whichever neighbour is closer to the target duration in
	// relative terms:
	//   tickIntervals[target / prev < next / target ? i-1 : i]
	prev, next := tickIntervals[i-1], tickIntervals[i]
	if target/prev.dur < next.dur/target {
		return prev.unit, prev.step
	}
	return next.unit, next.step
}

// msDuration is d in milliseconds, the unit d3's tick intervals use.
func msDuration(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

// tickStep ports d3.tickStep.
func tickStep(start, stop float64, count int) float64 {
	step0 := math.Abs(stop-start) / math.Max(0, float64(count))
	step1 := math.Pow(10, math.Floor(math.Log10(step0)))
	error := step0 / step1
	switch {
	case error >= math.Sqrt(50):
		step1 *= 10
	case error >= math.Sqrt(10):
		step1 *= 5
	case error >= math.Sqrt(2):
		step1 *= 2
	}
	if step1 < 1 {
		step1 = 1
	}
	return step1
}

// generateTicks builds the tick list for a unit/step pair, keeping the ticks
// whose `field % step == 0`, like d3's interval.every(step). d3's intervals
// start at the first tick at or after the domain start (interval.ceil), so a
// domain that begins on a month or year boundary keeps that tick.
func generateTicks(start, stop time.Time, unit string, step int) []time.Time {
	return generateTicksFrom(start, stop, unit, step, time.Sunday)
}

// generateTicksFrom is generateTicks with a configurable first day of the week
// for "w" ticks (mermaid's `weekday` option).
func generateTicksFrom(start, stop time.Time, unit string, step int, weekStart time.Weekday) []time.Time {
	if step < 1 {
		step = 1
	}
	end := stop.Add(time.Millisecond) // d3 ranges over [start, stop + 1]
	var out []time.Time
	emit := func(t time.Time) bool {
		if len(out) >= maxTicks {
			return false
		}
		out = append(out, t)
		return true
	}
	switch unit {
	case "ms":
		ms := start.UnixMilli()
		align := int64(step)
		t := time.UnixMilli(ms - ms%align)
		for t.Before(start) {
			t = t.Add(time.Duration(step) * time.Millisecond)
		}
		for !t.After(end) {
			if !emit(t) {
				return out
			}
			t = t.Add(time.Duration(step) * time.Millisecond)
		}
		return out
	case "s", "m", "h":
		var floorDur time.Duration
		var field func(time.Time) int
		switch unit {
		case "s":
			floorDur, field = time.Second, func(t time.Time) int { return t.Second() }
		case "m":
			floorDur, field = time.Minute, func(t time.Time) int { return t.Minute() }
		default:
			floorDur, field = time.Hour, func(t time.Time) int { return t.Hour() }
		}
		t := start.Truncate(floorDur)
		if t.Before(start) {
			t = t.Add(floorDur)
		}
		for !t.After(end) {
			if field(t)%step == 0 && !emit(t) {
				return out
			}
			t = t.Add(floorDur)
		}
		return out
	case "d":
		t := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
		if t.Before(start) {
			t = t.AddDate(0, 0, 1)
		}
		for !t.After(end) {
			if (t.Day()-1)%step == 0 && !emit(t) {
				return out
			}
			t = t.AddDate(0, 0, 1)
		}
		return out
	case "w":
		t := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
		shift := (int(t.Weekday()) - int(weekStart) + 7) % 7
		t = t.AddDate(0, 0, -shift)
		if t.Before(start) {
			t = t.AddDate(0, 0, 7)
		}
		for !t.After(end) {
			if weeksSinceEpoch(t, weekStart)%step == 0 && !emit(t) {
				return out
			}
			t = t.AddDate(0, 0, 7)
		}
		return out
	case "M":
		t := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, start.Location())
		if t.Before(start) {
			t = t.AddDate(0, 1, 0)
		}
		for !t.After(end) {
			if int(t.Month()-1)%step == 0 && !emit(t) {
				return out
			}
			t = t.AddDate(0, 1, 0)
		}
		return out
	default: // "y"
		t := time.Date(start.Year(), 1, 1, 0, 0, 0, 0, start.Location())
		if t.Before(start) {
			t = t.AddDate(1, 0, 0)
		}
		for !t.After(end) {
			if t.Year()%step == 0 && !emit(t) {
				return out
			}
			t = t.AddDate(1, 0, 0)
		}
		return out
	}
}

// weeksSinceEpoch counts whole weeks from 1970-01-04 (a Sunday) using the
// configured first day of the week.
func weeksSinceEpoch(t time.Time, weekStart time.Weekday) int {
	epoch := time.Date(1970, 1, 4, 0, 0, 0, 0, t.Location())
	epoch = epoch.AddDate(0, 0, int(weekStart))
	return int(t.Sub(epoch).Hours() / 24 / 7)
}

// --- d3.timeFormat --------------------------------------------------------

// formatAxisTime renders t with a d3 time format such as "%Y-%m-%d".
func formatAxisTime(t time.Time, layout string) string {
	var b strings.Builder
	for i := 0; i < len(layout); i++ {
		if layout[i] != '%' || i == len(layout)-1 {
			b.WriteByte(layout[i])
			continue
		}
		j := i + 1
		pad := byte(0) // '-' means "no padding"
		if layout[j] == '-' && j+1 < len(layout) {
			pad = '-'
			j++
		}
		c := layout[j]
		i = j
		switch c {
		case '%':
			b.WriteByte('%')
		case 'Y':
			b.WriteString(strconv.Itoa(t.Year()))
		case 'y':
			b.WriteString(pad2(t.Year() % 100))
		case 'm':
			b.WriteString(noPad(int(t.Month()), 2, pad))
		case 'd':
			b.WriteString(noPad(t.Day(), 2, pad))
		case 'e':
			b.WriteString(pad3Space(t.Day(), 2))
		case 'H':
			b.WriteString(noPad(t.Hour(), 2, pad))
		case 'I':
			b.WriteString(noPad(hour12(t), 2, pad))
		case 'M':
			b.WriteString(noPad(t.Minute(), 2, pad))
		case 'S':
			b.WriteString(noPad(t.Second(), 2, pad))
		case 'L':
			b.WriteString(pad3(t.Nanosecond() / 1e6))
		case 'p':
			if t.Hour() < 12 {
				b.WriteString("AM")
			} else {
				b.WriteString("PM")
			}
		case 'P':
			if t.Hour() < 12 {
				b.WriteString("am")
			} else {
				b.WriteString("pm")
			}
		case 'a':
			b.WriteString(weekdayNamesShort[int(t.Weekday())])
		case 'A':
			b.WriteString(weekdayNamesLong[int(t.Weekday())])
		case 'b':
			b.WriteString(monthNamesShort[int(t.Month())-1])
		case 'B':
			b.WriteString(monthNamesLong[int(t.Month())-1])
		case 'j':
			b.WriteString(pad3(t.YearDay()))
		case 'w':
			b.WriteString(strconv.Itoa(int(t.Weekday())))
		case 'u':
			wd := int(t.Weekday())
			if wd == 0 {
				wd = 7
			}
			b.WriteString(strconv.Itoa(wd))
		case 'U':
			b.WriteString(pad2(weekNumber(t, time.Sunday)))
		case 'W':
			b.WriteString(pad2(weekNumber(t, time.Monday)))
		case 'V':
			_, w := t.ISOWeek()
			b.WriteString(pad2(w))
		case 'G':
			y, _ := t.ISOWeek()
			b.WriteString(strconv.Itoa(y))
		case 'g':
			y, _ := t.ISOWeek()
			b.WriteString(pad2(y % 100))
		case 'Q':
			b.WriteString(strconv.FormatInt(t.UnixMilli(), 10))
		case 'q':
			b.WriteString(strconv.Itoa((int(t.Month())-1)/3 + 1))
		case 'x':
			b.WriteString(t.Format("01/02/2006"))
		case 'X':
			b.WriteString(t.Format("15:04:05"))
		case 'c':
			b.WriteString(t.Format("Mon Jan 02 2006 15:04:05"))
		case 'Z':
			b.WriteString(t.Format("-07:00"))
		default:
			// Unknown directive: d3 leaves it alone, so do we.
			b.WriteByte('%')
			if pad == '-' {
				b.WriteByte('-')
			}
			b.WriteByte(c)
		}
	}
	return b.String()
}

func noPad(v, width int, pad byte) string {
	s := strconv.Itoa(v)
	if pad == '-' {
		return s
	}
	for len(s) < width {
		s = "0" + s
	}
	return s
}

func pad3Space(v, width int) string {
	s := strconv.Itoa(v)
	for len(s) < width {
		s = " " + s
	}
	return s
}

func weekNumber(t time.Time, start time.Weekday) int {
	yday := t.YearDay() - 1
	wday := (int(t.Weekday()) - int(start) + 7) % 7
	return (yday + 7 - wday) / 7
}

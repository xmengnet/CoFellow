package gantt

import (
	"testing"
	"time"
)

func local(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.Local)
}

func tickStrings(ticks []time.Time) []string {
	out := make([]string, len(ticks))
	for i, t := range ticks {
		out[i] = t.Format("2006-01-02 15:04")
	}
	return out
}

// TestTimeTicks_D3Vectors pins the tick generation to d3-time@3.1.0's output
// for the same domains (verified with node against d3.timeTicks(start, stop,
// 10), the default count of a scaleTime axis).
func TestTimeTicks_D3Vectors(t *testing.T) {
	cases := []struct {
		name       string
		start, end time.Time
		want       []string
	}{
		{
			// 60 days: weekly ticks that start on a Sunday.
			name:  "weekly",
			start: local(2014, 1, 1, 0, 0),
			end:   local(2014, 3, 2, 0, 0),
			want: []string{
				"2014-01-05 00:00", "2014-01-12 00:00", "2014-01-19 00:00", "2014-01-26 00:00",
				"2014-02-02 00:00", "2014-02-09 00:00", "2014-02-16 00:00", "2014-02-23 00:00",
				"2014-03-02 00:00",
			},
		},
		{
			// A whole year: monthly ticks, including the first of January
			// because the domain starts on it.
			name:  "monthly",
			start: local(2014, 1, 1, 0, 0),
			end:   local(2014, 12, 31, 0, 0),
			want: []string{
				"2014-01-01 00:00", "2014-02-01 00:00", "2014-03-01 00:00", "2014-04-01 00:00",
				"2014-05-01 00:00", "2014-06-01 00:00", "2014-07-01 00:00", "2014-08-01 00:00",
				"2014-09-01 00:00", "2014-10-01 00:00", "2014-11-01 00:00", "2014-12-01 00:00",
			},
		},
		{
			// One month: every second day, starting on the 1st.
			name:  "every second day",
			start: local(2014, 1, 1, 0, 0),
			end:   local(2014, 1, 31, 0, 0),
			want: []string{
				"2014-01-01 00:00", "2014-01-03 00:00", "2014-01-05 00:00", "2014-01-07 00:00",
				"2014-01-09 00:00", "2014-01-11 00:00", "2014-01-13 00:00", "2014-01-15 00:00",
				"2014-01-17 00:00", "2014-01-19 00:00", "2014-01-21 00:00", "2014-01-23 00:00",
				"2014-01-25 00:00", "2014-01-27 00:00", "2014-01-29 00:00", "2014-01-31 00:00",
			},
		},
		{
			name:  "weeks from a Monday",
			start: local(2014, 1, 6, 0, 0),
			end:   local(2014, 2, 25, 0, 0),
			want: []string{
				"2014-01-12 00:00", "2014-01-19 00:00", "2014-01-26 00:00", "2014-02-02 00:00",
				"2014-02-09 00:00", "2014-02-16 00:00", "2014-02-23 00:00",
			},
		},
		{
			name:  "years",
			start: local(2020, 1, 1, 0, 0),
			end:   local(2026, 12, 14, 0, 0),
			want: []string{
				"2020-01-01 00:00", "2021-01-01 00:00", "2022-01-01 00:00", "2023-01-01 00:00",
				"2024-01-01 00:00", "2025-01-01 00:00", "2026-01-01 00:00",
			},
		},
		{
			name:  "three hourly",
			start: local(2014, 1, 1, 0, 0),
			end:   local(2014, 1, 2, 0, 0),
			want: []string{
				"2014-01-01 00:00", "2014-01-01 03:00", "2014-01-01 06:00", "2014-01-01 09:00",
				"2014-01-01 12:00", "2014-01-01 15:00", "2014-01-01 18:00", "2014-01-01 21:00",
				"2014-01-02 00:00",
			},
		},
		{
			name:  "every second day from an odd day",
			start: local(2014, 1, 5, 0, 0),
			end:   local(2014, 1, 20, 0, 0),
			want: []string{
				"2014-01-05 00:00", "2014-01-07 00:00", "2014-01-09 00:00", "2014-01-11 00:00",
				"2014-01-13 00:00", "2014-01-15 00:00", "2014-01-17 00:00", "2014-01-19 00:00",
			},
		},
	}
	for _, c := range cases {
		got := tickStrings(timeTicks(c.start, c.end))
		if len(got) != len(c.want) {
			t.Errorf("%s: got %d ticks %v, want %d", c.name, len(got), got, len(c.want))
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: tick %d = %s, want %s", c.name, i, got[i], c.want[i])
			}
		}
	}
}

func TestTimeTicks_Degenerate(t *testing.T) {
	a := local(2014, 1, 1, 0, 0)
	if got := timeTicks(a, a); len(got) != 1 || !got[0].Equal(a) {
		t.Errorf("degenerate domain = %v", got)
	}
	if got := timeTicks(a, a.Add(-time.Hour)); len(got) != 1 {
		t.Errorf("reversed domain = %v", got)
	}
}

func TestParseTickInterval(t *testing.T) {
	cases := map[string]struct {
		unit string
		step int
		ok   bool
	}{
		"1day":           {"d", 1, true},
		"2week":          {"w", 2, true},
		"3month":         {"M", 3, true},
		"15minute":       {"m", 15, true},
		"30second":       {"s", 30, true},
		"250millisecond": {"ms", 250, true},
		"1hour":          {"h", 1, true},
		"":               {"", 0, false},
		"0day":           {"", 0, false},
		"1week2day":      {"", 0, false},
		"day":            {"", 0, false},
	}
	for in, want := range cases {
		unit, step, ok := parseTickInterval(in)
		if ok != want.ok || unit != want.unit || step != want.step {
			t.Errorf("parseTickInterval(%q) = (%q,%d,%v), want (%q,%d,%v)", in, unit, step, ok, want.unit, want.step, want.ok)
		}
	}
}

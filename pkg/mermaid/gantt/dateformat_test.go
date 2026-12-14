package gantt

import (
	"testing"
	"time"
)

func TestParseDayjs_Formats(t *testing.T) {
	cases := []struct {
		format string
		in     string
		want   string // "2006-01-02 15:04:05.000"
	}{
		{"YYYY-MM-DD", "2014-01-09", "2014-01-09 00:00:00.000"},
		{"YYYY-MM-DD HH:mm", "2014-01-09 13:45", "2014-01-09 13:45:00.000"},
		{"DD/MM/YYYY", "09/01/2014", "2014-01-09 00:00:00.000"},
		{"MM-DD", "01-09", "0000-01-09 00:00:00.000"}, // year defaults to today's
		{"YYYYMMDD", "20140109", "2014-01-09 00:00:00.000"},
		{"MMMM D, YYYY", "January 9, 2014", "2014-01-09 00:00:00.000"},
		{"MMM D YYYY", "Jan 9 2014", "2014-01-09 00:00:00.000"},
		{"YYYY-MM-DDTHH:mm:ss", "2014-01-09T08:00:00", "2014-01-09 08:00:00.000"},
		{"YYYY-MM-DD HH:mm:ss.SSS", "2014-01-09 08:00:01.250", "2014-01-09 08:00:01.250"},
		{"hh:mm A", "12:30 PM", ""},
	}
	for _, c := range cases {
		got, ok := parseDayjs(c.in, c.format)
		if !ok {
			t.Errorf("parseDayjs(%q, %q) failed", c.in, c.format)
			continue
		}
		if c.want == "" {
			// The 12 hour clock case depends on today's date.
			if got.Hour() != 12 || got.Minute() != 30 {
				t.Errorf("parseDayjs(%q, %q) = %v", c.in, c.format, got)
			}
			continue
		}
		if c.format == "MM-DD" {
			if got.Month() != time.January || got.Day() != 9 {
				t.Errorf("parseDayjs(%q, %q) = %v", c.in, c.format, got)
			}
			continue
		}
		if got.Format("2006-01-02 15:04:05.000") != c.want {
			t.Errorf("parseDayjs(%q, %q) = %v, want %s", c.in, c.format, got, c.want)
		}
	}
}

func TestParseDayjs_Strict(t *testing.T) {
	bad := []struct{ format, in string }{
		{"YYYY-MM-DD", "2014-01-09extra"},
		{"YYYY-MM-DD", "not-a-date"},
		{"YYYY-MM-DD", "2014-02-30"},
		{"YYYY-MM-DD", "2014-13-01"},
		{"YYYY-MM-DD", ""},
		{"MM/DD/YYYY", "2014-01-09"},
	}
	for _, c := range bad {
		if got, ok := parseDayjs(c.in, c.format); ok {
			t.Errorf("parseDayjs(%q, %q) should fail, got %v", c.in, c.format, got)
		}
	}
}

func TestParseDayjs_UnixTimestamps(t *testing.T) {
	got, ok := parseDayjs("1389225600", "X")
	if !ok {
		t.Fatal("X format failed")
	}
	if got.Unix() != 1389225600 {
		t.Errorf("unix seconds = %d", got.Unix())
	}
	got, ok = parseDayjs("1389225600123", "x")
	if !ok || got.UnixMilli() != 1389225600123 {
		t.Errorf("unix millis = %v (%v)", got, ok)
	}
}

func TestFormatDayjs_MatchesInput(t *testing.T) {
	tm := time.Date(2014, 1, 9, 13, 45, 6, 0, time.Local)
	cases := map[string]string{
		"YYYY-MM-DD":       "2014-01-09",
		"YYYY-MM-DD HH:mm": "2014-01-09 13:45",
		"DD/MM/YYYY":       "09/01/2014",
		"MMMM D, YYYY":     "January 9, 2014",
		"MMM D":            "Jan 9",
		"dddd":             "Thursday",
		"ddd":              "Thu",
		"Do":               "9th",
		"A hh:mm":          "PM 01:45",
	}
	for format, want := range cases {
		if got := formatDayjs(tm, format); got != want {
			t.Errorf("formatDayjs(%q) = %q, want %q", format, got, want)
		}
	}
}

func TestFormatAxisTime_D3Directives(t *testing.T) {
	tm := time.Date(2014, 1, 9, 13, 5, 6, 0, time.Local)
	cases := map[string]string{
		"%Y-%m-%d": "2014-01-09",
		"%d/%m":    "09/01",
		"%d":       "09",
		"%-d.%-m":  "9.1",
		"%e %b":    " 9 Jan",
		"%B":       "January",
		"%a %A":    "Thu Thursday",
		"%H:%M:%S": "13:05:06",
		"%I%p":     "01PM",
		"%j":       "009",
		"%q":       "1",
		"100%%":    "100%",
		"literal":  "literal",
		"%Y/%m/%d": "2014/01/09",
	}
	for layout, want := range cases {
		if got := formatAxisTime(tm, layout); got != want {
			t.Errorf("formatAxisTime(%q) = %q, want %q", layout, got, want)
		}
	}
}

func TestDurationParsing(t *testing.T) {
	cases := map[string]struct {
		value float64
		unit  string
		ok    bool
	}{
		"3d":    {3, "d", true},
		"24h":   {24, "h", true},
		"2w":    {2, "w", true},
		"1M":    {1, "M", true},
		"1y":    {1, "y", true},
		"30m":   {30, "m", true},
		"10s":   {10, "s", true},
		"250ms": {250, "ms", true},
		"1.5d":  {1.5, "d", true},
		"3days": {0, "", false},
		"d":     {0, "", false},
		"":      {0, "", false},
	}
	for in, want := range cases {
		value, unit, ok := parseDuration(in)
		if ok != want.ok || unit != want.unit || value != want.value {
			t.Errorf("parseDuration(%q) = (%v,%q,%v), want (%v,%q,%v)", in, value, unit, ok, want.value, want.unit, want.ok)
		}
	}
}

func TestAddDuration(t *testing.T) {
	base := time.Date(2014, 1, 31, 0, 0, 0, 0, time.Local)
	cases := []struct {
		value float64
		unit  string
		want  string
	}{
		{1, "M", "2014-02-28 00:00"},
		{1, "y", "2015-01-31 00:00"},
		{1, "w", "2014-02-07 00:00"},
		{1, "d", "2014-02-01 00:00"},
		{12, "h", "2014-01-31 12:00"},
		{30, "m", "2014-01-31 00:30"},
		{15, "s", "2014-01-31 00:00"},
	}
	for _, c := range cases {
		if got := addDuration(base, c.value, c.unit).Format("2006-01-02 15:04"); got != c.want {
			t.Errorf("addDuration(%v%s) = %s, want %s", c.value, c.unit, got, c.want)
		}
	}
}

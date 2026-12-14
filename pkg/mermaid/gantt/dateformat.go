package gantt

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// This file ports the dayjs format handling ganttDb.js relies on: a strict
// parse of `dateFormat` (dayjs customParseFormat, strict mode) and a matching
// formatter, which `excludes` needs to compare calendar days.
//
// Supported tokens: YYYY YY MMMM MMM MM M DD D Do DDD DDDD dddd ddd dd d HH H
// hh h mm m ss s SSS A a X x Z ZZ Q W WW. Everything else is literal text,
// exactly like dayjs.

// dayjsTokens is sorted longest first so the scanner is greedy.
var dayjsTokens = func() []string {
	toks := []string{
		"YYYY", "YY", "MMMM", "MMM", "MM", "M",
		"DDDD", "DDD", "DD", "Do", "D",
		"dddd", "ddd", "dd", "d",
		"HH", "H", "hh", "h", "mm", "m", "ss", "s", "SSS",
		"A", "a", "X", "x", "ZZ", "Z", "Q", "WW", "W",
	}
	sort.SliceStable(toks, func(i, j int) bool { return len(toks[i]) > len(toks[j]) })
	return toks
}()

// fmtToken is either a literal run or a recognised dayjs token.
type fmtToken struct {
	tok string // "" when Lit is a literal
	lit string
}

// tokenizeFormat splits a dayjs format string into tokens.
func tokenizeFormat(format string) []fmtToken {
	var out []fmtToken
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			out = append(out, fmtToken{lit: lit.String()})
			lit.Reset()
		}
	}
	for i := 0; i < len(format); {
		matched := ""
		for _, t := range dayjsTokens {
			if strings.HasPrefix(format[i:], t) {
				matched = t
				break
			}
		}
		if matched == "" {
			lit.WriteByte(format[i])
			i++
			continue
		}
		flush()
		out = append(out, fmtToken{tok: matched})
		i += len(matched)
	}
	flush()
	return out
}

var monthNamesLong = []string{
	"January", "February", "March", "April", "May", "June",
	"July", "August", "September", "October", "November", "December",
}

var monthNamesShort = []string{
	"Jan", "Feb", "Mar", "Apr", "May", "Jun",
	"Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
}

var weekdayNamesLong = []string{
	"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday",
}

var weekdayNamesShort = []string{
	"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat",
}

// parseDayjs parses s strictly with a dayjs format string. ok is false when s
// does not match the format exactly.
func parseDayjs(s, format string) (time.Time, bool) {
	p := &dayjsParser{s: s, now: time.Now()}
	if !p.scan(tokenizeFormat(strings.TrimSpace(format))) {
		return time.Time{}, false
	}
	if p.pos != len(s) {
		return time.Time{}, false
	}
	return p.build()
}

type dayjsParser struct {
	s   string
	pos int
	now time.Time

	year, month, day          int
	hour, minute, second      int
	millis                    int
	hasYear, hasMonth, hasDay bool
	hasTime                   bool
	h12                       bool
	pm                        bool
}

func (p *dayjsParser) scan(tokens []fmtToken) bool {
	for _, t := range tokens {
		if t.tok == "" {
			if !strings.HasPrefix(p.s[p.pos:], t.lit) {
				return false
			}
			p.pos += len(t.lit)
			continue
		}
		if !p.scanToken(t.tok) {
			return false
		}
	}
	return true
}

func (p *dayjsParser) scanToken(tok string) bool {
	switch tok {
	case "YYYY":
		v, ok := p.digits(4, 4)
		if !ok {
			return false
		}
		p.year, p.hasYear = v, true
	case "YY":
		v, ok := p.digits(2, 2)
		if !ok {
			return false
		}
		if v < 69 {
			v += 2000
		} else {
			v += 1900
		}
		p.year, p.hasYear = v, true
	case "M", "MM":
		v, ok := p.digits(1, 2)
		if !ok {
			return false
		}
		p.month, p.hasMonth = v, true
	case "MMM":
		v, ok := p.name(monthNamesShort)
		if !ok {
			return false
		}
		p.month, p.hasMonth = v+1, true
	case "MMMM":
		v, ok := p.name(monthNamesLong)
		if !ok {
			return false
		}
		p.month, p.hasMonth = v+1, true
	case "D", "DD":
		v, ok := p.digits(1, 2)
		if !ok {
			return false
		}
		p.day, p.hasDay = v, true
	case "Do":
		v, ok := p.digits(1, 2)
		if !ok {
			return false
		}
		p.day, p.hasDay = v, true
		for _, suf := range []string{"st", "nd", "rd", "th"} {
			if strings.HasPrefix(p.s[p.pos:], suf) {
				p.pos += 2
				return true
			}
		}
		return false
	case "DDD", "DDDD":
		v, ok := p.digits(1, 3)
		if !ok {
			return false
		}
		_ = v // day of year is not needed for gantt dates
	case "d", "dd", "ddd", "dddd":
		if !p.weekday() {
			return false
		}
	case "H", "HH":
		v, ok := p.digits(1, 2)
		if !ok {
			return false
		}
		p.hour, p.hasTime = v, true
	case "h", "hh":
		v, ok := p.digits(1, 2)
		if !ok {
			return false
		}
		p.hour, p.hasTime, p.h12 = v, true, true
	case "m", "mm":
		v, ok := p.digits(1, 2)
		if !ok {
			return false
		}
		p.minute, p.hasTime = v, true
	case "s", "ss":
		v, ok := p.digits(1, 2)
		if !ok {
			return false
		}
		p.second, p.hasTime = v, true
	case "SSS":
		v, ok := p.digits(1, 3)
		if !ok {
			return false
		}
		p.millis, p.hasTime = v, true
	case "A", "a":
		rest := strings.ToUpper(p.s[p.pos:])
		switch {
		case strings.HasPrefix(rest, "AM"):
			p.pm = false
			p.pos += 2
		case strings.HasPrefix(rest, "PM"):
			p.pm = true
			p.pos += 2
		default:
			return false
		}
	case "X", "x":
		v, ok := p.digits(1, 19)
		if !ok {
			return false
		}
		var t time.Time
		if tok == "X" {
			t = time.Unix(int64(v), 0)
		} else {
			t = time.UnixMilli(int64(v))
		}
		t = t.In(time.Local)
		p.year, p.hasYear = t.Year(), true
		p.month, p.hasMonth = int(t.Month()), true
		p.day, p.hasDay = t.Day(), true
		p.hour, p.minute, p.second = t.Hour(), t.Minute(), t.Second()
		p.millis, p.hasTime = t.Nanosecond()/1e6, true
	case "Z", "ZZ":
		return p.offset()
	case "Q":
		v, ok := p.digits(1, 1)
		if !ok {
			return false
		}
		if v < 1 || v > 4 {
			return false
		}
		p.month, p.hasMonth = (v-1)*3+1, true
	case "W", "WW":
		if _, ok := p.digits(1, 2); !ok {
			return false
		}
	default:
		return false
	}
	return true
}

func (p *dayjsParser) digits(min, max int) (int, bool) {
	start := p.pos
	for p.pos < len(p.s) && p.pos-start < max && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
		p.pos++
	}
	if p.pos-start < min {
		return 0, false
	}
	v, err := strconv.Atoi(p.s[start:p.pos])
	if err != nil {
		return 0, false
	}
	return v, true
}

func (p *dayjsParser) name(names []string) (int, bool) {
	best, bestLen := -1, 0
	for i, n := range names {
		if len(n) > bestLen && strings.HasPrefix(strings.ToLower(p.s[p.pos:]), strings.ToLower(n)) {
			best, bestLen = i, len(n)
		}
	}
	if best < 0 {
		return 0, false
	}
	p.pos += bestLen
	return best, true
}

func (p *dayjsParser) weekday() bool {
	if _, ok := p.name(weekdayNamesLong); ok {
		return true
	}
	_, ok := p.name(weekdayNamesShort)
	return ok
}

func (p *dayjsParser) offset() bool {
	if p.pos < len(p.s) && (p.s[p.pos] == 'Z' || p.s[p.pos] == 'z') {
		p.pos++
		return true
	}
	if p.pos >= len(p.s) || (p.s[p.pos] != '+' && p.s[p.pos] != '-') {
		return false
	}
	p.pos++
	for i := 0; i < 4 && p.pos < len(p.s); i++ {
		c := p.s[p.pos]
		if c == ':' {
			p.pos++
			i--
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
		p.pos++
	}
	return true
}

func (p *dayjsParser) build() (time.Time, bool) {
	year, month, day := p.year, p.month, p.day
	if !p.hasYear {
		year = p.now.Year()
	}
	if !p.hasMonth {
		month = 1
	}
	if !p.hasDay {
		day = 1
	}
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour := p.hour
	if p.pm && hour < 12 {
		hour += 12
	}
	if p.h12 && !p.pm && hour == 12 {
		hour = 0
	}
	if hour < 0 || hour > 23 || p.minute < 0 || p.minute > 59 || p.second < 0 || p.second > 59 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, p.minute, p.second, p.millis*int(time.Millisecond), time.Local)
	if t.Day() != day || int(t.Month()) != month || t.Year() != year {
		return time.Time{}, false // e.g. 2014-02-30
	}
	return t, true
}

// formatDayjs renders t with a dayjs format string.
func formatDayjs(t time.Time, format string) string {
	var b strings.Builder
	for _, tok := range tokenizeFormat(format) {
		if tok.tok == "" {
			b.WriteString(tok.lit)
			continue
		}
		switch tok.tok {
		case "YYYY":
			b.WriteString(strconv.Itoa(t.Year()))
		case "YY":
			b.WriteString(pad2(t.Year() % 100))
		case "M":
			b.WriteString(strconv.Itoa(int(t.Month())))
		case "MM":
			b.WriteString(pad2(int(t.Month())))
		case "MMM":
			b.WriteString(monthNamesShort[int(t.Month())-1])
		case "MMMM":
			b.WriteString(monthNamesLong[int(t.Month())-1])
		case "D":
			b.WriteString(strconv.Itoa(t.Day()))
		case "DD":
			b.WriteString(pad2(t.Day()))
		case "Do":
			b.WriteString(strconv.Itoa(t.Day()) + ordinal(t.Day()))
		case "DDD":
			b.WriteString(strconv.Itoa(t.YearDay()))
		case "DDDD":
			b.WriteString(pad3(t.YearDay()))
		case "d":
			b.WriteString(strconv.Itoa(int(t.Weekday())))
		case "dd":
			b.WriteString(weekdayNamesShort[int(t.Weekday())][:2])
		case "ddd":
			b.WriteString(weekdayNamesShort[int(t.Weekday())])
		case "dddd":
			b.WriteString(weekdayNamesLong[int(t.Weekday())])
		case "H":
			b.WriteString(strconv.Itoa(t.Hour()))
		case "HH":
			b.WriteString(pad2(t.Hour()))
		case "h":
			b.WriteString(strconv.Itoa(hour12(t)))
		case "hh":
			b.WriteString(pad2(hour12(t)))
		case "m":
			b.WriteString(strconv.Itoa(t.Minute()))
		case "mm":
			b.WriteString(pad2(t.Minute()))
		case "s":
			b.WriteString(strconv.Itoa(t.Second()))
		case "ss":
			b.WriteString(pad2(t.Second()))
		case "SSS":
			b.WriteString(pad3(t.Nanosecond() / 1e6))
		case "A":
			if t.Hour() < 12 {
				b.WriteString("AM")
			} else {
				b.WriteString("PM")
			}
		case "a":
			if t.Hour() < 12 {
				b.WriteString("am")
			} else {
				b.WriteString("pm")
			}
		case "X":
			b.WriteString(strconv.FormatInt(t.Unix(), 10))
		case "x":
			b.WriteString(strconv.FormatInt(t.UnixMilli(), 10))
		case "Z":
			b.WriteString(t.Format("-07:00"))
		case "ZZ":
			b.WriteString(t.Format("-0700"))
		case "Q":
			b.WriteString(strconv.Itoa((int(t.Month())-1)/3 + 1))
		case "W":
			_, w := t.ISOWeek()
			b.WriteString(strconv.Itoa(w))
		case "WW":
			_, w := t.ISOWeek()
			b.WriteString(pad2(w))
		default:
			b.WriteString(tok.tok)
		}
	}
	return b.String()
}

func pad2(v int) string {
	if v < 10 && v >= 0 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}

func pad3(v int) string {
	s := strconv.Itoa(v)
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}

func hour12(t time.Time) int {
	h := t.Hour() % 12
	if h == 0 {
		h = 12
	}
	return h
}

func ordinal(d int) string {
	switch {
	case d%10 == 1 && d%100 != 11:
		return "st"
	case d%10 == 2 && d%100 != 12:
		return "nd"
	case d%10 == 3 && d%100 != 13:
		return "rd"
	default:
		return "th"
	}
}

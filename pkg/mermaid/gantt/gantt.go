// Package gantt parses and draws Mermaid Gantt charts.
//
// The parser follows mermaid@12.4.1's `gantt.jison` grammar and `ganttDb.js`
// task compilation:
//
//	gantt
//	  title       <text>
//	  dateFormat  YYYY-MM-DD
//	  axisFormat  %Y-%m-%d
//	  tickInterval 1week
//	  excludes    weekends
//	  includes    2014-01-08
//	  todayMarker off
//	  weekday     monday
//	  weekend     saturday
//	  topAxis
//	  displayMode compact
//	  section <name>
//	  Task text :[tags,] [id,] <start>, <end|duration>
//
// Task data is decoded exactly like `parseData`/`compileData`: leading tags
// (active, done, crit, milestone, vert) are stripped, then one, two or three
// comma separated fields are read (end-only, start+end, id+start+end). The
// start accepts a formatted date, a duration (relative to the previous task),
// `after <ids>` (latest end) and `until <ids>` is accepted for the end.
// Durations are `5d`, `24h`, `2w`, `3M`, `1y`, `30m`, `10s`, `250ms`.
//
// The renderer ports `ganttRenderer.js` with mermaid's classic look: section
// bands and titles, striped task bars with 3px rounded corners (milestones are
// diamonds), the vertical time grid with d3-generated ticks, the today line
// and the title. Mermaid draws the time axis along the bottom edge and adds a
// second one on top when `topAxis` is set; CoFellow draws both by default
// because a top timeline is what readers expect from a Gantt chart, and
// `topAxis false` turns the top one off. Colours come from mermaid's default
// and dark themes.
//
// `displayMode compact` packs non-overlapping tasks of one section onto shared
// rows (ganttRenderer.getMaxIntersections); without it every task owns a row.
//
// Known gaps (documented instead of silently dropped):
//   - `click ... href/call` statements are parsed into Diagram.Links and mark
//     the bar with the `clickable` class, but the SVG stays inert: nothing
//     wraps a task in an <a> element.
//   - a task whose start cannot be resolved (a cyclic or unknown `after`
//     reference) is reported as a parse error instead of being drawn without
//     dates, which is what mermaid does after ten compile passes.
//   - fractional `M`/`y` durations are truncated to whole months/years, as
//     dayjs does.
package gantt

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultWidth is the diagram width when Diagram.Width is unset. Mermaid uses
// the width of the container element, which a library does not have.
const DefaultWidth = 1000.0

// Task is one compiled Gantt bar.
type Task struct {
	ID      string
	Text    string
	Section string

	Start time.Time
	End   time.Time
	// RenderEnd is the end the bar is drawn with when `excludes` pushed the
	// real end to the right; zero when no day was excluded.
	RenderEnd    time.Time
	HasRenderEnd bool
	// ManualEnd is true when the end was written as YYYY-MM-DD, which
	// disables the `excludes` extension (ganttDb.checkTaskDates).
	ManualEnd bool

	Active    bool
	Done      bool
	Crit      bool
	Milestone bool
	Vert      bool

	// Order is the row the bar is drawn on; vertical markers get -1.
	Order   int
	Classes []string
	Link    string
}

// Diagram is a parsed Gantt chart.
type Diagram struct {
	Title    string
	AccTitle string
	AccDescr string

	DateFormat   string
	AxisFormat   string
	TickInterval string
	TodayMarker  string

	Includes []string
	Excludes []string

	Weekday           string
	Weekend           string
	InclusiveEndDates bool
	TopAxis           bool
	DisplayMode       string

	Sections []string
	Tasks    []*Task
	Links    map[string]string

	// Width is the diagram width in pixels; 0 means DefaultWidth.
	Width float64
	// Now is "today" for the today line and for unresolvable `after` dates;
	// the zero value means time.Now().
	Now time.Time
}

// now returns the reference date.
func (d *Diagram) now() time.Time {
	if d.Now.IsZero() {
		return time.Now()
	}
	return d.Now
}

// today returns midnight of the reference date, like ganttDb's
// `today.setHours(0, 0, 0, 0)`.
func (d *Diagram) today() time.Time {
	n := d.now()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.Local)
}

var durationRe = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)([Mdhmswy]|ms)$`)

// rawTask is a task before its dates are resolved.
type rawTask struct {
	id, text, section string
	line              int

	startDate string // "" when the start is the previous task's end
	prevID    string // id of the previous task, for startDate == ""
	endData   string

	active, done, crit, milestone, vert bool

	order int

	processed    bool
	start, end   time.Time
	manualEnd    bool
	renderEnd    time.Time
	hasRenderEnd bool

	link string
	err  error
}

type parseState struct {
	d       *Diagram
	raw     []*rawTask
	byID    map[string]int
	section string
	lastID  string
	taskCnt int
	lastOrd int
}

// Parse reads a Mermaid Gantt chart. Every error carries the 1-based line it
// came from.
func Parse(src string) (*Diagram, error) {
	st := &parseState{
		d: &Diagram{
			Weekday: "sunday",
			Weekend: "saturday",
			TopAxis: false,
			Links:   map[string]string{},
		},
		byID: map[string]int{},
	}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")

	i := skipFrontMatter(lines, 0)
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i >= len(lines) {
		return nil, fmt.Errorf("gantt: line 1: expected %q keyword", "gantt")
	}
	head := strings.TrimSpace(lines[i])
	kw, rest := cutWord(head)
	if !strings.EqualFold(kw, "gantt") {
		return nil, fmt.Errorf("gantt: line %d: expected %q keyword, got %q", i+1, "gantt", head)
	}
	if rest != "" {
		if err := st.statement(rest, i+1); err != nil {
			return nil, err
		}
	}

	for i++; i < len(lines); i++ {
		line := lines[i]
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "%%{") {
			// Multi-line directive: skip to the closing `}%%`.
			for i < len(lines) && !strings.Contains(lines[i], "}%%") {
				i++
			}
			continue
		}
		if strings.HasPrefix(strings.ToLower(t), "accdescr") && strings.Contains(t, "{") {
			body, next, err := accDescrBlock(lines, i)
			if err != nil {
				return nil, fmt.Errorf("gantt: line %d: %w", i+1, err)
			}
			st.d.AccDescr = body
			i = next
			continue
		}
		if err := st.statement(t, i+1); err != nil {
			return nil, err
		}
	}
	if err := st.compile(); err != nil {
		return nil, err
	}
	return st.d, nil
}

// statement handles one non-empty line.
func (st *parseState) statement(line string, n int) error {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "%%") {
		return nil
	}
	lower := strings.ToLower(t)

	// Bare directives.
	switch {
	case lower == "gantt":
		return nil
	case lower == "inclusiveenddates":
		st.d.InclusiveEndDates = true
		return nil
	case lower == "topaxis":
		st.d.TopAxis = true
		return nil
	}
	if v, ok := cutKeyword(t, "inclusiveEndDates"); ok {
		st.d.InclusiveEndDates = parseBool(v, true)
		return nil
	}
	if v, ok := cutKeyword(t, "topAxis"); ok {
		st.d.TopAxis = parseBool(v, false)
		return nil
	}
	if v, ok := cutKeyword(t, "displayMode"); ok {
		st.d.DisplayMode = strings.TrimSpace(v)
		return nil
	}
	if v, ok := cutKeyword(t, "dateFormat"); ok {
		st.d.DateFormat = strings.TrimSpace(v)
		return nil
	}
	if v, ok := cutKeyword(t, "axisFormat"); ok {
		st.d.AxisFormat = strings.TrimSpace(v)
		return nil
	}
	if v, ok := cutKeyword(t, "tickInterval"); ok {
		st.d.TickInterval = strings.TrimSpace(v)
		return nil
	}
	if v, ok := cutKeyword(t, "todayMarker"); ok {
		st.d.TodayMarker = strings.TrimSpace(v)
		return nil
	}
	if v, ok := cutKeyword(t, "excludes"); ok {
		st.d.Excludes = mergeTokens(st.d.Excludes, v)
		return nil
	}
	if v, ok := cutKeyword(t, "includes"); ok {
		st.d.Includes = mergeTokens(st.d.Includes, v)
		return nil
	}
	if v, ok := cutKeyword(t, "weekday"); ok {
		day := strings.ToLower(strings.TrimSpace(v))
		if !validWeekday(day) {
			return fmt.Errorf("gantt: line %d: unknown weekday %q", n, day)
		}
		st.d.Weekday = day
		return nil
	}
	if v, ok := cutKeyword(t, "weekend"); ok {
		day := strings.ToLower(strings.TrimSpace(v))
		if day != "friday" && day != "saturday" {
			return fmt.Errorf("gantt: line %d: weekend must be friday or saturday, got %q", n, day)
		}
		st.d.Weekend = day
		return nil
	}
	if v, ok := cutKeyword(t, "title"); ok {
		st.d.Title = strings.TrimSpace(v)
		return nil
	}
	if v, ok := cutKeyword(t, "section"); ok {
		name := strings.TrimSpace(v)
		st.d.Sections = append(st.d.Sections, name)
		st.section = name
		return nil
	}
	if v, ok := cutKeyword(t, "accTitle"); ok {
		st.d.AccTitle = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), ":"))
		return nil
	}
	if v, ok := cutKeyword(t, "accDescr"); ok {
		st.d.AccDescr = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), ":"))
		return nil
	}
	if v, ok := cutKeyword(t, "click"); ok {
		return st.click(v, n)
	}

	// Task: "<text> : <data>".
	idx := strings.IndexByte(t, ':')
	if idx < 0 {
		return fmt.Errorf("gantt: line %d: %q is neither a known directive nor a task (expected \"task : data\")", n, t)
	}
	text := strings.TrimSpace(t[:idx])
	data := t[idx+1:]
	if cut := strings.IndexAny(data, "#;"); cut >= 0 {
		data = data[:cut]
	}
	if text == "" {
		return fmt.Errorf("gantt: line %d: task is missing its description", n)
	}
	return st.addTask(text, strings.TrimSpace(data), n)
}

// click parses `click <id> [href|call ...]`; only the link target is kept.
func (st *parseState) click(rest string, n int) error {
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return fmt.Errorf("gantt: line %d: click needs a task id", n)
	}
	id := fields[0]
	if idx := strings.Index(rest, "href"); idx >= 0 {
		link := strings.TrimSpace(rest[idx+len("href"):])
		link = strings.Trim(link, `"`)
		if link != "" {
			st.d.Links[id] = link
			if t := st.lookup(id); t != nil {
				t.link = link
			}
		}
	}
	return nil
}

// addTask appends a raw task, mirroring ganttDb.addTask + parseData.
func (st *parseState) addTask(text, data string, n int) error {
	fields := strings.Split(data, ",")

	rt := &rawTask{section: st.section, text: text, line: n}
	// Leading tags, one after another (getTaskTags).
	for len(fields) > 0 {
		tag := strings.TrimSpace(strings.ToLower(fields[0]))
		known := true
		switch tag {
		case "active":
			rt.active = true
		case "done":
			rt.done = true
		case "crit":
			rt.crit = true
		case "milestone":
			rt.milestone = true
		case "vert":
			rt.vert = true
		default:
			known = false
		}
		if !known {
			break
		}
		fields = fields[1:]
	}
	for i := range fields {
		fields[i] = strings.TrimSpace(fields[i])
	}

	switch len(fields) {
	case 1:
		rt.id = st.nextID("")
		rt.prevID = st.lastID
		rt.endData = fields[0]
	case 2:
		rt.id = st.nextID("")
		rt.prevID = st.lastID
		rt.startDate = fields[0]
		rt.endData = fields[1]
	case 3:
		rt.id = st.nextID(fields[0])
		rt.prevID = st.lastID
		rt.startDate = fields[1]
		rt.endData = fields[2]
	case 0:
		rt.id = st.nextID("")
		rt.prevID = st.lastID
	default:
		return fmt.Errorf("gantt: line %d: too many task fields (%d); expected \"[id,] start, end\"", n, len(fields))
	}
	if rt.vert {
		rt.order = -1
	} else {
		rt.order = st.lastOrd
		st.lastOrd++
	}

	st.lastID = rt.id
	st.byID[rt.id] = len(st.raw)
	st.raw = append(st.raw, rt)
	return nil
}

func (st *parseState) nextID(id string) string {
	if id != "" {
		return id
	}
	st.taskCnt++
	return "task" + strconv.Itoa(st.taskCnt)
}

// compile resolves start/end dates, retrying like ganttDb.getTasks does
// because `after` may point at a task defined further down.
func (st *parseState) compile() error {
	for pass := 0; pass < 10; pass++ {
		all := true
		for _, rt := range st.raw {
			if rt.processed {
				continue
			}
			st.compileTask(rt)
			if !rt.processed {
				all = false
			}
		}
		if all {
			break
		}
	}
	for _, rt := range st.raw {
		if rt.err != nil {
			return fmt.Errorf("gantt: line %d: %w", rt.line, rt.err)
		}
		if !rt.processed {
			return fmt.Errorf("gantt: line %d: could not resolve the start date of task %q (unknown or cyclic `after` reference)", rt.line, rt.id)
		}
	}

	d := st.d
	for _, rt := range st.raw {
		task := &Task{
			ID:           rt.id,
			Text:         rt.text,
			Section:      rt.section,
			Start:        rt.start,
			End:          rt.end,
			RenderEnd:    rt.renderEnd,
			HasRenderEnd: rt.hasRenderEnd,
			ManualEnd:    rt.manualEnd,
			Active:       rt.active,
			Done:         rt.done,
			Crit:         rt.crit,
			Milestone:    rt.milestone,
			Vert:         rt.vert,
			Order:        rt.order,
			Link:         rt.link,
		}
		if l, ok := d.Links[rt.id]; ok {
			task.Link = l
			task.Classes = append(task.Classes, "clickable")
		}
		d.Tasks = append(d.Tasks, task)
	}
	return nil
}

func (st *parseState) compileTask(rt *rawTask) {
	if rt.startDate == "" {
		// Start is the end of the previous task.
		if rt.prevID == "" {
			rt.start = st.d.today()
		} else {
			prev := st.lookup(rt.prevID)
			if prev == nil || !prev.processed {
				return
			}
			rt.start = prev.end
		}
	} else {
		start, err := st.startDate(rt.startDate)
		if err != nil {
			rt.err = err
			return
		}
		rt.start = start
	}
	rt.end = st.endDate(rt.start, rt.endData)
	rt.manualEnd = isISODate(rt.endData)
	rt.processed = true
	st.fixTaskDates(rt)
}

// lookup returns the task with the given id, or nil.
func (st *parseState) lookup(id string) *rawTask {
	if i, ok := st.byID[id]; ok && i < len(st.raw) {
		return st.raw[i]
	}
	return nil
}

// startDate ports getStartDate.
func (st *parseState) startDate(str string) (time.Time, error) {
	str = strings.TrimSpace(str)
	format := strings.TrimSpace(st.d.DateFormat)
	if format == "x" || format == "X" {
		if v, err := strconv.ParseInt(str, 10, 64); err == nil {
			if format == "X" {
				return time.Unix(v, 0).In(time.Local), nil
			}
			return time.UnixMilli(v).In(time.Local), nil
		}
	}
	if ids, ok := afterIDs(str, "after"); ok {
		var latest *rawTask
		for _, id := range ids {
			task := st.lookup(id)
			if task == nil || !task.processed {
				continue
			}
			if latest == nil || task.end.After(latest.end) {
				latest = task
			}
		}
		if latest != nil {
			return latest.end, nil
		}
		return st.d.today(), nil
	}
	if t, ok := parseDayjs(str, format); ok {
		return t, nil
	}
	if t, ok := fallbackDate(str); ok {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("invalid date: %q", str)
}

// endDate ports getEndDate.
func (st *parseState) endDate(prev time.Time, str string) time.Time {
	str = strings.TrimSpace(str)
	format := strings.TrimSpace(st.d.DateFormat)

	if ids, ok := afterIDs(str, "until"); ok {
		var earliest *rawTask
		for _, id := range ids {
			task := st.lookup(id)
			if task == nil || !task.processed {
				continue
			}
			if earliest == nil || task.start.Before(earliest.start) {
				earliest = task
			}
		}
		if earliest != nil {
			return earliest.start
		}
		return st.d.today()
	}
	if t, ok := parseDayjs(str, format); ok {
		if st.d.InclusiveEndDates {
			t = t.AddDate(0, 0, 1)
		}
		return t
	}
	if value, unit, ok := parseDuration(str); ok {
		return addDuration(prev, value, unit)
	}
	// Not a date and not a duration: mermaid warns and keeps a zero duration.
	return prev
}

// fixTaskDates ports checkTaskDates + fixTaskDates: excluded days push the end
// to the right, while the bar is still drawn up to the original end.
func (st *parseState) fixTaskDates(rt *rawTask) {
	if len(st.d.Excludes) == 0 || rt.manualEnd {
		return
	}
	start := rt.start.AddDate(0, 0, 1)
	end := rt.end
	maxEnd := end.AddDate(0, 0, 10000)
	invalid := false
	var renderEnd time.Time
	for !start.After(end) {
		if !invalid {
			renderEnd = end
		}
		invalid = st.d.isInvalidDate(start)
		if invalid {
			end = end.AddDate(0, 0, 1)
			if end.After(maxEnd) {
				return
			}
		}
		start = start.AddDate(0, 0, 1)
	}
	rt.end = end
	rt.renderEnd = renderEnd
	rt.hasRenderEnd = !renderEnd.IsZero()
}

// isInvalidDate ports ganttDb.isInvalidDate.
func (d *Diagram) isInvalidDate(t time.Time) bool {
	format := strings.TrimSpace(d.DateFormat)
	formatted := ""
	if format != "" {
		formatted = formatDayjs(t, format)
	}
	dateOnly := formatDayjs(t, "YYYY-MM-DD")
	if contains(d.Includes, formatted) || contains(d.Includes, dateOnly) {
		return false
	}
	startDay := weekendStart(d.Weekend)
	if contains(d.Excludes, "weekends") && (isoWeekday(t) == startDay || isoWeekday(t) == startDay+1) {
		return true
	}
	if contains(d.Excludes, strings.ToLower(formatDayjs(t, "dddd"))) {
		return true
	}
	return contains(d.Excludes, formatted) || contains(d.Excludes, dateOnly)
}

// --- helpers --------------------------------------------------------------

func skipFrontMatter(lines []string, i int) int {
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i < len(lines) && strings.TrimSpace(lines[i]) == "---" {
		for i++; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				return i + 1
			}
		}
	}
	return i
}

// cutWord splits off the first whitespace-delimited word.
func cutWord(s string) (word, rest string) {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' {
			return s[:i], s[i:]
		}
	}
	return s, ""
}

// cutKeyword matches `keyword` case-insensitively at the start of s followed
// by whitespace, and returns the trimmed remainder.
func cutKeyword(s, keyword string) (string, bool) {
	if len(s) < len(keyword) || !strings.EqualFold(s[:len(keyword)], keyword) {
		return "", false
	}
	rest := s[len(keyword):]
	if rest == "" {
		return "", false
	}
	if rest[0] != ' ' && rest[0] != '\t' && !(rest[0] == ':' && keywordIsColonForm(keyword)) {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(rest, ":")), true
}

// keywordIsColonForm reports whether a keyword also accepts `keyword: value`
// (accTitle and accDescr do).
func keywordIsColonForm(keyword string) bool {
	switch strings.ToLower(keyword) {
	case "acctitle", "accdescr":
		return true
	}
	return false
}

func parseBool(s string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "yes", "on", "":
		return true
	case "false", "no", "off":
		return false
	}
	return def
}

func validWeekday(day string) bool {
	switch day {
	case "monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday":
		return true
	}
	return false
}

// mergeTokens ports ganttDb.mergeTokens: lower case, split on spaces/commas,
// deduplicate, keep the order.
func mergeTokens(existing []string, txt string) []string {
	out := append([]string{}, existing...)
	seen := map[string]bool{}
	for _, t := range out {
		seen[t] = true
	}
	for _, tok := range strings.FieldsFunc(strings.ToLower(txt), func(r rune) bool {
		return r == ' ' || r == '\t' || r == ','
	}) {
		if tok == "" || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func weekendStart(weekend string) int {
	if weekend == "friday" {
		return 5
	}
	return 6
}

func isoWeekday(t time.Time) int {
	wd := int(t.Weekday())
	if wd == 0 {
		return 7
	}
	return wd
}

// afterIDs returns the ids of an `after a b` / `until a b` statement.
func afterIDs(s, keyword string) ([]string, bool) {
	if !strings.HasPrefix(strings.ToLower(s), keyword+" ") && !strings.HasPrefix(strings.ToLower(s), keyword+"\t") {
		return nil, false
	}
	rest := strings.TrimSpace(s[len(keyword):])
	var ids []string
	for _, f := range strings.Fields(rest) {
		ids = append(ids, f)
	}
	if len(ids) == 0 {
		return nil, false
	}
	return ids, true
}

// parseDuration ports ganttDb.parseDuration.
func parseDuration(s string) (float64, string, bool) {
	m := durationRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, "", false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, "", false
	}
	return v, m[2], true
}

// addDuration ports dayjs.add for gantt durations.
func addDuration(t time.Time, value float64, unit string) time.Time {
	switch unit {
	case "ms":
		return t.Add(time.Duration(value * float64(time.Millisecond)))
	case "s":
		return t.Add(time.Duration(value * float64(time.Second)))
	case "m":
		return t.Add(time.Duration(value * float64(time.Minute)))
	case "h":
		return t.Add(time.Duration(value * float64(time.Hour)))
	case "d":
		if value == math.Trunc(value) {
			return t.AddDate(0, 0, int(value))
		}
		return t.Add(time.Duration(value * float64(24*time.Hour)))
	case "w":
		if value == math.Trunc(value) {
			return t.AddDate(0, 0, 7*int(value))
		}
		return t.Add(time.Duration(value * float64(7*24*time.Hour)))
	case "M":
		return addMonths(t, int(value))
	case "y":
		return addMonths(t, 12*int(value))
	}
	return t
}

// addMonths adds whole months and clamps the day the way dayjs does
// (2014-01-31 + 1M = 2014-02-28).
func addMonths(t time.Time, months int) time.Time {
	y, m, d := t.Date()
	total := int(m) - 1 + months
	year := y + total/12
	month := total % 12
	if month < 0 {
		month += 12
		year--
	}
	lastDay := time.Date(year, time.Month(month)+2, 0, 0, 0, 0, 0, t.Location()).Day()
	if d > lastDay {
		d = lastDay
	}
	return time.Date(year, time.Month(month)+1, d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

// isISODate reports whether s is a plain YYYY-MM-DD date, which mermaid uses
// to decide a task has a manual end date.
func isISODate(s string) bool {
	_, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), time.Local)
	return err == nil
}

// fallbackDate mimics `new Date(str)` for the handful of shapes that shows up
// in diagrams (and that Chrome accepts).
func fallbackDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	layouts := []string{
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
		"2006/01/02",
		"01/02/2006",
		"Jan 2, 2006",
		"January 2, 2006",
		"2 Jan 2006",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// accDescrBlock reads an `accDescr { ... }` block starting at index start.
func accDescrBlock(lines []string, start int) (string, int, error) {
	line := lines[start]
	body := line[strings.Index(line, "{")+1:]
	var parts []string
	if idx := strings.Index(body, "}"); idx >= 0 {
		parts = append(parts, body[:idx])
		return strings.TrimSpace(strings.Join(parts, "\n")), start, nil
	}
	if s := strings.TrimSpace(body); s != "" {
		parts = append(parts, s)
	}
	for i := start + 1; i < len(lines); i++ {
		if idx := strings.Index(lines[i], "}"); idx >= 0 {
			if s := strings.TrimSpace(lines[i][:idx]); s != "" {
				parts = append(parts, s)
			}
			return strings.TrimSpace(strings.Join(parts, "\n")), i, nil
		}
		if s := strings.TrimSpace(lines[i]); s != "" {
			parts = append(parts, s)
		}
	}
	return "", len(lines) - 1, fmt.Errorf("unterminated accDescr block")
}

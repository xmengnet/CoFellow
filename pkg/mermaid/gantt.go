package mermaid

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// gantt：按日期轴排布任务条，支持 section / dateFormat / axisFormat / excludes weekends。

type ganttTask struct {
	Name      string
	Section   string
	ID        string
	Start     time.Time
	End       time.Time
	Milestone bool
	Tags      map[string]bool
}

type ganttChart struct {
	Title           string
	DateLayout      string
	AxisFormat      string
	ExcludeWeekends bool
	TodayMarker     bool
	Tasks           []*ganttTask
}

type ganttParser struct {
	chart   *ganttChart
	section string
	byID    map[string]*ganttTask
}

func renderGantt(src, title string, th ThemeOptions, cfg LayoutConfig) (string, error) {
	chart, err := parseGantt(src)
	if err != nil {
		return "", err
	}
	if title == "" {
		title = chart.Title
	}
	return layoutGantt(chart, title, th, cfg), nil
}

func parseGantt(src string) (*ganttChart, error) {
	p := &ganttParser{
		chart: &ganttChart{
			DateLayout:  "2006-01-02",
			AxisFormat:  "%Y-%m-%d",
			TodayMarker: true,
		},
		byID: make(map[string]*ganttTask),
	}
	headerSeen := false
	today := dateOnly(time.Now())

	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)
		if !headerSeen {
			headerSeen = true
			if strings.HasPrefix(lower, "gantt") {
				continue
			}
		}
		if strings.HasPrefix(lower, "title ") {
			p.chart.Title = strings.TrimSpace(line[len("title "):])
			continue
		}
		if strings.HasPrefix(lower, "dateformat ") {
			p.chart.DateLayout = goDateLayout(strings.TrimSpace(line[len("dateFormat"):]))
			continue
		}
		if strings.HasPrefix(lower, "axisformat ") {
			p.chart.AxisFormat = strings.TrimSpace(line[len("axisFormat"):])
			continue
		}
		if strings.HasPrefix(lower, "excludes ") {
			if strings.Contains(lower, "weekend") {
				p.chart.ExcludeWeekends = true
			}
			continue
		}
		if strings.HasPrefix(lower, "todaymarker ") {
			p.chart.TodayMarker = !strings.Contains(lower, "off")
			continue
		}
		if strings.HasPrefix(lower, "section ") {
			p.section = strings.TrimSpace(line[len("section "):])
			continue
		}
		if strings.HasPrefix(lower, "click ") || strings.HasPrefix(lower, "acc") {
			continue
		}
		if task, ok := p.parseTask(line, today); ok {
			p.chart.Tasks = append(p.chart.Tasks, task)
		}
	}

	if len(p.chart.Tasks) == 0 {
		return nil, fmt.Errorf("mermaid: gantt chart has no tasks")
	}
	return p.chart, nil
}

func (p *ganttParser) parseTask(line string, today time.Time) (*ganttTask, bool) {
	name, spec, ok := strings.Cut(line, ":")
	if !ok {
		return nil, false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, false
	}

	parts := splitComma(spec)
	if len(parts) == 0 {
		return nil, false
	}

	task := &ganttTask{Name: name, Section: p.section, Tags: make(map[string]bool)}

	i := 0
	for i < len(parts) {
		tag := strings.ToLower(strings.TrimSpace(parts[i]))
		if tag == "done" || tag == "active" || tag == "crit" || tag == "milestone" || tag == "vert" {
			task.Tags[tag] = true
			if tag == "milestone" {
				task.Milestone = true
			}
			i++
			continue
		}
		break
	}

	// 任务 ID（可选）：既不是日期/时长，也不是 after/until 指令
	if i < len(parts) && p.looksLikeGanttID(parts[i]) {
		task.ID = strings.TrimSpace(parts[i])
		i++
	}

	rest := parts[i:]
	var start time.Time
	var end time.Time
	hasStart, hasEnd := false, false

	if len(rest) > 0 {
		// 只写时长：:24d（从今天开始）
		if dur, ok := parseGanttDuration(rest[0]); ok {
			start = today
			end = today.Add(dur)
			hasStart, hasEnd = true, true
		} else {
			start, hasStart = p.resolveStart(rest[0], today)
			if len(rest) > 1 {
				if d, ok := parseGanttDate(rest[1], p.chart.DateLayout); ok {
					end, hasEnd = d, true
				} else if dur, ok := parseGanttDuration(rest[1]); ok {
					end, hasEnd = start.Add(dur), true
				}
			}
		}
	}

	if !hasStart {
		start = today
	}
	if !hasEnd {
		if task.Milestone {
			end = start
		} else {
			end = start.AddDate(0, 0, 1)
		}
	}
	if end.Before(start) {
		start, end = end, start
	}
	if task.Milestone {
		end = start
	}

	task.Start = start
	task.End = end
	if task.ID != "" {
		p.byID[task.ID] = task
	}
	return task, true
}

func (p *ganttParser) resolveStart(tok string, today time.Time) (time.Time, bool) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return time.Time{}, false
	}
	lower := strings.ToLower(tok)
	if strings.HasPrefix(lower, "after ") {
		id := strings.TrimSpace(tok[len("after "):])
		if t, ok := p.byID[id]; ok {
			return t.End, true
		}
		return today, true
	}
	if strings.HasPrefix(lower, "until ") {
		return time.Time{}, false
	}
	if d, ok := parseGanttDate(tok, p.chart.DateLayout); ok {
		return d, true
	}
	if _, ok := parseGanttDuration(tok); ok {
		return today, true
	}
	return today, false
}

func (p *ganttParser) looksLikeGanttID(tok string) bool {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return false
	}
	lower := strings.ToLower(tok)
	if strings.HasPrefix(lower, "after ") || strings.HasPrefix(lower, "until ") {
		return false
	}
	if _, ok := parseGanttDuration(tok); ok {
		return false
	}
	if _, ok := parseGanttDate(tok, p.chart.DateLayout); ok {
		return false
	}
	return true
}

func splitComma(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func goDateLayout(format string) string {
	r := strings.NewReplacer(
		"YYYY", "2006",
		"YY", "06",
		"MM", "01",
		"DD", "02",
		"HH", "15",
		"mm", "04",
		"ss", "05",
	)
	return r.Replace(format)
}

func parseGanttDate(tok, layout string) (time.Time, bool) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return time.Time{}, false
	}
	for _, l := range []string{layout, "2006-01-02", "2006/01/02", "01/02/2006"} {
		if t, err := time.ParseInLocation(l, tok, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func parseGanttDuration(tok string) (time.Duration, bool) {
	tok = strings.TrimSpace(tok)
	i := 0
	for i < len(tok) && (tok[i] >= '0' && tok[i] <= '9' || tok[i] == '.') {
		i++
	}
	if i == 0 {
		return 0, false
	}
	n, err := strconv.ParseFloat(tok[:i], 64)
	if err != nil {
		return 0, false
	}
	unit := strings.TrimSpace(tok[i:])
	switch unit {
	case "d":
		return time.Duration(n * 24 * float64(time.Hour)), true
	case "w":
		return time.Duration(n * 7 * 24 * float64(time.Hour)), true
	case "h":
		return time.Duration(n * float64(time.Hour)), true
	case "m":
		return time.Duration(n * float64(time.Minute)), true
	case "s":
		return time.Duration(n * float64(time.Second)), true
	case "y":
		return time.Duration(n * 365 * 24 * float64(time.Hour)), true
	}
	return 0, false
}

// ---------------------------------------------------------------------------
// 排版与渲染
// ---------------------------------------------------------------------------

type ganttAxis struct {
	start, end time.Time
	days       []time.Time
	excludeWE  bool
}

func newGanttAxis(tasks []*ganttTask, excludeWeekends bool) ganttAxis {
	min, max := time.Time{}, time.Time{}
	for _, t := range tasks {
		if min.IsZero() || t.Start.Before(min) {
			min = t.Start
		}
		if max.IsZero() || t.End.After(max) {
			max = t.End
		}
	}
	if min.IsZero() {
		min = dateOnly(time.Now())
	}
	if max.IsZero() {
		max = min
	}
	min = dateOnly(min).AddDate(0, 0, -1)
	max = dateOnly(max).AddDate(0, 0, 1)
	if !max.After(min) {
		max = min.AddDate(0, 0, 1)
	}
	axis := ganttAxis{start: min, end: max, excludeWE: excludeWeekends}
	for d := min; !d.After(max); d = d.AddDate(0, 0, 1) {
		if excludeWeekends && (d.Weekday() == time.Saturday || d.Weekday() == time.Sunday) {
			continue
		}
		axis.days = append(axis.days, d)
	}
	if len(axis.days) == 0 {
		axis.days = []time.Time{min, max}
	}
	return axis
}

func (a ganttAxis) index(t time.Time) float64 {
	if t.Before(a.start) {
		return 0
	}
	if t.After(a.end) {
		return float64(len(a.days) - 1)
	}
	day := dateOnly(t)
	idx := 0
	for _, d := range a.days {
		if d.Before(day) {
			idx++
			continue
		}
		if d.Equal(day) {
			frac := 0.0
			if !a.excludeWE {
				frac = float64(t.Sub(day)) / float64(24*time.Hour)
			}
			return float64(idx) + frac
		}
		break
	}
	return float64(idx)
}

func (a ganttAxis) total() float64 {
	if len(a.days) <= 1 {
		return 1
	}
	return float64(len(a.days) - 1)
}

func dateOnly(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func layoutGantt(chart *ganttChart, title string, th ThemeOptions, cfg LayoutConfig) string {
	fs := th.FontSize
	if fs <= 0 {
		fs = cfg.FontSize
	}
	if fs <= 0 {
		fs = 13
	}

	axis := newGanttAxis(chart.Tasks, chart.ExcludeWeekends)
	titleH := 0.0
	if strings.TrimSpace(title) != "" {
		titleH = fs*1.15 + 18
	}

	// 左侧任务名列宽
	leftW := 120.0
	for _, t := range chart.Tasks {
		leftW = math.Max(leftW, estimateTextWidth(t.Name, fs)+28)
	}
	for _, t := range chart.Tasks {
		if t.Section != "" {
			leftW = math.Max(leftW, estimateTextWidth(t.Section, fs*0.95)+28)
		}
	}
	leftW = math.Min(leftW, 260)

	const (
		padX     = 18.0
		axisH    = 34.0
		taskH    = 30.0
		sectionH = 28.0
		rightPad = 18.0
	)
	chartW := 760.0
	chartX := padX + leftW
	width := padX + leftW + chartW + rightPad
	if strings.TrimSpace(title) != "" {
		width = math.Max(width, estimateTextWidth(title, fs*1.1)+padX*2)
		chartW = math.Max(200, width-padX-leftW-rightPad)
	}

	// 纵向排布
	y := titleH + axisH + 6
	type row struct {
		task    *ganttTask
		section string
		y       float64
		h       float64
	}
	var rows []row
	lastSection := "\x00"
	for _, t := range chart.Tasks {
		if t.Section != lastSection {
			rows = append(rows, row{section: t.Section, y: y, h: sectionH})
			y += sectionH
			lastSection = t.Section
		}
		rows = append(rows, row{task: t, y: y, h: taskH})
		y += taskH
	}
	height := y + 18

	pal := themePalette(th)

	var b bytes.Buffer
	svgRoot(&b, width, height, th)
	if title != "" {
		svgText(&b, width/2, 8+fs*0.8, title, th.TextFill, fs*1.1, 600, "middle")
	}

	// 轴刻度
	tickCount := 6
	for i := 0; i <= tickCount; i++ {
		frac := float64(i) / float64(tickCount)
		idx := int(math.Round(frac * axis.total()))
		if idx >= len(axis.days) {
			idx = len(axis.days) - 1
		}
		x := chartX + frac*chartW
		svgLine(&b, x, titleH+8, x, height-12, th.NodeStroke, 0.6, "")
		label := formatAxisTime(axis.days[idx], chart.AxisFormat)
		svgText(&b, x, titleH+8+axisH/2-2, label, th.LineTextFill, fs*0.78, 400, "middle")
	}

	sectionColors := make(map[string]string)
	sectionIdx := 0
	for _, r := range rows {
		if r.task == nil {
			if r.section != "" {
				svgRect(&b, padX, r.y, width-padX*2, r.h, 0, th.LineTextBg, "", 0)
				svgText(&b, padX+8, r.y+r.h/2, r.section, th.TextFill, fs*0.95, 600, "start")
			}
			continue
		}
		t := r.task
		if _, ok := sectionColors[t.Section]; !ok {
			sectionColors[t.Section] = pal[sectionIdx%len(pal)]
			sectionIdx++
		}
		baseColor := sectionColors[t.Section]

		x1 := chartX + axis.index(t.Start)/axis.total()*chartW
		x2 := chartX + axis.index(t.End)/axis.total()*chartW
		if t.Milestone {
			x2 = x1
		}
		if x2-x1 < 3 && !t.Milestone {
			x2 = x1 + 3
		}
		cy := r.y + r.h/2

		// 左侧任务名
		svgText(&b, padX+leftW-12, cy, t.Name, th.TextFill, fs*0.92, 400, "end")

		if t.Milestone {
			svgPolygon(&b, []Point{
				{X: x1, Y: cy - 7},
				{X: x1 + 7, Y: cy},
				{X: x1, Y: cy + 7},
				{X: x1 - 7, Y: cy},
			}, baseColor, th.LineTextBg, 1)
			continue
		}

		color := baseColor
		if t.Tags["done"] {
			color = "#2da44e"
		} else if t.Tags["crit"] {
			color = "#cf222e"
		} else if t.Tags["active"] {
			color = "#0969da"
		}
		barH := 16.0
		svgRect(&b, x1, cy-barH/2, math.Max(4, x2-x1), barH, 3, color, "", 0)
	}

	// 今日标线
	if chart.TodayMarker {
		now := time.Now()
		if !now.Before(axis.start) && !now.After(axis.end) {
			tx := chartX + axis.index(now)/axis.total()*chartW
			svgLine(&b, tx, titleH+6, tx, height-12, "#cf222e", 1.2, "4,3")
			svgText(&b, tx+4, titleH+4, "today", "#cf222e", fs*0.72, 600, "start")
		}
	}

	b.WriteString("</svg>\n")
	return b.String()
}

func formatAxisTime(t time.Time, format string) string {
	if format == "" {
		format = "%Y-%m-%d"
	}
	var layout strings.Builder
	for i := 0; i < len(format); i++ {
		if format[i] != '%' || i+1 >= len(format) {
			layout.WriteByte(format[i])
			continue
		}
		i++
		switch format[i] {
		case 'Y':
			layout.WriteString("2006")
		case 'y':
			layout.WriteString("06")
		case 'm':
			layout.WriteString("01")
		case 'd':
			layout.WriteString("02")
		case 'e':
			layout.WriteString("_2")
		case 'b':
			layout.WriteString("Jan")
		case 'B':
			layout.WriteString("January")
		case 'H':
			layout.WriteString("15")
		case 'M':
			layout.WriteString("04")
		case 'S':
			layout.WriteString("05")
		default:
			layout.WriteByte(format[i])
		}
	}
	return t.Format(layout.String())
}

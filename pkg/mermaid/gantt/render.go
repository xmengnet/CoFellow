package gantt

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Layout constants from mermaid's GanttDiagramConfig defaults.
const (
	titleTopMargin       = 25.0
	barHeight            = 20.0
	barGap               = 4.0
	topPadding           = 50.0
	rightPadding         = 75.0
	leftPadding          = 75.0
	gridLineStartPadding = 35.0
	axisFontSize         = 10.0
	taskFontSize         = 11.0
	sectionTitleFontSize = 11.0
	ganttTitleFontSize   = 18.0
	numberSectionStyles  = 4
)

// palette is the set of colours gantt styles.js reads from themeVariables,
// resolved for mermaid's default and dark themes.
type palette struct {
	sectionFill  [4]string
	sectionAlpha [4]float64
	sectionTitle string
	grid         string
	text         string
	title        string
	bar          [4]string
	barStroke    string
	barText      [4]string
	activeFill   string
	activeStroke string
	activeText   string
	doneFill     string
	doneStroke   string
	doneText     string
	critFill     string
	critStroke   string
	outsideText  string
	today        string
	excludeFill  string
	vertColor    string
	background   string
}

func themePalette(th render.Theme) palette {
	if th.Dark {
		return palette{
			sectionFill:  [4]string{"#a4a298", "#161b22", "#eae8d9", "#161b22"},
			sectionAlpha: [4]float64{0.2, 0.2, 0.2, 0.2},
			sectionTitle: "#f9fffe",
			grid:         "lightgrey",
			text:         "#cccccc",
			title:        "#f9fffe",
			bar:          [4]string{"#525252", "#525252", "#525252", "#525252"},
			barStroke:    "#b3b3b3",
			barText:      [4]string{"#d3c9c0", "#d3c9c0", "#d3c9c0", "#d3c9c0"},
			activeFill:   "#81b1db",
			activeStroke: "#c9d6e2",
			activeText:   "#1f242c",
			doneFill:     "lightgrey",
			doneStroke:   "grey",
			doneText:     "#2d2d2d",
			critFill:     "#e83737",
			critStroke:   "#e83737",
			outsideText:  "lightgrey",
			today:        "#db5757",
			excludeFill:  "#8f8d84",
			vertColor:    "#00bfff",
		}
	}
	return palette{
		sectionFill:  [4]string{"#6666ff", "#ffffff", "#fff400", "#ffffff"},
		sectionAlpha: [4]float64{0.10, 0.20, 0.20, 0.20},
		sectionTitle: "#333333",
		grid:         "lightgrey",
		text:         "#333333",
		title:        "#333333",
		bar:          [4]string{"#8a90dd", "#8a90dd", "#8a90dd", "#8a90dd"},
		barStroke:    "#534fbc",
		barText:      [4]string{"#ffffff", "#ffffff", "#ffffff", "#ffffff"},
		activeFill:   "#bfc7ff",
		activeStroke: "#534fbc",
		activeText:   "#000000",
		doneFill:     "lightgrey",
		doneStroke:   "grey",
		doneText:     "#000000",
		critFill:     "red",
		critStroke:   "#ff8888",
		outsideText:  "#000000",
		today:        "red",
		excludeFill:  "#eeeeee",
		vertColor:    "navy",
	}
}

// renderer holds everything the drawing steps share.
type renderer struct {
	d      *Diagram
	th     render.Theme
	pal    palette
	doc    *render.Doc
	width  float64
	height float64
	inner  float64
	min    time.Time
	max    time.Time

	tasks    []*Task // sorted by start time, vertical markers last
	nonVert  int
	sections []string       // category order (checkUnique)
	heights  map[string]int // categoryHeights
}

// Render draws the Gantt chart as SVG using only elements MyGo's SVG renderer
// understands.
func Render(d *Diagram, th render.Theme) (string, error) {
	if d == nil {
		return "", fmt.Errorf("gantt: nil diagram")
	}
	if th.FontFamily == "" {
		th.FontFamily = text.DefaultFamily
	}
	r := &renderer{d: d, th: th, pal: themePalette(th), doc: render.NewDoc()}

	r.width = d.Width
	if r.width <= 0 {
		r.width = DefaultWidth
	}
	r.tasks = append(r.tasks, d.Tasks...)
	sort.SliceStable(r.tasks, func(i, j int) bool { return r.tasks[i].Start.Before(r.tasks[j].Start) })
	sort.SliceStable(r.tasks, func(i, j int) bool {
		return !r.tasks[i].Vert && r.tasks[j].Vert
	})
	for _, t := range r.tasks {
		if !t.Vert {
			r.nonVert++
		}
	}
	r.inner = r.width - leftPadding - rightPadding
	if r.inner < 0 {
		r.inner = 0
	}

	if len(r.tasks) > 0 {
		r.min = r.tasks[0].Start
		r.max = r.tasks[0].End
		for _, t := range r.tasks {
			if t.Start.Before(r.min) {
				r.min = t.Start
			}
			if t.End.After(r.max) {
				r.max = t.End
			}
		}
	}

	r.collectSections()
	r.height = 2*topPadding + float64(r.rows())*(barHeight+barGap)

	r.doc.MinX = 0
	r.doc.MinY = 0
	r.doc.SetSize(r.width, r.height)

	if th.Background != "" {
		r.doc.Rect(0, 0, r.width, r.height, 0, th.Background, "", 0, "")
	}

	// Paint order, background to foreground: shaded excluded days, the section
	// row bands, the time grid, the today marker, the bars, and only then every
	// text label (axis ticks, task labels, section titles, the title). Nothing
	// that draws a line therefore crosses a glyph, and the today marker sits
	// under the bars as well as under the text.
	r.drawExcludeDays()
	r.drawSectionBands()
	r.drawGridLines()
	r.drawToday()
	r.drawTaskShapes()
	r.drawAxisLabels()
	r.drawTaskLabels()
	r.drawSectionTitles()
	r.drawTitle()

	return r.doc.String(), nil
}

// collectSections ports checkUnique + the categoryHeights computation. In
// mermaid's default mode every task owns one row; in "compact" mode tasks of
// the same section share rows whenever they do not overlap.
func (r *renderer) collectSections() {
	r.heights = map[string]int{}
	seen := map[string]bool{}
	for _, t := range r.tasks {
		if t.Vert {
			continue
		}
		if !seen[t.Section] {
			seen[t.Section] = true
			r.sections = append(r.sections, t.Section)
		}
	}
	if !r.compact() {
		for _, t := range r.tasks {
			if !t.Vert {
				r.heights[t.Section]++
			}
		}
		return
	}
	offset := 0
	for _, section := range r.sections {
		var group []*Task
		for _, t := range r.tasks {
			if !t.Vert && t.Section == section {
				group = append(group, t)
			}
		}
		rows := getMaxIntersections(group, offset) + 1
		offset += rows
		r.heights[section] = rows
	}
}

// compact reports whether mermaid's `displayMode: compact` is active.
func (r *renderer) compact() bool { return strings.EqualFold(r.d.DisplayMode, "compact") }

// rows is the number of bar rows the chart needs.
func (r *renderer) rows() int {
	if !r.compact() {
		return r.nonVert
	}
	n := 0
	for _, section := range r.sections {
		n += r.heights[section]
	}
	return n
}

// getMaxIntersections ports ganttRenderer.getMaxIntersections: it assigns the
// row (order) of every task in a section and returns the highest row index.
func getMaxIntersections(tasks []*Task, orderOffset int) int {
	timeline := make([]time.Time, len(tasks))
	sorted := append([]*Task(nil), tasks...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].Start.Equal(sorted[j].Start) {
			return sorted[i].Start.Before(sorted[j].Start)
		}
		return sorted[i].Order < sorted[j].Order
	})
	maxIntersections := 0
	for _, t := range sorted {
		for j := range timeline {
			if timeline[j].IsZero() || !t.Start.Before(timeline[j]) {
				timeline[j] = t.End
				t.Order = j + orderOffset
				if j > maxIntersections {
					maxIntersections = j
				}
				break
			}
		}
	}
	return maxIntersections
}

// px maps a time to a page x coordinate (d3 scaleTime + rangeRound + leftPadding).
func (r *renderer) px(t time.Time) float64 {
	if r.max.Equal(r.min) {
		return leftPadding
	}
	frac := float64(t.Sub(r.min)) / float64(r.max.Sub(r.min))
	return leftPadding + math.Round(frac*r.inner)
}

// pxDelta maps a duration to a pixel width.
func (r *renderer) pxDelta(from, to time.Time) float64 {
	return r.px(to) - r.px(from)
}

func (r *renderer) sectionIndex(section string) int {
	for i, s := range r.sections {
		if s == section {
			return i
		}
	}
	return 0
}

// drawExcludeDays paints the background of excluded days (weekends etc.).
func (r *renderer) drawExcludeDays() {
	if (len(r.d.Excludes) == 0 && len(r.d.Includes) == 0) || len(r.tasks) == 0 {
		return
	}
	if r.max.Sub(r.min) > 5*365*24*time.Hour {
		return // mermaid skips ranges longer than five years, and so do we
	}
	type span struct{ start, end time.Time }
	var spans []span
	var cur *span
	loc := r.min.Location()
	day := time.Date(r.min.Year(), r.min.Month(), r.min.Day(), 0, 0, 0, 0, loc)
	last := time.Date(r.max.Year(), r.max.Month(), r.max.Day(), 0, 0, 0, 0, loc)
	for n := 0; !day.After(last) && n < 4000; n++ {
		if r.d.isInvalidDate(day) {
			if cur == nil {
				cur = &span{start: day, end: day}
			} else {
				cur.end = day
			}
		} else if cur != nil {
			spans = append(spans, *cur)
			cur = nil
		}
		day = day.AddDate(0, 0, 1)
	}
	if cur != nil {
		spans = append(spans, *cur)
	}
	for _, sp := range spans {
		x := r.px(sp.start)
		w := r.px(sp.end.AddDate(0, 0, 1).Add(-time.Millisecond)) - x
		r.doc.Rect(x, gridLineStartPadding, w, r.height-topPadding-gridLineStartPadding, 0,
			r.pal.excludeFill, "", 0, `class="exclude-range"`)
	}
}

// drawGridLines paints the vertical time grid of both axes. Mermaid draws the
// bottom axis always and the top one when `topAxis` is on. Both sets of lines
// stay inside the plot band (they never reach the axis labels, which live just
// outside it), and they are painted before the bars.
func (r *renderer) drawGridLines() {
	if len(r.tasks) == 0 || !r.max.After(r.min) {
		return
	}
	ticks := r.ticks()
	if len(ticks) == 0 {
		return
	}
	bottomY := r.plotBottom()
	gridTop := gridLineStartPadding
	if gridTop > bottomY {
		gridTop = bottomY
	}
	line := func(x, y1, y2 float64) {
		r.doc.Raw(fmt.Sprintf(`<line x1="%.2f" y1="%.2f" x2="%.2f" y2="%.2f" stroke="%s" stroke-width="1.00" opacity="0.80"/>`,
			x, y1, x, y2, r.pal.grid))
	}
	for _, t := range ticks {
		x := r.px(t)
		line(x, bottomY, gridTop)
	}

	if !r.d.TopAxis {
		return
	}
	// The top axis mirrors the bottom one: from the top axis line down across
	// the plot, clamped to the bottom axis so a short chart cannot make the
	// line run past it and strike through the bottom labels.
	for _, t := range ticks {
		x := r.px(t)
		line(x, r.plotTop(), bottomY)
	}
}

// drawAxisLabels writes the tick labels of both axes. It runs after every
// shape, so no grid line can cross a label.
func (r *renderer) drawAxisLabels() {
	if len(r.tasks) == 0 || !r.max.After(r.min) {
		return
	}
	layout := r.axisLayout()
	ticks := r.ticks()
	if len(ticks) == 0 {
		return
	}
	axisText := render.TextStyle{Family: r.th.FontFamily, Size: axisFontSize, Color: r.pal.text}

	// Skip a tick label when it would overlap the previous one. The tick lines
	// stay, so the axis keeps its resolution; only the crowded text is thinned.
	lastRight := math.Inf(-1)
	bottomY := r.plotBottom()
	for _, t := range ticks {
		label := formatAxisTime(t, layout)
		x := r.px(t)
		w := text.Measure(label, text.Style{Family: r.th.FontFamily, Size: axisFontSize})
		if x-w/2 <= lastRight+6 {
			continue
		}
		lastRight = x + w/2
		r.doc.Text(x, bottomY+3+axisFontSize, label, axisText, `class="tickLabel"`)
	}
	if !r.d.TopAxis {
		return
	}
	lastRight = math.Inf(-1)
	topY := topPadding
	for _, t := range ticks {
		label := formatAxisTime(t, layout)
		x := r.px(t)
		w := text.Measure(label, text.Style{Family: r.th.FontFamily, Size: axisFontSize})
		if x-w/2 <= lastRight+6 {
			continue
		}
		lastRight = x + w/2
		r.doc.Text(x, topY-3, label, axisText, `class="tickLabel"`)
	}
}

// axisLayout resolves the d3 time format used for the tick labels.
func (r *renderer) axisLayout() string {
	if r.d.AxisFormat != "" {
		return r.d.AxisFormat
	}
	if strings.TrimSpace(r.d.DateFormat) == "D" {
		return "%d"
	}
	return "%Y-%m-%d"
}

// ticks returns the tick instants: d3's automatic ticks, or the user's
// `tickInterval` when it parses.
func (r *renderer) ticks() []time.Time {
	if unit, step, ok := parseTickInterval(r.d.TickInterval); ok {
		weekStart := time.Weekday(0)
		if unit == "w" {
			weekStart = weekdayOf(r.d.Weekday)
		}
		if ticks := generateTicksFrom(r.min, r.max, unit, step, weekStart); len(ticks) > 0 {
			return ticks
		}
	}
	return timeTicks(r.min, r.max)
}

// weekdayOf maps mermaid's weekday name (already validated by the parser).
func weekdayOf(name string) time.Weekday {
	switch strings.ToLower(name) {
	case "monday":
		return time.Monday
	case "tuesday":
		return time.Tuesday
	case "wednesday":
		return time.Wednesday
	case "thursday":
		return time.Thursday
	case "friday":
		return time.Friday
	case "saturday":
		return time.Saturday
	}
	return time.Sunday
}

// parseTickInterval ports the /^([1-9]\d*)(millisecond|second|...|month)$/
// check ganttRenderer.js applies to `tickInterval`.
func parseTickInterval(s string) (string, int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", 0, false
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || s[0] == '0' {
		return "", 0, false
	}
	step := 0
	for _, c := range s[:i] {
		step = step*10 + int(c-'0')
	}
	if step <= 0 {
		return "", 0, false
	}
	switch s[i:] {
	case "millisecond":
		return "ms", step, true
	case "second":
		return "s", step, true
	case "minute":
		return "m", step, true
	case "hour":
		return "h", step, true
	case "day":
		return "d", step, true
	case "week":
		return "w", step, true
	case "month":
		return "M", step, true
	}
	return "", 0, false
}

// drawSectionBands paints the translucent row band of every section. It runs
// before the grid and the bars, so the bands only ever tint the background.
func (r *renderer) drawSectionBands() {
	gap := barHeight + barGap

	// Section bands, one per used row, in row order.
	orders := make([]int, 0, r.nonVert)
	seen := map[int]bool{}
	for _, t := range r.tasks {
		if t.Vert || seen[t.Order] {
			continue
		}
		seen[t.Order] = true
		orders = append(orders, t.Order)
	}
	sort.Ints(orders)
	for _, order := range orders {
		var owner *Task
		for _, t := range r.tasks {
			if !t.Vert && t.Order == order {
				owner = t
				break
			}
		}
		if owner == nil {
			continue
		}
		idx := r.sectionIndex(owner.Section) % numberSectionStyles
		r.doc.Rect(0, float64(order)*gap+topPadding-2, r.width-rightPadding/2, gap, 0,
			r.pal.sectionFill[idx], "", 0,
			fmt.Sprintf(`opacity="%s" class="section section%d"`, render.Number(r.pal.sectionAlpha[idx]), idx))
	}
}

// drawTaskShapes paints every bar, milestone and vertical marker.
func (r *renderer) drawTaskShapes() {
	gap := barHeight + barGap
	for _, t := range r.tasks {
		r.drawTaskShape(t, gap)
	}
}

// drawTaskLabels writes every task label. It is a pass of its own so the bars,
// the grid and the today marker are all painted underneath the text.
func (r *renderer) drawTaskLabels() {
	gap := barHeight + barGap
	for _, t := range r.tasks {
		r.drawTaskLabel(t, gap)
	}
}

// barBox is the bar geometry shared by the shape and label passes.
func (r *renderer) barBox(t *Task, gap float64) (x, y, w, h float64) {
	startX := r.px(t.Start)
	endTime := t.End
	if t.HasRenderEnd && !t.RenderEnd.IsZero() {
		endTime = t.RenderEnd
	}
	endX := r.px(endTime)

	x, y, w, h = startX, float64(t.Order)*gap+topPadding, endX-startX, barHeight
	if t.Milestone {
		center := startX + 0.5*(r.px(t.End)-startX)
		x = center - barHeight/2
		w = barHeight
	}
	if t.Vert {
		x = startX
		y = gridLineStartPadding
		w = 0.08 * barHeight
		h = float64(r.nonVert)*(barHeight+barGap) + barHeight*2
	}
	return x, y, w, h
}

// drawTaskShape paints one bar, milestone or vertical marker.
func (r *renderer) drawTaskShape(t *Task, gap float64) {
	x, y, w, h := r.barBox(t, gap)
	fill, stroke, _, _ := r.taskColors(t)
	class := "task"
	if t.Vert {
		class = "vert"
	}
	if len(t.Classes) > 0 {
		class += " " + strings.Join(t.Classes, " ")
	}
	if t.Milestone {
		r.drawMilestone(x+barHeight/2, y+barHeight/2, fill, stroke)
		return
	}
	r.doc.Rect(x, y, w, h, 3, fill, stroke, 2, fmt.Sprintf(`class="%s"`, class))
}

// drawTaskLabel writes one task's label: centred on the bar when it fits,
// otherwise pushed to the side with room left (ganttRenderer.js measures
// `endX - startX`).
func (r *renderer) drawTaskLabel(t *Task, gap float64) {
	x, _, _, _ := r.barBox(t, gap)
	startX := r.px(t.Start)
	endX := r.px(t.End)
	if t.HasRenderEnd && !t.RenderEnd.IsZero() {
		endX = r.px(t.RenderEnd)
	}
	_, _, textColor, italic := r.taskColors(t)

	barStart, barEnd := startX, endX
	if t.Milestone {
		barStart, barEnd = x, x+barHeight
	}
	labelW := text.Measure(t.Text, text.Style{Family: r.th.FontFamily, Size: taskFontSize})
	anchor := "middle"
	labelX := barStart + 0.5*(barEnd-barStart)
	if t.Vert {
		labelX = startX
	} else if labelW > barEnd-barStart {
		if barEnd+labelW+1.5*leftPadding > r.width {
			labelX = barStart - 5
			anchor = "end"
		} else {
			labelX = barEnd + 5
			anchor = "start"
		}
		textColor = r.pal.outsideText
	}
	labelY := float64(t.Order)*gap + barHeight/2 + (taskFontSize/2 - 2) + topPadding
	labelSize := taskFontSize
	if t.Vert {
		labelY = gridLineStartPadding + float64(r.nonVert)*(barHeight+barGap) + 60
		labelSize = 15
	}
	r.doc.Text(labelX, labelY, t.Text,
		render.TextStyle{Family: r.th.FontFamily, Size: labelSize, Color: textColor, Anchor: anchor, Italic: italic},
		`class="taskText"`)
}

// drawMilestone draws mermaid's rotated square: a square of barHeight turned
// 45 degrees and scaled by 0.8.
func (r *renderer) drawMilestone(cx, cy float64, fill, stroke string) {
	half := 0.8 * barHeight * math.Sqrt2 / 2
	r.doc.Polygon([]render.Point{
		{X: cx, Y: cy - half},
		{X: cx + half, Y: cy},
		{X: cx, Y: cy + half},
		{X: cx - half, Y: cy},
	}, fill, stroke, 2, `class="milestone"`)
}

// taskColors resolves the class based colours of gantt styles.js.
func (r *renderer) taskColors(t *Task) (fill, stroke, text string, italic bool) {
	switch {
	case t.Active && t.Crit:
		fill, stroke, text = r.pal.activeFill, r.pal.critStroke, r.pal.activeText
	case t.Active:
		fill, stroke, text = r.pal.activeFill, r.pal.activeStroke, r.pal.activeText
	case t.Done && t.Crit:
		fill, stroke, text = r.pal.doneFill, r.pal.critStroke, r.pal.doneText
	case t.Done:
		fill, stroke, text = r.pal.doneFill, r.pal.doneStroke, r.pal.doneText
	case t.Crit:
		fill, stroke, text = r.pal.critFill, r.pal.critStroke, r.pal.barText[0]
	default:
		fill, stroke, text = r.pal.bar[0], r.pal.barStroke, r.pal.barText[0]
	}
	if t.Vert {
		// styles.js keeps the bar fill and only recolours the stroke, then
		// draws the label in 15px vertLineColor.
		fill, stroke, text = r.pal.bar[0], r.pal.vertColor, r.pal.vertColor
	}
	return fill, stroke, text, t.Milestone
}

// drawSectionTitles writes the section names on the left, centred on their
// block of rows.
func (r *renderer) drawSectionTitles() {
	gap := barHeight + barGap
	prev := 0
	for _, section := range r.sections {
		count := r.heights[section]
		y := float64(count)*gap/2 + float64(prev)*gap + topPadding
		prev += count
		lines := splitSectionName(section)
		r.doc.TextLines(10, y, lines, render.TextStyle{
			Family: r.th.FontFamily, Size: sectionTitleFontSize, Color: r.pal.sectionTitle, Anchor: "start",
		}, `class="sectionTitle"`)
	}
}

// splitSectionName splits a section name on mermaid's line break markup.
func splitSectionName(s string) []string {
	repl := strings.NewReplacer("<br/>", "\n", "<br />", "\n", "<br>", "\n", "<BR>", "\n", "<BR/>", "\n")
	return strings.Split(repl.Replace(s), "\n")
}

// drawToday paints the vertical "today" line. It runs after the grid and
// before the bars, so it marks the date without striking through a task name
// or a bar, and it is clipped to the plot band: the axis labels live above and
// below it, outside the band.
func (r *renderer) drawToday() {
	if r.d.TodayMarker == "off" || len(r.tasks) == 0 {
		return
	}
	today := r.d.now()
	x := r.px(today)
	if x < 0 || x > r.width {
		return // outside the plotted range: mermaid draws it clipped, we skip
	}
	stroke, width, dash, opacity, ok := todayStyle(r.d.TodayMarker)
	if !ok {
		return
	}
	if stroke == "" {
		stroke = r.pal.today
	}
	if width <= 0 {
		width = 2
	}
	extra := `class="today"`
	if dash != "" {
		extra = fmt.Sprintf(`stroke-dasharray="%s" class="today"`, dash)
	}
	if opacity >= 0 {
		extra = fmt.Sprintf(`opacity="%s" %s`, render.Number(opacity), extra)
	}
	top, bottom := r.plotTop(), r.plotBottom()
	r.doc.Polyline([]render.Point{{X: x, Y: top}, {X: x, Y: bottom}},
		stroke, width, extra)
}

// plotTop is the y of the first row of grid lines: the top axis line when the
// top axis is on, otherwise the fixed grid start.
func (r *renderer) plotTop() float64 {
	if r.d.TopAxis {
		return topPadding
	}
	return gridLineStartPadding
}

// plotBottom is the y of the bottom axis line; tick labels sit below it.
func (r *renderer) plotBottom() float64 { return r.height - 50 }

// todayStyle parses a `todayMarker` style list such as
// "stroke-width:5px,stroke:#f00,opacity:0.5".
func todayStyle(spec string) (stroke string, width float64, dash string, opacity float64, ok bool) {
	opacity = -1
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", 0, "", -1, true
	}
	for _, part := range strings.Split(spec, ",") {
		key, value, found := strings.Cut(part, ":")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "stroke":
			stroke = value
		case "stroke-width":
			width = parsePixels(value)
		case "stroke-dasharray":
			dash = value
		case "opacity":
			if v, err := parseFloat(value); err == nil {
				opacity = v
			}
		}
	}
	return stroke, width, dash, opacity, true
}

func parsePixels(s string) float64 {
	s = strings.TrimSuffix(strings.TrimSpace(s), "px")
	v, err := parseFloat(s)
	if err != nil {
		return 0
	}
	return v
}

func parseFloat(s string) (float64, error) {
	var v float64
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%g", &v)
	return v, err
}

// drawTitle writes the diagram title.
func (r *renderer) drawTitle() {
	if r.d.Title == "" {
		return
	}
	r.doc.Text(r.width/2, titleTopMargin, r.d.Title,
		render.TextStyle{Family: r.th.FontFamily, Size: ganttTitleFontSize, Color: r.pal.title},
		`class="titleText"`)
}

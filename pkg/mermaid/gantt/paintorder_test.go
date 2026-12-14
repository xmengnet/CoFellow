package gantt

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// The chart is painted in passes (bands, grid, bars, today marker, then every
// label), so the only thing that decides whether a line crosses a glyph is the
// document order: whatever comes later paints on top. These helpers recover the
// stroke and text geometry from the SVG so that order can be asserted.

type paintLine struct {
	off      int
	y1, y2   float64
	x1, x2   float64
	vertical bool
}

type paintText struct {
	off     int
	content string
	class   string
	x0, y0  float64
	x1, y1  float64
}

var (
	svgTextRe = regexp.MustCompile(`<text ([^>]*)>([^<]*)</text>`)
	svgLineRe = regexp.MustCompile(`<line ([^>]*)/>`)
	svgPolyRe = regexp.MustCompile(`<polyline points="([^"]*)" ([^>]*)/>`)
	svgAttrRe = regexp.MustCompile(`([a-zA-Z-]+)="([^"]*)"`)
)

func svgAttrs(s string) map[string]string {
	out := map[string]string{}
	for _, m := range svgAttrRe.FindAllStringSubmatch(s, -1) {
		out[m[1]] = m[2]
	}
	return out
}

func svgFloat(m map[string]string, key string, def float64) float64 {
	v, ok := m[key]
	if !ok {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return def
	}
	return f
}

// svgPaintLines returns every stroked one dimensional element in document
// order.
func svgPaintLines(t *testing.T, svg string) []paintLine {
	t.Helper()
	var out []paintLine
	for _, loc := range svgLineRe.FindAllStringSubmatchIndex(svg, -1) {
		m := svgAttrs(svg[loc[2]:loc[3]])
		out = append(out, paintLine{
			off: loc[0], x1: svgFloat(m, "x1", 0), y1: svgFloat(m, "y1", 0),
			x2: svgFloat(m, "x2", 0), y2: svgFloat(m, "y2", 0),
		})
	}
	for _, loc := range svgPolyRe.FindAllStringSubmatchIndex(svg, -1) {
		pts := strings.Fields(strings.ReplaceAll(svg[loc[2]:loc[3]], ",", " "))
		for i := 0; i+3 < len(pts); i += 2 {
			x1, _ := strconv.ParseFloat(pts[i], 64)
			y1, _ := strconv.ParseFloat(pts[i+1], 64)
			x2, _ := strconv.ParseFloat(pts[i+2], 64)
			y2, _ := strconv.ParseFloat(pts[i+3], 64)
			out = append(out, paintLine{off: loc[0], x1: x1, y1: y1, x2: x2, y2: y2})
		}
	}
	return out
}

// svgPaintTexts returns the glyph box of every text element in document order.
func svgPaintTexts(t *testing.T, svg string) []paintText {
	t.Helper()
	var out []paintText
	for _, loc := range svgTextRe.FindAllStringSubmatchIndex(svg, -1) {
		m := svgAttrs(svg[loc[2]:loc[3]])
		content := strings.TrimSpace(svg[loc[4]:loc[5]])
		if content == "" {
			continue
		}
		size := svgFloat(m, "font-size", 16)
		x := svgFloat(m, "x", 0)
		y := svgFloat(m, "y", 0)
		w := text.Measure(content, text.Style{Family: "trebuchet ms", Size: size})
		x0 := x - w/2
		switch strings.ToLower(m["text-anchor"]) {
		case "start":
			x0 = x
		case "end":
			x0 = x - w
		}
		out = append(out, paintText{
			off: loc[0], content: content, class: m["class"],
			x0: x0, x1: x0 + w, y0: y - 0.78*size, y1: y + 0.22*size,
		})
	}
	return out
}

// crossesBox reports whether the segment passes through the box.
func (l paintLine) crossesBox(t paintText) bool {
	const eps = 0.5 // ignore a line that only grazes the glyph box
	x0, y0, x1, y1 := t.x0+eps, t.y0+eps, t.x1-eps, t.y1-eps
	if x1 <= x0 || y1 <= y0 {
		return false
	}
	dx, dy := l.x2-l.x1, l.y2-l.y1
	p := [4]float64{-dx, dx, -dy, dy}
	q := [4]float64{l.x1 - x0, x1 - l.x1, l.y1 - y0, y1 - l.y1}
	lo, hi := 0.0, 1.0
	for i := 0; i < 4; i++ {
		if math.Abs(p[i]) < 1e-12 {
			if q[i] < 0 {
				return false
			}
			continue
		}
		r := q[i] / p[i]
		if p[i] < 0 {
			if r > hi {
				return false
			}
			if r > lo {
				lo = r
			}
		} else {
			if r < lo {
				return false
			}
			if r < hi {
				hi = r
			}
		}
	}
	return lo <= hi
}

// strokesOverText lists every text label that a stroke drawn later in the
// document runs through, i.e. every label a grid line, a bar border or the
// today marker would visually cut in half.
func strokesOverText(t *testing.T, svg string) []string {
	t.Helper()
	texts := svgPaintTexts(t, svg)
	lines := svgPaintLines(t, svg)
	var out []string
	for _, tx := range texts {
		for _, ln := range lines {
			if ln.off < tx.off {
				continue
			}
			if ln.crossesBox(tx) {
				out = append(out, fmt.Sprintf("%q (class=%q) is crossed by a later stroke (%.1f,%.1f)-(%.1f,%.1f)",
					tx.content, tx.class, ln.x1, ln.y1, ln.x2, ln.y2))
				break
			}
		}
	}
	return out
}

// TestRender_PaintOrderLinesBeforeText pins the pass order: every line in the
// chart is written before any label, so no grid line and no today marker can
// ever be painted on top of a task name.
func TestRender_PaintOrderLinesBeforeText(t *testing.T) {
	src := `gantt
    title Paint order
    dateFormat YYYY-MM-DD
    axisFormat %m-%d
    section Design
    Research      :done, r1, 2026-12-01, 4d
    section Build
    Implementation:crit, i1, 2026-12-05, 8d
`
	d := mustParse(t, src)
	d.Now = mustTime(t, "2026-12-08")
	svg := mustRender(t, d, render.DefaultTheme(false))

	lines := svgPaintLines(t, svg)
	texts := svgPaintTexts(t, svg)
	if len(lines) == 0 || len(texts) == 0 {
		t.Fatalf("no lines (%d) or no texts (%d)", len(lines), len(texts))
	}
	lastLine := lines[len(lines)-1]
	for _, tx := range texts {
		if tx.off < lastLine.off {
			t.Errorf("text %q (class=%q) is painted before the last stroke: labels must come last",
				tx.content, tx.class)
		}
	}
	if got := strokesOverText(t, svg); len(got) != 0 {
		t.Fatalf("strokes cross %d label(s):\n%s", len(got), strings.Join(got, "\n"))
	}
}

// TestRender_TodayLineDoesNotCutTaskText reproduces the reported defect: the
// today marker runs down a crit bar and used to be painted over the bar's
// label.
func TestRender_TodayLineDoesNotCutTaskText(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n axisFormat %m-%d\n section Build\n Implementation :crit, i1, 2026-12-01, 14d\n")
	d.Now = mustTime(t, "2026-12-08")
	svg := mustRender(t, d, render.DefaultTheme(false))

	todayIdx := strings.Index(svg, `class="today"`)
	if todayIdx < 0 {
		t.Fatal("today marker missing")
	}
	labelIdx := strings.Index(svg, `class="taskText">Implementation<`)
	if labelIdx < 0 {
		t.Fatalf("task label missing: %s", svg)
	}
	if todayIdx > labelIdx {
		t.Error("the today marker must be painted before the task text it crosses")
	}

	// Geometrically the marker does cross the bar's row, so the guard that
	// keeps the text readable is exactly that it is painted first.
	for _, line := range svgPaintLines(t, svg) {
		if line.x1 != line.x2 {
			continue
		}
		for _, tx := range svgPaintTexts(t, svg) {
			if tx.content == "Implementation" && tx.off < line.off && line.crossesBox(tx) {
				t.Errorf("today/grid line at x=%.1f is painted after the label and crosses it", line.x1)
			}
		}
	}
	if got := strokesOverText(t, svg); len(got) != 0 {
		t.Fatalf("strokes cross a label:\n%s", strings.Join(got, "\n"))
	}
}

// TestRender_SectionBandsAreTranslucentAndBehind pins the two properties the
// row bands need: they tint the background (so the grid and the page show
// through) and they are painted under everything else.
func TestRender_SectionBandsAreTranslucentAndBehind(t *testing.T) {
	d := mustParse(t, sample)
	svg := mustRender(t, d, render.DefaultTheme(false))

	bandRe := regexp.MustCompile(`<rect [^>]*class="section section[0-9]"[^>]*/>`)
	bands := bandRe.FindAllString(svg, -1)
	if len(bands) == 0 {
		t.Fatalf("no section bands: %s", svg)
	}
	for _, band := range bands {
		attrs := svgAttrs(band)
		alpha := 1.0
		if v, ok := attrs["opacity"]; ok {
			alpha, _ = strconv.ParseFloat(v, 64)
		} else if v, ok := attrs["fill-opacity"]; ok {
			alpha, _ = strconv.ParseFloat(v, 64)
		}
		if alpha > 0.3 {
			t.Errorf("section band is opaque (alpha=%.2f): %s", alpha, band)
		}
	}
	// Behind the grid, the bars and the labels.
	firstBand := svgFirstBandOff(svg, bandRe)
	firstGrid := svgFirstLineOff(svg)
	firstTask := strings.Index(svg, `class="task"`)
	firstText := strings.Index(svg, `class="taskText"`)
	if firstBand < 0 || firstGrid < 0 || firstTask < 0 || firstText < 0 {
		t.Fatalf("missing geometry: band=%d grid=%d task=%d text=%d", firstBand, firstGrid, firstTask, firstText)
	}
	if firstBand > firstGrid {
		t.Error("section band is painted after the grid")
	}
	if firstBand > firstTask {
		t.Error("section band is painted after a task bar")
	}
	if firstBand > firstText {
		t.Error("section band is painted after a task label")
	}
}

// TestRender_TodayMarkerUnderBarsAndText is the second half of the today fix:
// the marker is written before any bar and before any label, so it cannot cut
// a bar in half or strike through the task name inside it.
func TestRender_TodayMarkerUnderBarsAndText(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n axisFormat %m-%d\n section 开发\n 内核开发 :crit, a3, 2026-12-10, 10d\n")
	d.Now = mustTime(t, "2026-12-14")
	svg := mustRender(t, d, render.DefaultTheme(false))

	today := strings.Index(svg, `class="today"`)
	if today < 0 {
		t.Fatal("today marker missing")
	}
	for _, marker := range []string{`class="task"`, `class="taskText"`, `class="sectionTitle"`, `class="tickLabel"`} {
		if i := strings.Index(svg, marker); i >= 0 && i < today {
			t.Errorf("%s is painted before the today marker", marker)
		}
	}
	// And geometrically: no stroke written after the label may cross it.
	if got := strokesOverText(t, svg); len(got) != 0 {
		t.Fatalf("strokes cross a label:\n%s", strings.Join(got, "\n"))
	}
}

func svgFirstBandOff(svg string, re *regexp.Regexp) int {
	if loc := re.FindStringIndex(svg); loc != nil {
		return loc[0]
	}
	return -1
}

func svgFirstLineOff(svg string) int {
	if loc := svgLineRe.FindStringIndex(svg); loc != nil {
		return loc[0]
	}
	return -1
}

// TestRender_GridStaysInsidePlot guards the geometry of the time grid: the top
// axis line used to be twice the plot height, which ran past the bottom axis
// and through the tick labels on a short chart.
func TestRender_GridStaysInsidePlot(t *testing.T) {
	cases := map[string]string{
		"default": sample,
		"compact": "gantt\n dateFormat YYYY-MM-DD\n displayMode compact\n section S\n A :a1, 2026-12-01, 5d\n B :b1, 2026-12-01, 5d\n C :c1, 2026-12-20, 5d\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			d := mustParse(t, src)
			d.Now = mustTime(t, "2026-12-08")
			svg := mustRender(t, d, render.DefaultTheme(false))
			header := svgAttrs(svg[:strings.Index(svg, ">")])
			height := svgFloat(header, "height", 0)
			// The bottom axis line sits at height-50; its labels live below it,
			// the top axis labels above the plot.
			bottom := 0.0
			for _, ln := range svgPaintLines(t, svg) {
				bottom = math.Max(bottom, math.Max(ln.y1, ln.y2))
			}
			checked := 0
			for _, tx := range svgPaintTexts(t, svg) {
				if tx.class != "tickLabel" || tx.y0 <= height/2 {
					continue
				}
				checked++
				if bottom > tx.y0+0.5 {
					t.Fatalf("grid reaches y=%.1f, into the tick label %q at %.1f", bottom, tx.content, tx.y0)
				}
			}
			if checked == 0 {
				t.Fatal("no bottom axis labels found")
			}
		})
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	parsed, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

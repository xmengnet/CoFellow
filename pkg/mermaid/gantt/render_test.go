package gantt

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

func mustRender(t *testing.T, d *Diagram, th render.Theme) string {
	t.Helper()
	svg, err := Render(d, th)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ui.ParseSVG: %v\n%s", err, svg)
	}
	return svg
}

// sample is the picture from docs/syntax/gantt.md, minus the `until` example
// that references an id declared later (mermaid resolves it to "today" too).
const sample = `gantt
    title A Gantt Diagram
    dateFormat YYYY-MM-DD
    section Section
        A task          :a1, 2014-01-01, 30d
        Another task    :after a1, 20d
    section Another
        Task in Another :2014-01-12, 12d
        another task    :24d
`

func TestRender_Sample(t *testing.T) {
	d := mustParse(t, sample)
	svg := mustRender(t, d, render.DefaultTheme(false))

	for _, want := range []string{
		"A Gantt Diagram", "A task", "Another task", "Task in Another", "another task",
		`class="section section0"`, `class="section section1"`,
		`class="tickLabel">2014-01-05<`, `class="tickLabel">2014-02-16<`,
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("SVG is missing %q", want)
		}
	}
	// 4 tasks * (20 + 4) + 2 * topPadding.
	if !strings.Contains(svg, `height="196.00"`) {
		t.Errorf("unexpected height: %s", svg[:200])
	}
	if !strings.Contains(svg, `width="1000.00"`) {
		t.Errorf("unexpected width: %s", svg[:200])
	}
	// The first bar starts at leftPadding and the graph ends at width-rightPadding.
	if !strings.Contains(svg, `<rect x="75.00" y="50.00"`) {
		t.Errorf("first bar should start at x=75,y=50")
	}
}

func TestRender_DimensionsFollowWidth(t *testing.T) {
	d := mustParse(t, sample)
	d.Width = 600
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `width="600.00"`) {
		t.Errorf("width not honoured")
	}
}

func TestRender_SectionTitles(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n section A very long section name\n A :a1, 2014-01-01, 3d\n section B\n B :b1, 2014-01-05, 3d\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	for _, want := range []string{"A very long section name", ">B<"} {
		if !strings.Contains(svg, want) {
			t.Errorf("missing section title %q", want)
		}
	}
}

func TestRender_AxisFormats(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n axisFormat %d/%m\n A :a1, 2014-01-01, 60d\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, ">05/01<") {
		t.Errorf("axisFormat not applied: %s", svg)
	}

	// Without axisFormat the default is %Y-%m-%d.
	d = mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 60d\n")
	svg = mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, "2014-01-05") {
		t.Errorf("default axis format missing")
	}

	// dateFormat "D" switches the default axis to %d.
	d = mustParse(t, "gantt\n dateFormat D\n A :a1, 1, 60d\n")
	svg = mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `class="tickLabel"`) {
		t.Errorf("no tick labels for dateFormat D")
	}
}

func TestRender_TopAxisToggle(t *testing.T) {
	d := mustParse(t, sample)
	base := strings.Count(mustRender(t, d, render.DefaultTheme(false)), `class="tickLabel"`)
	if base == 0 {
		t.Fatal("no tick labels")
	}
	d.TopAxis = true
	withTop := strings.Count(mustRender(t, d, render.DefaultTheme(false)), `class="tickLabel"`)
	if withTop <= base {
		t.Errorf("enabling the top axis should add labels: %d vs %d", withTop, base)
	}
}

func TestRender_TickInterval(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n tickInterval 1week\n A :a1, 2014-01-01, 60d\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	// Weekly ticks over ~2 months; overlapping labels are thinned, so require
	// a healthy number but not one label per tick.
	if got := strings.Count(svg, `class="tickLabel"`); got < 6 {
		t.Errorf("tickInterval 1week produced %d labels", got)
	}
}

func TestRender_TodayLine(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 60d\n B :b1, 2014-03-01, 60d\n")
	d.Now = time.Date(2014, 1, 15, 12, 0, 0, 0, time.Local)
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `class="today"`) {
		t.Fatalf("today line missing: %s", svg)
	}
	if !strings.Contains(svg, `stroke="red"`) {
		t.Errorf("today line should use the theme colour")
	}

	// `todayMarker off` disables it.
	d.TodayMarker = "off"
	svg = mustRender(t, d, render.DefaultTheme(false))
	if strings.Contains(svg, `class="today"`) {
		t.Error("todayMarker off should remove the line")
	}

	// A custom marker changes stroke and width.
	d.TodayMarker = "stroke-width:5px,stroke:#f00"
	svg = mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `stroke="#f00"`) || !strings.Contains(svg, `stroke-width="5.00"`) {
		t.Errorf("custom todayMarker not applied: %s", svg)
	}

	// Outside the plotted range the line is skipped instead of drawn at a
	// nonsensical coordinate.
	d.TodayMarker = ""
	d.Now = time.Date(2030, 1, 1, 0, 0, 0, 0, time.Local)
	if svg := mustRender(t, d, render.DefaultTheme(false)); strings.Contains(svg, `class="today"`) {
		t.Error("today outside the range should be skipped")
	}
}

func TestRender_Milestone(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 10d\n M :milestone, m1, 2014-01-06, 0d\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `<polygon`) {
		t.Fatalf("milestone should be a diamond: %s", svg)
	}
	if !strings.Contains(svg, `font-style="italic"`) {
		t.Errorf("milestone labels are italic in mermaid")
	}
}

func TestRender_TaskStates(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    done task   :done, d1, 2014-01-01, 3d
    active task :active, a1, 2014-01-05, 3d
    crit task   :crit, c1, 2014-01-09, 3d
    plain task  :p1, 2014-01-13, 3d
`)
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `fill="lightgrey"`) {
		t.Errorf("done task fill missing")
	}
	if !strings.Contains(svg, `fill="#bfc7ff"`) {
		t.Errorf("active task fill missing")
	}
	if !strings.Contains(svg, `fill="red"`) {
		t.Errorf("crit task fill missing")
	}
	if !strings.Contains(svg, `fill="#8a90dd"`) {
		t.Errorf("normal task fill missing")
	}
	if !strings.Contains(svg, `stroke="#ff8888"`) {
		t.Errorf("crit stroke missing")
	}
}

func TestRender_LabelsOutsideTheBar(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A very long task description that cannot fit on a one day bar :a1, 2014-01-01, 1d\n filler :b1, 2014-01-01, 120d\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `text-anchor="start"`) && !strings.Contains(svg, `text-anchor="end"`) {
		t.Errorf("long labels must move outside the bar: %s", svg)
	}
}

func TestRender_ExcludedDays(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    excludes weekends
    A :a1, 2014-01-06, 5d
    B :b1, 2014-01-20, 5d
`)
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `class="exclude-range"`) {
		t.Errorf("excluded weekends should be shaded: %s", svg)
	}
}

func TestRender_DarkTheme(t *testing.T) {
	d := mustParse(t, sample)
	th := render.DefaultTheme(true)
	th.Background = "#161b22"
	svg := mustRender(t, d, th)
	if !strings.Contains(svg, th.Background) {
		t.Errorf("dark background missing")
	}
	if !strings.Contains(svg, "#f9fffe") {
		t.Errorf("dark title colour missing")
	}
}

func TestRender_EmptyDiagram(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, "<svg") {
		t.Fatal("expected an svg")
	}
}

func TestRender_NilDiagram(t *testing.T) {
	if _, err := Render(nil, render.DefaultTheme(false)); err == nil {
		t.Fatal("expected an error")
	}
}

func TestRender_VertMarker(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 10d\n Release :vert, v1, 2014-01-05, 0d\n B :b1, 2014-01-02, 3d\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `class="vert"`) {
		t.Errorf("vert marker missing: %s", svg)
	}
}

func TestRender_CompactDisplayMode(t *testing.T) {
	src := `gantt
    dateFormat YYYY-MM-DD
    displayMode compact
    section S
    A :a1, 2014-01-01, 5d
    B :b1, 2014-01-01, 5d
    C :c1, 2014-01-20, 5d
`
	d := mustParse(t, src)
	if d.DisplayMode != "compact" {
		t.Fatalf("displayMode = %q", d.DisplayMode)
	}
	svg := mustRender(t, d, render.DefaultTheme(false))
	// Two overlapping tasks need two rows; C shares row 0.
	if d.Tasks[0].Order != 0 || d.Tasks[1].Order != 1 || d.Tasks[2].Order != 0 {
		t.Errorf("orders = %d %d %d", d.Tasks[0].Order, d.Tasks[1].Order, d.Tasks[2].Order)
	}
	// 2 rows instead of 3.
	if !strings.Contains(svg, `height="148.00"`) {
		t.Errorf("compact height should be 100 + 2*24, got %s", svg[:180])
	}
}

func TestRender_WeekdayTickInterval(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n axisFormat %Y-%m-%d\n weekday monday\n tickInterval 1week\n A :a1, 2014-01-01, 40d\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	// The first Monday after 2014-01-01 is the 6th.
	if !strings.Contains(svg, ">2014-01-06<") {
		t.Errorf("weekly ticks should start on a Monday: %s", svg)
	}
}

func TestRender_TodayMarkerOpacity(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n todayMarker stroke-width:5px,stroke:#f00,opacity:0.5\n A :a1, 2014-01-01, 60d\n")
	d.Now = time.Date(2014, 1, 10, 0, 0, 0, 0, time.Local)
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, `opacity="0.50"`) || !strings.Contains(svg, `stroke="#f00"`) {
		t.Errorf("todayMarker style not applied: %s", svg)
	}
}

func TestRender_LinkAddsClickableClass(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 5d\n click a1 href \"https://example.com\"\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, "clickable") {
		t.Errorf("linked tasks get mermaid's clickable class: %s", svg)
	}
}

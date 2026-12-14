package gantt

import (
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

func mustParse(t *testing.T, src string) *Diagram {
	t.Helper()
	d, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	return d
}

const docsExample = `gantt
    title A Gantt Diagram
    dateFormat YYYY-MM-DD
    section Section
        A task          :a1, 2014-01-01, 30d
        Another task    :after a1, 20d
    section Another
        Task in Another :2014-01-12, 12d
        another task    :24d
`

func TestParse_DocsExample(t *testing.T) {
	d := mustParse(t, docsExample)
	if d.Title != "A Gantt Diagram" {
		t.Errorf("title = %q", d.Title)
	}
	if d.DateFormat != "YYYY-MM-DD" {
		t.Errorf("dateFormat = %q", d.DateFormat)
	}
	if len(d.Tasks) != 4 {
		t.Fatalf("tasks = %d, want 4", len(d.Tasks))
	}
	if got := d.Sections; len(got) != 2 || got[0] != "Section" || got[1] != "Another" {
		t.Errorf("sections = %v", got)
	}

	a1 := d.Tasks[0]
	if a1.ID != "a1" || a1.Text != "A task" || a1.Section != "Section" {
		t.Errorf("first task = %+v", a1)
	}
	if want := "2014-01-01"; a1.Start.Format("2006-01-02") != want {
		t.Errorf("a1 start = %v", a1.Start)
	}
	if want := "2014-01-31"; a1.End.Format("2006-01-02") != want {
		t.Errorf("a1 end = %v", a1.End)
	}

	another := d.Tasks[1]
	if another.ID != "task1" {
		t.Errorf("auto id = %q, want task1", another.ID)
	}
	if !another.Start.Equal(a1.End) {
		t.Errorf("after a1 start = %v, want %v", another.Start, a1.End)
	}
	if want := "2014-02-20"; another.End.Format("2006-01-02") != want {
		t.Errorf("after a1 end = %v", another.End)
	}

	// `:2014-01-12, 12d` and `:24d` (relative to the previous task).
	if want := "2014-01-12"; d.Tasks[2].Start.Format("2006-01-02") != want {
		t.Errorf("task 3 start = %v", d.Tasks[2].Start)
	}
	if want := "2014-01-24"; d.Tasks[3].Start.Format("2006-01-02") != want {
		t.Errorf("task 4 start = %v, want %v", d.Tasks[3].Start, want)
	}
	for i, task := range d.Tasks {
		if task.Order != i {
			t.Errorf("task %d order = %d", i, task.Order)
		}
	}
}

func TestParse_Tags(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    section S
    done task      :done, d1, 2014-01-01, 2d
    active task    :active, a1, 2014-01-03, 2d
    crit task      :crit, c1, 2014-01-05, 2d
    done crit      :crit, done, dc1, 2014-01-07, 2d
    milestone      :milestone, m1, 2014-01-09, 0d
`)
	for _, task := range d.Tasks {
		if strings.TrimSpace(task.Text) == "" {
			t.Errorf("task text lost its description: %+v", task)
		}
	}
	if !d.Tasks[0].Done || !d.Tasks[1].Active || !d.Tasks[2].Crit || !d.Tasks[3].Crit || !d.Tasks[3].Done || !d.Tasks[4].Milestone {
		t.Fatalf("tags not decoded: %+v", d.Tasks)
	}
	if d.Tasks[0].ID != "d1" || d.Tasks[1].ID != "a1" || d.Tasks[4].ID != "m1" {
		t.Errorf("ids: %q %q %q", d.Tasks[0].ID, d.Tasks[1].ID, d.Tasks[4].ID)
	}
	if !d.Tasks[4].Start.Equal(d.Tasks[4].End) {
		t.Errorf("0d milestone should have equal start and end")
	}
}

func TestParse_Durations(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    A :a, 2014-01-01, 24h
    B :b, 2014-01-05, 2w
    C :c, 2014-02-01, 1M
    D :d, 2014-01-01, 1y
    E :e, 2014-01-01, 30m
    F :f, 2014-01-01, 10s
    G :g, 2014-01-01, 500ms
`)
	want := map[string]string{
		"a": "2014-01-02 00:00",
		"b": "2014-01-19 00:00",
		"c": "2014-03-01 00:00",
		"d": "2015-01-01 00:00",
		"e": "2014-01-01 00:30",
		"f": "2014-01-01 00:00",
		"g": "2014-01-01 00:00",
	}
	for _, task := range d.Tasks {
		if got := task.End.Format("2006-01-02 15:04"); got != want[task.ID] {
			t.Errorf("%s end = %s, want %s", task.ID, got, want[task.ID])
		}
	}
	if d.Tasks[5].End.Sub(d.Tasks[5].Start) != 10*time.Second {
		t.Errorf("10s duration = %v", d.Tasks[5].End.Sub(d.Tasks[5].Start))
	}
}

func TestParse_AfterAndUntil(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    A :a1, 2014-01-01, 10d
    B :after a1, 5d
    C :c1, 2014-01-02, 3d
    D :d1, 2014-01-01, until c1
`)
	if want := "2014-01-11"; d.Tasks[1].Start.Format("2006-01-02") != want {
		t.Errorf("after a1 start = %v", d.Tasks[1].Start)
	}
	if want := "2014-01-02"; d.Tasks[3].End.Format("2006-01-02") != want {
		t.Errorf("until c1 end = %v", d.Tasks[3].End)
	}
}

func TestParse_AfterUnknownFallsBackToToday(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A :after nope, 2d\n")
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	if !d.Tasks[0].Start.Equal(today) {
		t.Errorf("unknown after start = %v, want today %v", d.Tasks[0].Start, today)
	}
}

// TestParse_ExcludesWeekends ports ganttDb.fixTaskDates: excluded days push
// the end to the right while the bar keeps the last un-extended end.
func TestParse_ExcludesWeekends(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    excludes weekends
    A :a1, 2014-01-06, 5d
`)
	task := d.Tasks[0]
	// Mon 6th + 5d lands on Sat 11th, which is a weekend; the task ends on
	// Mon 13th.
	if want := "2014-01-13"; task.End.Format("2006-01-02") != want {
		t.Errorf("end = %v, want %v", task.End, want)
	}
	if !task.HasRenderEnd {
		t.Fatal("renderEndTime not set")
	}
	if want := "2014-01-11"; task.RenderEnd.Format("2006-01-02") != want {
		t.Errorf("renderEnd = %v, want %v", task.RenderEnd, want)
	}
	if task.ManualEnd {
		t.Error("a duration end must not be flagged as manual")
	}
}

// TestParse_ExcludesSkipsManualEnd: a task whose end is written as a date is
// never extended (ganttDb.checkTaskDates returns early).
func TestParse_ExcludesSkipsManualEnd(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    excludes weekends
    A :a1, 2014-01-06, 2014-01-11
`)
	if want := "2014-01-11"; d.Tasks[0].End.Format("2006-01-02") != want {
		t.Errorf("manual end = %v, want %v", d.Tasks[0].End, want)
	}
	if d.Tasks[0].HasRenderEnd {
		t.Error("manual end should not get a render end")
	}
}

func TestParse_ExcludesSpecificDayAndIncludes(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    excludes 2014-01-10, sunday
    includes 2014-01-12
    A :a1, 2014-01-09, 3d
`)
	// Thu 9th + 3d = Sun 12th; Fri 10th is excluded, the Sunday is
	// re-included, so the task ends on Mon 13th.
	if want := "2014-01-13"; d.Tasks[0].End.Format("2006-01-02") != want {
		t.Errorf("end = %v, want %v", d.Tasks[0].End, want)
	}
}

func TestParse_WeekendFriday(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    weekend friday
    excludes weekends
    A :a1, 2014-01-09, 2d
`)
	// Thu 9th + 2d = Sat 11th; Fri and Sat are the weekend here, so the task
	// ends on Mon 13th.
	if want := "2014-01-13"; d.Tasks[0].End.Format("2006-01-02") != want {
		t.Errorf("end = %v, want %v", d.Tasks[0].End, want)
	}
}

func TestParse_InclusiveEndDates(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    inclusiveEndDates
    A :a1, 2014-01-01, 2014-01-05
`)
	// The end date is inclusive, so mermaid adds a day.
	if want := "2014-01-06"; d.Tasks[0].End.Format("2006-01-02") != want {
		t.Errorf("end = %v, want %v", d.Tasks[0].End, want)
	}
}

func TestParse_TodayMarkerAndAxisFormat(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    axisFormat %d/%m
    todayMarker stroke-width:5px,stroke:#f00
    tickInterval 1week
    A :a1, 2014-01-01, 2d
`)
	if d.AxisFormat != "%d/%m" {
		t.Errorf("axisFormat = %q", d.AxisFormat)
	}
	if d.TodayMarker != "stroke-width:5px,stroke:#f00" {
		t.Errorf("todayMarker = %q", d.TodayMarker)
	}
	if d.TickInterval != "1week" {
		t.Errorf("tickInterval = %q", d.TickInterval)
	}
}

func TestParse_CommentsFrontMatterAndAccDescr(t *testing.T) {
	d := mustParse(t, `---
title: front matter title
---
gantt
    %% a comment
    title Real title
    accTitle: accessible title
    accDescr {
      two
      lines
    }
    dateFormat YYYY-MM-DD
    A :a1, 2014-01-01, 2d
`)
	if d.Title != "Real title" {
		t.Errorf("title = %q", d.Title)
	}
	if d.AccTitle != "accessible title" {
		t.Errorf("accTitle = %q", d.AccTitle)
	}
	if d.AccDescr != "two\nlines" {
		t.Errorf("accDescr = %q", d.AccDescr)
	}
	if len(d.Tasks) != 1 {
		t.Errorf("tasks = %d", len(d.Tasks))
	}
}

func TestParse_MultiLineTaskText(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A task<br>with two lines :a1, 2014-01-01, 2d\n")
	if d.Tasks[0].Text != "A task<br>with two lines" {
		t.Errorf("text = %q", d.Tasks[0].Text)
	}
}

func TestParse_ClickLink(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    A :a1, 2014-01-01, 2d
    click a1 href "https://example.com"
`)
	if d.Links["a1"] != "https://example.com" {
		t.Errorf("links = %v", d.Links)
	}
	if d.Tasks[0].Link != "https://example.com" {
		t.Errorf("task link = %q", d.Tasks[0].Link)
	}
}

func TestParse_Errors(t *testing.T) {
	cases := map[string]string{
		"missing colon":   "gantt\n dateFormat YYYY-MM-DD\n just a stray line\n",
		"too many fields": "gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 2014-01-02, extra\n",
		"bad date":        "gantt\n dateFormat YYYY-MM-DD\n A :a1, not-a-date, 2d\n",
		"bad weekend":     "gantt\n weekend monday\n",
		"unknown weekday": "gantt\n weekday funday\n",
		"not a gantt":     "pie\n\"a\" : 1\n",
	}
	for name, src := range cases {
		if _, err := Parse(src); err == nil {
			t.Errorf("%s: expected an error", name)
		} else if !strings.Contains(err.Error(), "line") {
			t.Errorf("%s: error should carry a line number: %v", name, err)
		}
	}
}

func TestParse_EmptyDiagram(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n")
	if len(d.Tasks) != 0 {
		t.Fatalf("tasks = %d", len(d.Tasks))
	}
}

func TestParse_VertDoesNotConsumeARow(t *testing.T) {
	d := mustParse(t, `gantt
    dateFormat YYYY-MM-DD
    A :a1, 2014-01-01, 10d
    Release :vert, v1, 2014-01-05, 0d
    B :b1, 2014-01-02, 2d
`)
	var vert *Task
	for _, task := range d.Tasks {
		if task.Vert {
			vert = task
		}
	}
	if vert == nil {
		t.Fatal("vert task missing")
	}
	if vert.Order != -1 {
		t.Errorf("vert order = %d, want -1", vert.Order)
	}
	if d.Tasks[2].Order != 1 {
		t.Errorf("row order after a vert marker = %d, want 1", d.Tasks[2].Order)
	}
}

func TestParse_UnixDateFormat(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat X\n A :a1, 1389225600, 3d\n")
	if got := d.Tasks[0].Start.Unix(); got != 1389225600 {
		t.Errorf("start = %v (%d)", d.Tasks[0].Start, got)
	}
	if got := d.Tasks[0].End.Sub(d.Tasks[0].Start); got != 72*time.Hour {
		t.Errorf("duration = %v", got)
	}
}

func TestParse_UntilUnknownFallsBackToToday(t *testing.T) {
	d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 2d\n B :b1, 2014-01-10, until nope\n")
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	if !d.Tasks[1].End.Equal(today) {
		t.Errorf("until unknown end = %v, want today", d.Tasks[1].End)
	}
}

func TestParse_TopAxisToggle(t *testing.T) {
	if d := mustParse(t, "gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 2d\n"); d.TopAxis {
		t.Error("the top axis should be off by default")
	}
	if d := mustParse(t, "gantt\n topAxis\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 2d\n"); !d.TopAxis {
		t.Error("bare `topAxis` should enable the top axis")
	}
	if d := mustParse(t, "gantt\n topAxis false\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 2d\n"); d.TopAxis {
		t.Error("`topAxis false` should disable the top axis")
	}
}

func TestParse_KeywordCaseAndIndent(t *testing.T) {
	d := mustParse(t, "  GANTT\n\tDATEFORMAT YYYY-MM-DD\n  TITLE Cases\n  SECTION S\n  A :a1, 2014-01-01, 2d\n")
	if d.Title != "Cases" || len(d.Sections) != 1 || len(d.Tasks) != 1 {
		t.Fatalf("case-insensitive keywords failed: %+v", d)
	}
}

func TestParse_TaskWithFourFieldsIsRejected(t *testing.T) {
	_, err := Parse("gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 2014-01-05, 2d\n")
	if err == nil || !strings.Contains(err.Error(), "too many task fields") {
		t.Fatalf("err = %v", err)
	}
}

// TestParseRender_MalformedInputsNeverPanic feeds truncated and odd input to
// both halves of the package.
func TestParseRender_MalformedInputsNeverPanic(t *testing.T) {
	inputs := []string{
		"", "gantt", "gantt\n:", "gantt\n:\n:", "gantt\n dateFormat",
		"gantt\n dateFormat YYYY-MM-DD\n A :", "gantt\n A :a1,,,",
		"gantt\n A :a1, 2014-01-01", "gantt\n A :after a, 2d\n B :after b, 2d",
		"gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 999999999999y",
		"gantt\n section\n A :a1, 2014-01-01, 2d", "gantt\n click\n",
		"gantt\n dateFormat YYYY-MM-DD\n A :a1, 2014-01-01, 2d\n click a1 href\n",
		"gantt\n excludes weekends\n A :a1, 2014-01-01, 1d",
	}
	for _, src := range inputs {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic on %q: %v", src, r)
				}
			}()
			d, err := Parse(src)
			if err != nil {
				return
			}
			if _, err := Render(d, render.DefaultTheme(false)); err != nil {
				t.Logf("render error for %q: %v", src, err)
			}
		}()
	}
}

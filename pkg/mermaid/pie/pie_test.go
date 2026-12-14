package pie

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// mustParse parses or fails the test.
func mustParse(t *testing.T, src string) *Diagram {
	t.Helper()
	d, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse(%q): %v", src, err)
	}
	return d
}

// mustRender renders and asserts MyGo can rasterise the result.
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

func TestParse_Simple(t *testing.T) {
	d := mustParse(t, "pie\n  \"ash\" : 60\n  \"bat\" : 40\n")
	if got := len(d.Sections); got != 2 {
		t.Fatalf("sections = %d, want 2", got)
	}
	if d.Sections[0].Label != "ash" || d.Sections[0].Value != 60 {
		t.Errorf("first section = %+v", d.Sections[0])
	}
	if d.Sections[1].Label != "bat" || d.Sections[1].Value != 40 {
		t.Errorf("second section = %+v", d.Sections[1])
	}
	if d.ShowData {
		t.Error("showData should default to false")
	}
}

func TestParse_ShowData(t *testing.T) {
	d := mustParse(t, "pie showData\n \"ash\" : 60\n \"bat\" : 40\n")
	if !d.ShowData {
		t.Fatal("showData not set")
	}
}

func TestParse_Title(t *testing.T) {
	d := mustParse(t, "pie title a 60/40 pie\n \"ash\" : 60\n \"bat\" : 40\n")
	if d.Title != "a 60/40 pie" {
		t.Errorf("title = %q", d.Title)
	}
	d = mustParse(t, "pie\n title Pets adopted by volunteers\n \"Dogs\" : 386\n")
	if d.Title != "Pets adopted by volunteers" {
		t.Errorf("title on its own line = %q", d.Title)
	}
}

func TestParse_CommentsAndBlankLines(t *testing.T) {
	d := mustParse(t, "pie\n%% a comment\n\n \"ash\" : 60  %% trailing\n \"bat\" : 40\n")
	if len(d.Sections) != 2 {
		t.Fatalf("sections = %+v", d.Sections)
	}
}

func TestParse_AccTitleAndDescr(t *testing.T) {
	d := mustParse(t, "pie title a neat chart\naccTitle: a neat acc title\naccDescr: a neat description\n\"ash\" : 60\n")
	if d.Title != "a neat chart" || d.AccTitle != "a neat acc title" || d.AccDescr != "a neat description" {
		t.Fatalf("got %+v", d)
	}
	d = mustParse(t, "pie title t\naccDescr {\n  a neat description\n  on multiple lines\n}\n\"ash\" : 60\n")
	if d.AccDescr != "a neat description\non multiple lines" {
		t.Fatalf("multiline accDescr = %q", d.AccDescr)
	}
}

func TestParse_Decimal(t *testing.T) {
	d := mustParse(t, "pie\n \"ash\" : 60.67\n \"bat\" : 40\n")
	if d.Sections[0].Value != 60.67 {
		t.Fatalf("value = %v", d.Sections[0].Value)
	}
}

func TestParse_NegativeValueIsAnErrorWithLine(t *testing.T) {
	_, err := Parse("pie title Default text position: Animal adoption\n accTitle: simple pie char demo\n accDescr: three sections\n \"dogs\" : -60.67\n \"rats\" : 40.12\n")
	if err == nil {
		t.Fatal("expected an error for a negative value")
	}
	msg := err.Error()
	if !strings.Contains(msg, "line 4") {
		t.Errorf("error should carry the line number: %v", msg)
	}
	if !strings.Contains(msg, `"dogs" has invalid value: -60.67`) {
		t.Errorf("error should match mermaid's wording: %v", msg)
	}
}

func TestParse_ZeroValue(t *testing.T) {
	d := mustParse(t, "pie title Default text position: Animal adoption\n accTitle: simple pie char demo\n accDescr: pie chart with 3 sections\n  \"dogs\" : 0\n \"rats\" : 40.12\n")
	if d.Sections[0].Value != 0 {
		t.Fatalf("value = %v", d.Sections[0].Value)
	}
	if d.Title != "Default text position: Animal adoption" {
		t.Errorf("title = %q", d.Title)
	}
}

func TestParse_UnsafeProperties(t *testing.T) {
	d := mustParse(t, "pie title Unsafe props test\n\"__proto__\" : 386\n\"constructor\" : 85\n\"prototype\" : 15")
	var labels []string
	for _, s := range d.Sections {
		labels = append(labels, s.Label)
	}
	want := []string{"__proto__", "constructor", "prototype"}
	if strings.Join(labels, ",") != strings.Join(want, ",") {
		t.Fatalf("labels = %v, want %v", labels, want)
	}
}

func TestParse_MissingColon(t *testing.T) {
	_, err := Parse("pie\n\"ash\" 60\n")
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("err = %v", err)
	}
}

func TestParse_NotAPie(t *testing.T) {
	if _, err := Parse("gantt\n section A\n"); err == nil {
		t.Fatal("expected an error for a non-pie diagram")
	}
	if _, err := Parse(""); err == nil {
		t.Fatal("expected an error for empty input")
	}
}

func TestParse_DuplicateLabelKeepsFirst(t *testing.T) {
	d := mustParse(t, "pie\n\"a\" : 10\n\"a\" : 90\n")
	if len(d.Sections) != 1 || d.Sections[0].Value != 10 {
		t.Fatalf("sections = %+v", d.Sections)
	}
}

// TestRender_DocsExample renders the pie chart from docs/syntax/pie.md.
func TestRender_DocsExample(t *testing.T) {
	src := `pie title Pets adopted by volunteers
    "Dogs" : 386
    "Cats" : 85
    "Rats" : 15
`
	d := mustParse(t, src)
	svg := mustRender(t, d, render.DefaultTheme(false))

	for _, want := range []string{"Pets adopted by volunteers", "79%", "17%", "3%", "Dogs", "Cats", "Rats", `class="pieCircle"`} {
		if !strings.Contains(svg, want) {
			t.Errorf("SVG is missing %q", want)
		}
	}
	// Three slices + three legend rectangles.
	if got := strings.Count(svg, `class="pieCircle"`); got != 3 {
		t.Errorf("pieCircle count = %d, want 3", got)
	}
	if got := strings.Count(svg, `class="legend"`); got != 3 {
		t.Errorf("legend count = %d, want 3", got)
	}
}

func TestRender_ShowDataLegend(t *testing.T) {
	d := mustParse(t, "pie showData\n\"Dogs\" : 386\n\"Cats\" : 85\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, "Dogs [386]") {
		t.Errorf("legend should show the value: %s", svg)
	}
}

// TestRender_SliceOrderAndColors ports pieRenderer.spec.ts: slices keep input
// order and a hidden slice still consumes its palette entry.
func TestRender_SliceOrderAndColors(t *testing.T) {
	d := mustParse(t, "pie\n\"A\" : 10\n\"B\" : 100\n\"C\" : 0.1\n\"D\" : 50\n")
	th := render.DefaultTheme(false)
	svg := mustRender(t, d, th)

	if strings.Contains(svg, `class="pieCircle" fill="#e15759"`) {
		// Not conclusive on its own; the explicit index check below is.
	}
	var fills []string
	for _, part := range strings.Split(svg, `class="pieCircle"`)[:3] {
		idx := strings.LastIndex(part, `fill="`)
		if idx < 0 {
			continue
		}
		rest := part[idx+len(`fill="`):]
		fills = append(fills, rest[:strings.Index(rest, `"`)])
	}
	if len(fills) != 3 {
		t.Fatalf("expected 3 drawn slices, got %d", len(fills))
	}
	// A -> palette[0], B -> palette[1], D -> palette[3]; C is dropped but
	// still owns palette[2].
	want := []string{th.Palette[0], th.Palette[1], th.Palette[3]}
	for i := range want {
		if fills[i] != want[i] {
			t.Errorf("slice %d fill = %s, want %s", i, fills[i], want[i])
		}
	}
	// C is below 1% so it is not drawn, but it is still listed in the legend.
	if strings.Count(svg, `class="pieCircle"`) != 3 {
		t.Errorf("dropped slice should not be drawn")
	}
	if strings.Count(svg, `class="legend"`) != 4 {
		t.Errorf("legend should still list all four sections")
	}
}

func TestRender_EmptyDiagramDoesNotPanic(t *testing.T) {
	d := mustParse(t, "pie\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, "pieOuterCircle") {
		t.Errorf("expected the outer ring only")
	}
}

func TestRender_AllZeroValuesDoesNotPanic(t *testing.T) {
	d := mustParse(t, "pie\n\"a\" : 0\n\"b\" : 0\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if strings.Contains(svg, `class="pieCircle"`) {
		t.Error("no slice should be drawn when every value is zero")
	}
}

func TestRender_DarkTheme(t *testing.T) {
	d := mustParse(t, "pie title Dark\n\"A\" : 1\n\"B\" : 2\n")
	th := render.DefaultTheme(true)
	svg := mustRender(t, d, th)
	if !strings.Contains(svg, th.NodeText) {
		t.Errorf("dark theme should use its text colour %s: %s", th.NodeText, svg)
	}
	if !strings.Contains(svg, th.Palette[0]) || !strings.Contains(svg, th.Palette[1]) {
		t.Errorf("dark theme palette not used")
	}
}

func TestRender_LegendPositions(t *testing.T) {
	for _, pos := range []string{"right", "left", "top", "bottom", "center"} {
		d := mustParse(t, "pie title T\n\"A\" : 3\n\"B\" : 2\n\"C\" : 1\n")
		d.Config.LegendPosition = pos
		svg := mustRender(t, d, render.DefaultTheme(false))
		if !strings.Contains(svg, "<svg") {
			t.Fatalf("%s: empty svg", pos)
		}
	}
}

func TestRender_DonutAndTextPosition(t *testing.T) {
	d := mustParse(t, "pie\n\"A\" : 1\n\"B\" : 1\n")
	d.Config.DonutHole = 0.5
	d.Config.TextPosition = 0.5
	svg := mustRender(t, d, render.DefaultTheme(false))
	if strings.Count(svg, `class="pieCircle"`) != 2 {
		t.Fatalf("expected 2 slices")
	}
	// A donut wedge has a second arc back along the inner radius.
	if !strings.Contains(svg, "A92.50,92.50") {
		t.Errorf("donut inner radius missing: %s", svg)
	}
}

func TestRender_NilDiagram(t *testing.T) {
	if _, err := Render(nil, render.DefaultTheme(false)); err == nil {
		t.Fatal("expected an error for a nil diagram")
	}
}

func TestRender_FullCircle(t *testing.T) {
	d := mustParse(t, "pie\n\"only\" : 5\n")
	svg := mustRender(t, d, render.DefaultTheme(false))
	if !strings.Contains(svg, "A185.00,185.00 0 1 1") {
		t.Errorf("a single slice must be drawn as a full circle arc: %s", svg)
	}
	if !strings.Contains(svg, "100%") {
		t.Errorf("single slice should be labelled 100%%")
	}
}

// TestParseRender_MalformedInputsNeverPanic feeds truncated and odd input to
// both halves of the package.
func TestParseRender_MalformedInputsNeverPanic(t *testing.T) {
	inputs := []string{
		"", "pie", "pie showData", "pie title", "pie\n\"a\"", "pie\n\"a\" :",
		"pie\n\"a\" : ", "pie\n\"unterminated : 3", "pie\n: 3", "pie\n\"a\" : 1e999",
		"pie\n%%", "pie\naccDescr {", "pie\n\"a\" : 1\n\"b\" : -1",
		"pie\ntitle\n\"a\":1", "pie \"a\" : 1",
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

package erdiagram

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// renderOne parses and renders src, returning the SVG.
func renderOne(t *testing.T, src string) string {
	t.Helper()
	d, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	svg, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ui.ParseSVG() error = %v\n%s", err, svg)
	}
	return svg
}

func TestRender_DocsSamples(t *testing.T) {
	cases := map[string]string{
		"basic":      docsBasic,
		"attributes": docsAttributes,
		"keys":       docsKeys,
		"aliases":    docsAliases,
		"direction": `erDiagram
    direction LR
    CUSTOMER ||--o{ ORDER : places
    ORDER ||--|{ LINE-ITEM : contains
    CUSTOMER {
        string name
        string custNumber
        string sector
    }
`,
		"classes": `erDiagram
    direction TB
    CAR:::someclass {
        string registrationNumber
        string make
    }
    PERSON:::someclass {
        string firstName
        string lastName
    }
    HOUSE:::someclass
    classDef someclass fill:#f96
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			svg := renderOne(t, src)
			if !strings.HasPrefix(svg, `<svg xmlns=`) {
				t.Fatalf("not an SVG document: %.80s", svg)
			}
		})
	}
}

func TestRender_EntityTableContent(t *testing.T) {
	svg := renderOne(t, docsKeys)
	for _, want := range []string{
		">CAR<", ">PERSON<", ">registrationNumber<", ">driversLicense<",
		">string(99)<", ">Only 99 characters are allowed<", ">PK<", ">UK<",
		">string[]<",
	} {
		if !strings.Contains(svg, want) {
			t.Fatalf("SVG is missing %q", want)
		}
	}
}

func TestRender_RelationshipLabelsAndDashes(t *testing.T) {
	svg := renderOne(t, docsBasic)
	for _, want := range []string{">places<", ">contains<", ">uses<"} {
		if !strings.Contains(svg, want) {
			t.Fatalf("SVG is missing the label %q", want)
		}
	}
	// `CUSTOMER }|..|{ DELIVERY-ADDRESS` is the only non identifying line.
	if !strings.Contains(svg, `stroke-dasharray="8,8"`) {
		t.Fatal("SVG has no dashed relationship line")
	}
}

func TestRender_Markers(t *testing.T) {
	// Exact marker geometry, so a regression in the crow's foot tables is
	// visible: the values are markers.js' coordinates with refX/refY removed.
	const (
		tickStart      = `M9.00,-9.00L9.00,9.00`
		tick2Start     = `M15.00,-9.00L15.00,9.00`
		tickEnd        = `M-9.00,-9.00L-9.00,9.00`
		tick2End       = `M-15.00,-9.00L-15.00,9.00`
		fanStart       = `M-18.00,0 Q0,-18.00 18.00,0 Q0,18.00 -18.00,0`
		fanTickEnd     = `M-24.00,-9.00L-24.00,9.00`
		circleStart    = `cx="21.00"`
		circleEnd      = `cx="-21.00"`
		fanCircleStart = `cx="30.00"`
		fanCircleEnd   = `cx="-30.00"`
	)
	cases := []struct {
		op      string
		want    []string
		notWant []string
		dashed  bool
	}{
		// ||--o{ : only one at the start, zero or more at the end.
		{"||--o{", []string{tickStart, tick2Start, fanStart, fanCircleEnd},
			[]string{tickEnd, circleStart, circleEnd, fanCircleStart}, false},
		// |o--o| : zero or one at both ends.
		{"|o--o|", []string{tickStart, circleStart, tickEnd, circleEnd},
			[]string{tick2Start, fanStart}, false},
		// }o--o{ : zero or more at both ends.
		{"}o--o{", []string{fanStart, fanCircleStart, fanCircleEnd},
			[]string{tickStart, tick2Start, tickEnd}, false},
		// ||--|{ : only one plus one or more (crow's foot with a tick).
		{"||--|{", []string{tickStart, tick2Start, fanStart, fanTickEnd},
			[]string{circleStart, fanCircleEnd}, false},
		// |{--|| : one or more at the start, only one at the end.
		{"|{--||", []string{fanStart, `M24.00,-9.00L24.00,9.00`, tickEnd, tick2End},
			[]string{circleStart, fanCircleEnd}, false},
		// Non identifying line.
		{"||..o{", []string{tickStart, tick2Start, fanStart, fanCircleEnd}, nil, true},
		{"||-.|{", []string{tickStart, tick2Start, fanStart, fanTickEnd}, nil, true},
		{"||.-o{", []string{tickStart, tick2Start, fanStart, fanCircleEnd}, nil, true},
	}
	for _, c := range cases {
		t.Run(c.op, func(t *testing.T) {
			svg := renderOne(t, "erDiagram\nA "+c.op+" B : rel\n")
			for _, want := range c.want {
				if !strings.Contains(svg, want) {
					t.Fatalf("%s: missing %q\n%s", c.op, want, svg)
				}
			}
			for _, notWant := range c.notWant {
				if strings.Contains(svg, notWant) {
					t.Fatalf("%s: unexpected %q\n%s", c.op, notWant, svg)
				}
			}
			if got := strings.Contains(svg, `stroke-dasharray="8,8"`); got != c.dashed {
				t.Fatalf("%s: dashed = %v, want %v", c.op, got, c.dashed)
			}
		})
	}
}

func TestRender_MDParentDrawsNoMarker(t *testing.T) {
	// `u` is Mermaid's MD_PARENT cardinality: erDb.ts emits "md_parent" as an
	// arrow type, edgeMarker.ts does not know it, so nothing is drawn there
	// while the other end keeps its marker.
	svg := renderOne(t, "erDiagram\nA u--o{ B : rel\n")
	for _, notWant := range []string{`M9.00,-9.00L9.00,9.00`, `M15.00,-9.00L15.00,9.00`,
		`M24.00,-9.00L24.00,9.00`, `cx="21.00"`, `cx="30.00"`} {
		if strings.Contains(svg, notWant) {
			t.Fatalf("md_parent should draw nothing, found %q\n%s", notWant, svg)
		}
	}
	if !strings.Contains(svg, `M-18.00,0 Q0,-18.00 18.00,0`) {
		t.Fatalf("the zero-or-more end is missing\n%s", svg)
	}
}

func TestRender_DirectionAffectsLayout(t *testing.T) {
	tb := renderOne(t, "erDiagram\ndirection TB\nA ||--|| B : rel\nB ||--|| C : rel\n")
	lr := renderOne(t, "erDiagram\ndirection LR\nA ||--|| B : rel\nB ||--|| C : rel\n")
	tbW, tbH := svgSize(t, tb)
	lrW, lrH := svgSize(t, lr)
	if tbH <= tbW {
		t.Fatalf("TB diagram should be taller than wide, got %.1fx%.1f", tbW, tbH)
	}
	if lrW <= lrH {
		t.Fatalf("LR diagram should be wider than tall, got %.1fx%.1f", lrW, lrH)
	}
}

// svgSize reads the width and height attributes of a rendered document.
func svgSize(t *testing.T, svg string) (float64, float64) {
	t.Helper()
	head := svg[:strings.Index(svg, ">")]
	m := regexp.MustCompile(`width="([-\d.]+)" height="([-\d.]+)"`).FindStringSubmatch(head)
	if m == nil {
		t.Fatalf("SVG has no width/height: %.120s", head)
	}
	w, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		t.Fatalf("width %q: %v", m[1], err)
	}
	h, err := strconv.ParseFloat(m[2], 64)
	if err != nil {
		t.Fatalf("height %q: %v", m[2], err)
	}
	return w, h
}

func TestRender_Title(t *testing.T) {
	svg := renderOne(t, "erDiagram\ntitle: Order example\nCUSTOMER ||--o{ ORDER : places\n")
	if !strings.Contains(svg, ">Order example<") {
		t.Fatalf("SVG is missing the title\n%s", svg)
	}
}

func TestRender_SelfRelationship(t *testing.T) {
	renderOne(t, "erDiagram\nNODE ||--o{ NODE : \"leads to\"\n")
}

func TestRender_Styles(t *testing.T) {
	svg := renderOne(t, "erDiagram\nid1||--||id2 : label\nstyle id1 fill:#f9f,stroke:#333,stroke-width:4px\n")
	if !strings.Contains(svg, `fill="#f9f"`) {
		t.Fatalf("entity fill was not applied\n%s", svg)
	}
	if !strings.Contains(svg, `stroke-width="4.00"`) {
		t.Fatalf("stroke-width was not applied\n%s", svg)
	}
}

func TestRender_EmptyAndErrors(t *testing.T) {
	if _, err := Render(nil, render.DefaultTheme(false)); err == nil {
		t.Fatal("Render(nil) should fail")
	}
	empty, err := Render(&Diagram{}, render.DefaultTheme(false))
	if err != nil {
		t.Fatalf("Render(empty) error = %v", err)
	}
	if _, err := ui.ParseSVG([]byte(empty)); err != nil {
		t.Fatalf("empty document is not valid SVG: %v", err)
	}
	bad := &Diagram{
		Entities:  []*Entity{{ID: "a"}},
		Relations: []*Relationship{{EntityA: "a", EntityB: "missing"}},
	}
	if _, err := Render(bad, render.DefaultTheme(false)); err == nil {
		t.Fatal("Render() should reject a relationship to an unknown entity")
	}
}

func TestRender_DarkTheme(t *testing.T) {
	d, err := Parse(docsAttributes)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	svg, err := Render(d, render.DefaultTheme(true))
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ui.ParseSVG() error = %v", err)
	}
}

// TestRender_WriteTestdata refreshes testdata/*.svg for review. It only runs
// when ERDIAGRAM_WRITE_TESTDATA is set, so a normal `go test` stays hermetic:
//
//	ERDIAGRAM_WRITE_TESTDATA=1 go test ./pkg/mermaid/erdiagram/ -run WriteTestdata
func TestRender_WriteTestdata(t *testing.T) {
	if os.Getenv("ERDIAGRAM_WRITE_TESTDATA") == "" {
		t.Skip("set ERDIAGRAM_WRITE_TESTDATA=1 to rewrite testdata/*.svg")
	}
	samples := []struct {
		name string
		src  string
	}{
		{"basic", docsBasic},
		{"attributes", docsAttributes},
		{"keys", docsKeys},
		{"aliases", docsAliases},
		{"direction-lr", "erDiagram\ndirection LR\n" + docsBasic[len("erDiagram\n"):]},
		{"styles", "erDiagram\ndirection TB\nCAR:::someclass {\nstring registrationNumber\nstring make\n}\nPERSON:::someclass {\nstring firstName\nstring lastName\n}\nHOUSE:::someclass\nclassDef someclass fill:#f96\n"},
	}
	if err := os.MkdirAll("testdata", 0o755); err != nil {
		t.Fatalf("mkdir testdata: %v", err)
	}
	for _, s := range samples {
		svg := renderOne(t, s.src)
		if err := os.WriteFile("testdata/"+s.name+".svg", []byte(svg), 0o644); err != nil {
			t.Fatalf("write %s: %v", s.name, err)
		}
	}
}

// entityBoxRE matches the `<g transform="translate(cx cy)"><rect ...>` pair
// every entity box starts with.
var entityBoxRE = regexp.MustCompile(
	`<g transform="translate\(([-\d.]+) ([-\d.]+)\)"><rect x="[-\d.]+" y="([-\d.]+)" ` +
		`width="[-\d.]+" height="([-\d.]+)"`)

// svgBoxes returns the vertical span of every entity box, in draw order.
func svgBoxes(t *testing.T, svg string) [][2]float64 {
	t.Helper()
	var out [][2]float64
	for _, m := range entityBoxRE.FindAllStringSubmatch(svg, -1) {
		cy, _ := strconv.ParseFloat(m[2], 64)
		ry, _ := strconv.ParseFloat(m[3], 64)
		h, _ := strconv.ParseFloat(m[4], 64)
		out = append(out, [2]float64{cy + ry, cy + ry + h})
	}
	return out
}

// TestRender_LabelSitsBetweenEntities locks the placement the reviewer asked
// for: the relationship label is centred on the route, not pushed against one
// of the entity boxes.
func TestRender_LabelSitsBetweenEntities(t *testing.T) {
	tb := renderOne(t, "erDiagram\nA ||--o{ B : places\n")
	boxes := svgBoxes(t, tb)
	if len(boxes) != 2 {
		t.Fatalf("found %d boxes in\n%s", len(boxes), tb)
	}
	i := strings.Index(tb, ">places</text>")
	if i < 0 {
		t.Fatalf("label text missing\n%s", tb)
	}
	labelRE := regexp.MustCompile(`<text x="[-\d.]+" y="([-\d.]+)"[^>]*>places</text>`)
	lm := labelRE.FindStringSubmatch(tb)
	if lm == nil {
		t.Fatalf("label text missing\n%s", tb)
	}
	y, err := strconv.ParseFloat(lm[1], 64)
	if err != nil {
		t.Fatalf("label y %q: %v", lm[1], err)
	}
	top, bottom := boxes[0][1], boxes[1][0]
	if bottom < top {
		top, bottom = boxes[1][1], boxes[0][0]
	}
	gap := bottom - top
	mid := top + gap/2
	if gap <= 0 {
		t.Fatalf("boxes overlap: %v", boxes)
	}
	if y < mid-gap*0.12 || y > mid+gap*0.12 {
		t.Fatalf("label y=%.1f is not near the gap centre %.1f (gap %.1f..%.1f)\n%s",
			y, mid, top, bottom, tb)
	}
}

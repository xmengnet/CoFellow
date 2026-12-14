package statediagram

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

func renderSample(t *testing.T, name, src string, th render.Theme) string {
	t.Helper()
	d, err := Parse(src)
	if err != nil {
		t.Fatalf("%s: Parse: %v", name, err)
	}
	svg, err := Render(d, th)
	if err != nil {
		t.Fatalf("%s: Render: %v", name, err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("%s: ui.ParseSVG: %v\n%s", name, err, svg)
	}
	if dir := os.Getenv("COFELLOW_MERMAID_DUMP"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".svg"), []byte(svg), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return svg
}

// TestRender_OfficialSamples renders the state diagram gallery from Mermaid's
// documentation and test suite.
func TestRender_OfficialSamples(t *testing.T) {
	samples := map[string]string{
		"basic": `stateDiagram-v2
    [*] --> Still
    Still --> [*]
    Still --> Moving
    Moving --> Still
    Moving --> Crash
    Crash --> [*]
`,
		"with_descriptions": `stateDiagram-v2
    state "This is a state description" as s2
    state "This is another state description" as s3
    [*] --> s2
    s2 --> s3
    s3 --> [*]
    s2 : a first description
    s2 : a second description
`,
		"composite": `stateDiagram-v2
    [*] --> First
    state First {
        [*] --> second
        second --> [*]
    }
    First --> Second
    state Second {
        [*] --> s1
        s1 --> s2
    }
    Second --> [*]
`,
		"fork_join_choice": `stateDiagram-v2
    state fork_state <<fork>>
    [*] --> fork_state
    fork_state --> State1
    fork_state --> State2
    state join_state <<join>>
    State1 --> join_state
    State2 --> join_state
    join_state --> [*]
    state choice1 <<choice>>
    State1 --> choice1
    choice1 --> State2 : maybe
`,
		"concurrent": `stateDiagram-v2
    state Active {
        [*] --> NumLockOff
        NumLockOff --> NumLockOn : EvNumLockPressed
        NumLockOn --> NumLockOff : EvNumLockPressed
        --
        [*] --> CapsLockOff
        CapsLockOff --> CapsLockOn : EvCapsLockPressed
        CapsLockOn --> CapsLockOff : EvCapsLockPressed
        --
        [*] --> ScrollLockOff
        ScrollLockOff --> ScrollLockOn : EvScrollLockPressed
        ScrollLockOn --> ScrollLockOff : EvScrollLockPressed
    }
`,
		"notes": `stateDiagram-v2
    [*] --> State1
    State1 --> State2
    note left of State1 : this is a note on the left
    note right of State2
        this is a longer note
        spanning two lines
    end note
    note "a floating note" as N1
`,
		"styles": `stateDiagram-v2
    classDef notMoving fill:white
    classDef moving fill:green
    classDef crashed fill:red
    [*] --> Still
    Still --> Moving : an event
    class Still notMoving
    class Moving moving
    style Crash fill:#f00
    Moving --> Crash
    Crash --> [*]
`,
		"direction_lr": `stateDiagram-v2
    direction LR
    [*] --> A
    A --> B : label
    B --> [*]
`,
		"nested": `stateDiagram-v2
    state Outer {
        state Inner {
            [*] --> a
            a --> b
        }
        b --> Inner
    }
    [*] --> Outer
    Outer --> [*]
`,
		"self_transition": `stateDiagram-v2
    [*] --> A
    A --> A : retry
    A --> [*]
`,
		"multiline_note": `stateDiagram-v2
    [*] --> A
    note right of A
        line one
        line two
        line three
    end note
`,
	}
	for name, src := range samples {
		src := src
		t.Run(name, func(t *testing.T) {
			renderSample(t, "state-"+name, src, render.DefaultTheme(false))
		})
	}
}

func TestRender_DarkTheme(t *testing.T) {
	src := `stateDiagram-v2
    [*] --> A
    A --> [*]
`
	d := mustParse(t, src)
	svg, err := Render(d, render.DefaultTheme(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ui.ParseSVG: %v\n%s", err, svg)
	}
}

func TestRender_Geometry(t *testing.T) {
	d := mustParse(t, `stateDiagram-v2
    [*] --> A
    A --> [*]
`)
	th := render.DefaultTheme(false)
	boxes := measureStates(d, th, th.FontSize)
	if len(boxes) != 3 {
		t.Fatalf("boxes = %d", len(boxes))
	}
	for _, b := range boxes {
		if b.w <= 0 || b.h <= 0 {
			t.Fatalf("degenerate box %q: %+v", b.state.ID, b)
		}
	}
	if start := boxByID(boxes, "root_start"); start == nil || start.w != stateStartRadius*2 {
		t.Fatalf("start box = %+v", start)
	}
	if end := boxByID(boxes, "root_end"); end == nil || end.w <= 0 {
		t.Fatalf("end box = %+v", end)
	}
}

func TestRender_Empty(t *testing.T) {
	d := mustParse(t, "stateDiagram-v2\n")
	svg, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ui.ParseSVG: %v", err)
	}
}

func TestRender_NilDiagram(t *testing.T) {
	if _, err := Render(nil, render.DefaultTheme(false)); err == nil {
		t.Fatal("expected an error for a nil diagram")
	}
}

// TestRender_ArrowHeadsStayOutsideTheShapes guards the arrow head direction:
// the tip sits on the target shape's border and the body of the arrow lies
// outside it, otherwise the node painted afterwards hides the arrow.
func TestRender_ArrowHeadsStayOutsideTheShapes(t *testing.T) {
	svg := renderSample(t, "state-arrows", `stateDiagram-v2
    [*] --> 待支付
    待支付 --> 已支付 : 支付成功
    已支付 --> [*]
`, render.DefaultTheme(false))
	shapes := svgBoxes(svg)
	if len(shapes) < 2 {
		t.Fatalf("no shapes found in\n%s", svg)
	}
	checked := 0
	for _, line := range strings.Split(svg, "\n") {
		if !strings.HasPrefix(line, "<polygon") {
			continue
		}
		pts := polygonPoints(line)
		if len(pts) != 3 {
			t.Fatalf("bad arrow polygon: %s", line)
		}
		tip := pts[0]
		var host *svgBox
		for i := range shapes {
			if shapes[i].onBorder(tip, 1.5) {
				host = &shapes[i]
				break
			}
		}
		if host == nil {
			t.Fatalf("arrow tip %v is not on any shape border\n%s", tip, svg)
		}
		for _, base := range pts[1:] {
			if host.contains(base, 1.0) {
				t.Fatalf("arrow body %v is inside the shape %+v, it will be hidden: %s", base, *host, line)
			}
		}
		checked++
	}
	if checked != 3 {
		t.Fatalf("checked %d arrows, want 3\n%s", checked, svg)
	}
}

// svgBox is one rect or circle from the rendered SVG.
type svgBox struct {
	x, y, w, h float64
	circle     bool
}

func (b svgBox) onBorder(p point, tol float64) bool {
	if b.circle {
		r := b.w / 2
		return math.Abs(dist(p, point{x: b.x, y: b.y})-r) <= tol
	}
	left, right := b.x, b.x+b.w
	top, bottom := b.y, b.y+b.h
	withinX := p.x >= left-tol && p.x <= right+tol
	withinY := p.y >= top-tol && p.y <= bottom+tol
	if !withinX || !withinY {
		return false
	}
	nearLeft := math.Abs(p.x-left) <= tol
	nearRight := math.Abs(p.x-right) <= tol
	nearTop := math.Abs(p.y-top) <= tol
	nearBottom := math.Abs(p.y-bottom) <= tol
	return nearLeft || nearRight || nearTop || nearBottom
}

func (b svgBox) contains(p point, tol float64) bool {
	if b.circle {
		return dist(p, point{x: b.x, y: b.y}) < b.w/2-tol
	}
	return p.x > b.x+tol && p.x < b.x+b.w-tol && p.y > b.y+tol && p.y < b.y+b.h-tol
}

func svgBoxes(svg string) []svgBox {
	var out []svgBox
	for _, line := range strings.Split(svg, "\n") {
		switch {
		case strings.HasPrefix(line, "<rect"):
			b := svgBox{
				x: attrFloat(line, "x"),
				y: attrFloat(line, "y"),
				w: attrFloat(line, "width"),
				h: attrFloat(line, "height"),
			}
			if b.w > 0 && b.h > 0 && attrFloat(line, "rx") > 0 {
				out = append(out, b)
			}
		case strings.HasPrefix(line, "<circle"):
			out = append(out, svgBox{
				x:      attrFloat(line, "cx"),
				y:      attrFloat(line, "cy"),
				w:      attrFloat(line, "r") * 2,
				h:      attrFloat(line, "r") * 2,
				circle: true,
			})
		}
	}
	return out
}

// TestRender_TransitionLabelSitsOnTheLine guards label placement: Mermaid
// centres a transition label on the routed edge.
func TestRender_TransitionLabelSitsOnTheLine(t *testing.T) {
	svg := renderSample(t, "state-label", `stateDiagram-v2
    [*] --> 待支付
    待支付 --> 已支付 : 支付成功
    已支付 --> [*]
`, render.DefaultTheme(false))
	var lineX float64
	for _, line := range strings.Split(svg, "\n") {
		if strings.HasPrefix(line, "<path d=\"M") && strings.Contains(line, "C") {
			p := firstPointOf(line)
			if lineX == 0 {
				lineX = p.x
			}
		}
	}
	if lineX == 0 {
		t.Fatal("no transition path found")
	}
	idx := strings.Index(svg, ">支付成功<")
	if idx < 0 {
		t.Fatal("label text missing")
	}
	start := strings.LastIndex(svg[:idx], "<text ")
	attrs := svg[start:idx]
	x := attrFloat(attrs, "x")
	if math.Abs(x-lineX) > 2 {
		t.Fatalf("label x = %.2f, want %.2f (centred on the line)\n%s", x, lineX, svg)
	}
}

// pathData returns the d attribute of a <path> element.
func pathData(line string) string {
	i := strings.Index(line, `d="`)
	if i < 0 {
		return ""
	}
	i += len(`d="`)
	j := strings.Index(line[i:], `"`)
	if j < 0 {
		return ""
	}
	return line[i : i+j]
}

func firstPointOf(path string) point {
	d := pathData(path)
	return parsePointAt(d, strings.Index(d, "M")+1)
}

func parsePointAt(s string, i int) point {
	if i < 0 || i >= len(s) {
		return point{}
	}
	end := i
	for end < len(s) && s[end] != ' ' && s[end] != '"' && s[end] != 'L' {
		end++
	}
	txt := s[i:end]
	parts := strings.SplitN(txt, ",", 2)
	if len(parts) != 2 {
		return point{}
	}
	return point{x: atof(parts[0]), y: atof(parts[1])}
}

func polygonPoints(line string) []point {
	start := strings.Index(line, `points="`)
	if start < 0 {
		return nil
	}
	start += len(`points="`)
	end := strings.Index(line[start:], `"`)
	if end < 0 {
		return nil
	}
	var out []point
	for _, pair := range strings.Fields(line[start : start+end]) {
		parts := strings.SplitN(pair, ",", 2)
		if len(parts) != 2 {
			continue
		}
		out = append(out, point{x: atof(parts[0]), y: atof(parts[1])})
	}
	return out
}

func attrFloat(attrs, name string) float64 {
	i := strings.Index(attrs, name+`="`)
	if i < 0 {
		return 0
	}
	i += len(name) + 2
	j := strings.Index(attrs[i:], `"`)
	if j < 0 {
		return 0
	}
	return atof(attrs[i : i+j])
}

func atof(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}

func dist(a, b point) float64 { return math.Hypot(a.x-b.x, a.y-b.y) }

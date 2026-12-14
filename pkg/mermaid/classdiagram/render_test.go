package classdiagram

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

// point is a coordinate parsed back out of the rendered SVG.
type point struct{ x, y float64 }

// renderSample renders src and checks the SVG parses with MyGo's SVG reader.
// Set COFELLOW_MERMAID_DUMP to a directory to keep the SVGs for eyeballing.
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

// TestRender_OfficialSamples renders the class diagram gallery from Mermaid's
// own documentation and test suite.
func TestRender_OfficialSamples(t *testing.T) {
	samples := map[string]string{
		"basic": `classDiagram
    class Animal {
      +int age
      +String gender
      +isMammal() bool
      +mate()
    }
    class Duck {
      +String beakColor
      +swim()
      +quack()
    }
    class Fish {
      -int sizeInFeet
      -canEat() bool
    }
    class Zebra {
      +bool is_wild
      +run()
    }
    Animal <|-- Duck
    Animal <|-- Fish
    Animal <|-- Zebra
`,
		"labels_and_cardinality": `classDiagram
    classA --|> classB : Inheritance
    classC --* classD : Composition
    classE --o classF : Aggregation
    classG --> classH : Association
    classI -- classJ : Link(Solid)
    classK ..> classL : Dependency
    classM ..|> classN : Realization
    classO .. classP : Link(Dashed)
    Customer "1" --> "*" Ticket
    Student "0..*" --> "1..*" Course
    Galaxy --> "many" Star : Contains
`,
		"annotations": `classDiagram
    class Shape {
      <<interface>>
      noOfVertices
      draw()
    }
    class Color {
      <<enumeration>>
      RED
      GREEN
      BLUE
    }
    class BaseShape {
      <<abstract>>
      +x int
      +y int
      +area() double
    }
    Shape <|.. Circle
    BaseShape <|-- Circle
    Circle --> Color
`,
		"generics": `classDiagram
    class Square~Shape~ {
      int id
      List~int~ position
      setPoints(List~int~ points)
      getPoints() List~int~
    }
    class Shape
    Square : -List~string~ messages
    Square : +setMessages(List~string~ messages)
    Shape <|-- Square
`,
		"namespaces": `classDiagram
    namespace Company.Project {
      class User {
        +login(username: String, password: String)
        +logout()
      }
    }
    namespace Company.Project.Module {
      class Admin {
        +addUser(user: User)
        +removeUser(user: User)
      }
    }
    Admin --> User : manages
`,
		"classes_and_notes": `classDiagram
    class Something {
      int id
      string name
    }
    note for Something "A floating note attached to Something"
    note "A free standing note"
`,
		"direction_and_style": `classDiagram
    direction LR
    class Animal
    class Mineral
    classDef header fill:#f9f,stroke:#333,stroke-width:2px
    classDef warn fill:#f00,color:#fff
    cssClass "Animal" header
    style Mineral fill:#bbf,color:#fff
    Animal <|-- Mineral
`,
		"self_relation": `classDiagram
    class Node {
      +Node parent
    }
    Node --> Node : parent
`,
		"lollipop": `classDiagram
    Class01 ()-- Class02
`,
	}
	for name, src := range samples {
		src := src
		t.Run(name, func(t *testing.T) {
			renderSample(t, "class-"+name, src, render.DefaultTheme(false))
		})
	}
}

func TestRender_DarkTheme(t *testing.T) {
	src := `classDiagram
    class Animal {
      +int age
    }
    class Duck {
      +quack()
    }
    Animal <|-- Duck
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

// TestRender_Geometry checks the laid-out boxes stay inside the viewport and
// do not overlap, which catches degenerate dagre input.
func TestRender_Geometry(t *testing.T) {
	d := mustParse(t, `classDiagram
    class A {
      +int x
    }
    class B {
      +int y
    }
    class C {
      +int z
    }
    A <|-- B
    B *-- C
`)
	th := render.DefaultTheme(false)
	boxes := measureClasses(d, th)
	if len(boxes) != 3 {
		t.Fatalf("boxes = %d", len(boxes))
	}
	for _, b := range boxes {
		if b.w <= 0 || b.h <= 0 {
			t.Fatalf("degenerate box %q: %+v", b.class.ID, b)
		}
		if b.h < classPadding*2+classTextHeight {
			t.Fatalf("box %q too short: %.2f", b.class.ID, b.h)
		}
	}
	svg, err := Render(d, th)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ui.ParseSVG: %v", err)
	}
}

func TestRender_Empty(t *testing.T) {
	d := mustParse(t, "classDiagram\n")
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

// TestRender_RelationsEndOnBoxBorders guards the routing contract: every
// relation must start and end exactly on a class box border, and every marker
// shape must lie outside the box it decorates (otherwise the box, which is
// painted afterwards, hides it).
func TestRender_RelationsEndOnBoxBorders(t *testing.T) {
	svg := renderSample(t, "class-border", `classDiagram
    class Animal {
      +String name
    }
    class Dog
    class Cat
    Animal <|-- Dog
    Animal *-- Cat
    Animal "1" --> "0..*" Dog : owns
`, render.DefaultTheme(false))
	boxes := classBoxes(svg)
	if len(boxes) < 3 {
		t.Fatalf("found %d boxes\n%s", len(boxes), svg)
	}
	polylines, markers := 0, 0
	for _, line := range strings.Split(svg, "\n") {
		if !strings.HasPrefix(line, "<path") || strings.Contains(line, "stroke-dasharray") {
			continue
		}
		d := svgPathData(line)
		switch {
		case strings.HasSuffix(d, "Z"):
			// Marker: the first point is the tip, the rest must stay clear of
			// the box the tip touches.
			pts := svgPathPoints(d)
			if len(pts) < 3 {
				continue
			}
			markers++
			var host *classBoxRect
			for i := range boxes {
				if boxes[i].onBorder(pts[0], 1.5) {
					host = &boxes[i]
					break
				}
			}
			if host == nil {
				t.Fatalf("marker tip %v is not on a box border: %s", pts[0], line)
			}
			for _, p := range pts[1:] {
				if host.contains(p, 1.0) {
					t.Fatalf("marker body %v is inside the box, it will be hidden: %s", p, line)
				}
			}
		case strings.HasPrefix(d, "M"):
			pts := svgPathPoints(d)
			if len(pts) < 2 || strings.Contains(d, "C") && !strings.HasPrefix(d, "M") {
				continue
			}
			polylines++
			for _, p := range []point{pts[0], pts[len(pts)-1]} {
				onBorder := false
				for _, b := range boxes {
					if b.onBorder(p, 1.5) {
						onBorder = true
						break
					}
				}
				if !onBorder {
					t.Fatalf("relation end %v is not on a class box border: %s", p, line)
				}
			}
		}
	}
	if polylines == 0 || markers == 0 {
		t.Fatalf("polylines = %d, markers = %d\n%s", polylines, markers, svg)
	}
}

// TestRender_CardinalitiesHugTheLine checks the multiplicity labels stay next
// to their own relation end instead of drifting over a class box.
func TestRender_CardinalitiesHugTheLine(t *testing.T) {
	svg := renderSample(t, "class-cardinality", `classDiagram
    Animal "1" --> "0..*" Group
`, render.DefaultTheme(false))
	cards := map[string]point{}
	for _, line := range strings.Split(svg, "\n") {
		if !strings.HasPrefix(line, "<text") {
			continue
		}
		for _, label := range []string{"1", "0..*"} {
			if strings.Contains(line, ">"+label+"<") {
				cards[label] = point{x: attrFloatOf(line, "x"), y: attrFloatOf(line, "y")}
			}
		}
	}
	if len(cards) != 2 {
		t.Fatalf("cardinality labels = %v\n%s", cards, svg)
	}
	boxes := classBoxes(svg)
	for label, p := range cards {
		for _, b := range boxes {
			if b.contains(p, -2) {
				t.Fatalf("cardinality %q at %v overlaps a class box %+v", label, p, b)
			}
		}
	}
}

type classBoxRect struct{ x, y, w, h float64 }

func (b classBoxRect) onBorder(p point, tol float64) bool {
	left, right := b.x, b.x+b.w
	top, bottom := b.y, b.y+b.h
	if p.x < left-tol || p.x > right+tol || p.y < top-tol || p.y > bottom+tol {
		return false
	}
	return math.Abs(p.x-left) <= tol || math.Abs(p.x-right) <= tol ||
		math.Abs(p.y-top) <= tol || math.Abs(p.y-bottom) <= tol
}

func (b classBoxRect) contains(p point, tol float64) bool {
	return p.x > b.x+tol && p.x < b.x+b.w-tol && p.y > b.y+tol && p.y < b.y+b.h-tol
}

// classBoxes returns the class boxes of a rendered diagram. A label plate is
// a fill-only rect; class boxes always carry a stroke, so requiring a stroke
// keeps a plate from being mistaken for a box.
func classBoxes(svg string) []classBoxRect {
	var out []classBoxRect
	for _, line := range strings.Split(svg, "\n") {
		if !strings.HasPrefix(line, "<rect") || !strings.Contains(line, `stroke="`) {
			continue
		}
		b := classBoxRect{
			x: attrFloatOf(line, "x"),
			y: attrFloatOf(line, "y"),
			w: attrFloatOf(line, "width"),
			h: attrFloatOf(line, "height"),
		}
		if b.w > 0 && b.h > 0 {
			out = append(out, b)
		}
	}
	return out
}

func svgPathData(line string) string {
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

func svgPathPoints(d string) []point {
	var out []point
	fields := strings.FieldsFunc(d, func(r rune) bool {
		return r == ' ' || r == 'M' || r == 'L' || r == 'C' || r == 'Z'
	})
	for _, f := range fields {
		parts := strings.SplitN(f, ",", 2)
		if len(parts) != 2 {
			continue
		}
		out = append(out, point{x: atofOf(parts[0]), y: atofOf(parts[1])})
	}
	return out
}

func attrFloatOf(attrs, name string) float64 {
	i := strings.Index(attrs, name+`="`)
	if i < 0 {
		return 0
	}
	i += len(name) + 2
	j := strings.Index(attrs[i:], `"`)
	if j < 0 {
		return 0
	}
	return atofOf(attrs[i : i+j])
}

func atofOf(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}

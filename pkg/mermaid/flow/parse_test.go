package flow

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
)

func TestParseLoginSample(t *testing.T) {
	d, err := Parse(loginSample)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if d.Direction != diagram.TD {
		t.Errorf("direction = %q, want TD", d.Direction)
	}
	if len(d.Nodes) != 8 {
		t.Fatalf("nodes = %d, want 8", len(d.Nodes))
	}
	if got := d.NodeByID("B").Shape; got != diagram.ShapeDiamond {
		t.Errorf("B shape = %q", got)
	}
	if got := d.NodeByID("H").Shape; got != diagram.ShapeStadium {
		t.Errorf("H shape = %q", got)
	}
	if len(d.Edges) != 9 {
		t.Fatalf("edges = %d, want 9", len(d.Edges))
	}
	var yes, no int
	for _, e := range d.Edges {
		switch e.Label {
		case "是":
			yes++
		case "否":
			no++
		}
		if e.EndMarker != "arrow" {
			t.Errorf("edge %s->%s marker = %q", e.From, e.To, e.EndMarker)
		}
	}
	if yes != 2 || no != 2 {
		t.Errorf("labels: yes=%d no=%d", yes, no)
	}
}

func TestParseShapes(t *testing.T) {
	src := `flowchart LR
	A[矩形] --> B(圆角)
	B --> C([胶囊])
	C --> D[[子程序]]
	D --> E{菱形}
	E --> F{{六角形}}
	F --> G[(数据库)]
	G --> H((圆))
	H --> I(((双圆)))
	I --> J[/平行四边形/]
	J --> K[\反平行四边形\]
	K --> L[/梯形\]
	L --> M[\反梯形/]
	M --> N>不对称]
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]diagram.Shape{
		"A": diagram.ShapeRect, "B": diagram.ShapeRounded, "C": diagram.ShapeStadium,
		"D": diagram.ShapeSubroutine, "E": diagram.ShapeDiamond, "F": diagram.ShapeHexagon,
		"G": diagram.ShapeCylinder, "H": diagram.ShapeCircle, "I": diagram.ShapeDoubleCircle,
		"J": diagram.ShapeParallelogram, "K": diagram.ShapeParallelogramAlt,
		"L": diagram.ShapeTrapezoid, "M": diagram.ShapeTrapezoidAlt, "N": diagram.ShapeAsymmetric,
	}
	for id, shape := range want {
		n := d.NodeByID(id)
		if n == nil {
			t.Errorf("missing node %s", id)
			continue
		}
		if n.Shape != shape {
			t.Errorf("%s shape = %q, want %q", id, n.Shape, shape)
		}
	}
}

func TestParseEdgesAndGroups(t *testing.T) {
	src := `flowchart TD
	A --> B & C
	B -.->|dotted| D
	C ==> E
	D <--> E
	E o--o F
	F x--x G
	G --- H
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Edges) != 8 {
		t.Fatalf("edges = %d, want 8", len(d.Edges))
	}
	var dotted, thick, bi, circle, cross bool
	for _, e := range d.Edges {
		switch {
		case e.Style == "dotted" && e.Label == "dotted":
			dotted = true
		case e.Style == "thick":
			thick = true
		case e.StartMarker == "arrow" && e.EndMarker == "arrow":
			bi = true
		case e.StartMarker == "circle" && e.EndMarker == "circle":
			circle = true
		case e.StartMarker == "cross" && e.EndMarker == "cross":
			cross = true
		}
	}
	if !dotted || !thick || !bi || !circle || !cross {
		t.Errorf("edge styles missing: dotted=%v thick=%v bi=%v circle=%v cross=%v", dotted, thick, bi, circle, cross)
	}
}

func TestParseSubgraphs(t *testing.T) {
	src := `flowchart TD
	A --> B
	subgraph outer["外层"]
		direction LR
		B --> C
		subgraph inner["内层"]
			C --> D
		end
	end
	D --> E
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Subgraphs) != 2 {
		t.Fatalf("subgraphs = %d", len(d.Subgraphs))
	}
	outer, inner := d.Subgraphs[0], d.Subgraphs[1]
	if outer.Label != "外层" || inner.Parent != "outer" {
		t.Errorf("subgraphs: %+v %+v", outer, inner)
	}
	if outer.Direction != diagram.LR {
		t.Errorf("outer direction = %q", outer.Direction)
	}
	if d.NodeByID("C").Parent != "outer" || d.NodeByID("D").Parent != "inner" {
		t.Errorf("parents: C=%q D=%q", d.NodeByID("C").Parent, d.NodeByID("D").Parent)
	}
	if d.NodeByID("E").Parent != "" {
		t.Errorf("E parent = %q", d.NodeByID("E").Parent)
	}
}

func TestParseStyles(t *testing.T) {
	src := `flowchart TD
	A --> B
	B --> C
	classDef ok fill:#d4edda,stroke:#2e7d32,color:#1b5e20
	class C ok
	style B fill:#ffe0b2,stroke:#e65100
	linkStyle 0 stroke:#c00,stroke-width:2px
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.NodeByID("C").Styles["fill"]; got != "#d4edda" {
		t.Errorf("class fill = %q", got)
	}
	if got := d.NodeByID("B").Styles["stroke"]; got != "#e65100" {
		t.Errorf("style stroke = %q", got)
	}
	if got := d.Edges[0].Styles["stroke"]; got != "#c00" {
		t.Errorf("linkStyle stroke = %q", got)
	}
}

func TestParseChainingAndIDs(t *testing.T) {
	src := `flowchart LR
	A --> B --> C
	A -- 标签 --> C
	D -->|管道标签| A
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Edges) != 4 {
		t.Fatalf("edges = %d, want 4", len(d.Edges))
	}
	if d.Edges[2].From != "A" || d.Edges[2].To != "C" || d.Edges[2].Label != "标签" {
		t.Errorf("inline label edge = %+v", d.Edges[2])
	}
	if d.Edges[3].Label != "管道标签" {
		t.Errorf("pipe label = %q", d.Edges[3].Label)
	}
}

func TestParseQuotedAndHTML(t *testing.T) {
	src := `flowchart TD
	A["带引号的标签"] --> B["第一行<br/>第二行"]
	B --> C["a &amp; b"]
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if d.NodeByID("A").Label != "带引号的标签" {
		t.Errorf("A label = %q", d.NodeByID("A").Label)
	}
	if !strings.Contains(d.NodeByID("B").Label, "\n") {
		t.Errorf("B label should have a line break: %q", d.NodeByID("B").Label)
	}
	if d.NodeByID("C").Label != "a & b" {
		t.Errorf("C label = %q", d.NodeByID("C").Label)
	}
}

func TestParseDefaultsAndErrors(t *testing.T) {
	d, err := Parse("A --> B")
	if err != nil {
		t.Fatal(err)
	}
	if d.Direction != diagram.TD {
		t.Errorf("default direction = %q", d.Direction)
	}
	if _, err := Parse("flowchart TD\nA ->> B"); err == nil {
		t.Errorf("expected a parse error for an unsupported arrow")
	}
}

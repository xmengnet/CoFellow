package mermaid

import (
	"testing"
)

func TestParseBasic(t *testing.T) {
	src := `graph TD
    A[开始] --> B(处理流程)
    B --> C{是否成功?}
    C -->|是| D([结束])
    C -->|否| B
`
	g, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if g.Direction != DirectionTD {
		t.Errorf("expected DirectionTD, got %s", g.Direction)
	}
	if len(g.Nodes) != 4 {
		t.Errorf("expected 4 nodes, got %d", len(g.Nodes))
	}
	if g.Nodes["A"].Shape != ShapeRect || g.Nodes["A"].Label != "开始" {
		t.Errorf("unexpected node A: %+v", g.Nodes["A"])
	}
	if g.Nodes["B"].Shape != ShapeRounded || g.Nodes["B"].Label != "处理流程" {
		t.Errorf("unexpected node B: %+v", g.Nodes["B"])
	}
	if g.Nodes["C"].Shape != ShapeDiamond || g.Nodes["C"].Label != "是否成功?" {
		t.Errorf("unexpected node C: %+v", g.Nodes["C"])
	}
	if g.Nodes["D"].Shape != ShapeStadium || g.Nodes["D"].Label != "结束" {
		t.Errorf("unexpected node D: %+v", g.Nodes["D"])
	}
	if len(g.Edges) != 4 {
		t.Errorf("expected 4 edges, got %d", len(g.Edges))
	}
}

func TestParseChainingAndShapes(t *testing.T) {
	src := `flowchart LR
    N1[(数据库)] ==> N2{{六角形}} -. 虚线标签 .-> N3((圆形))
`
	g, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if g.Direction != DirectionLR {
		t.Errorf("expected DirectionLR, got %s", g.Direction)
	}
	if len(g.Nodes) != 3 {
		t.Errorf("expected 3 nodes, got %d", len(g.Nodes))
	}
	if g.Nodes["N1"].Shape != ShapeCylinder {
		t.Errorf("expected ShapeCylinder, got %s", g.Nodes["N1"].Shape)
	}
	if g.Nodes["N2"].Shape != ShapeHexagon {
		t.Errorf("expected ShapeHexagon, got %s", g.Nodes["N2"].Shape)
	}
	if g.Nodes["N3"].Shape != ShapeCircle {
		t.Errorf("expected ShapeCircle, got %s", g.Nodes["N3"].Shape)
	}
	if len(g.Edges) != 2 {
		t.Fatalf("expected 2 edges, got %d", len(g.Edges))
	}
	if g.Edges[0].Style != EdgeThick || !g.Edges[0].Arrow {
		t.Errorf("unexpected edge 0: %+v", g.Edges[0])
	}
	if g.Edges[1].Style != EdgeDotted || g.Edges[1].Label != "虚线标签" {
		t.Errorf("unexpected edge 1: %+v", g.Edges[1])
	}
}

func TestParseUnsupportedChart(t *testing.T) {
	src := `sequenceDiagram
    Alice->>Bob: Hello Bob
`
	_, err := Parse(src)
	if err == nil {
		t.Fatalf("expected error for sequenceDiagram, got nil")
	}
}

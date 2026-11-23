package mermaid

import (
	"testing"
)

func TestLayoutBasic(t *testing.T) {
	src := `graph TD
    A[开始] --> B(处理中)
    B --> C{是否完成?}
    C -->|是| D([结束])
    C -->|否| B
`
	g, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	res := Layout(g, DefaultLayoutConfig())
	if res == nil {
		t.Fatalf("Layout returned nil")
	}

	if res.Width <= 0 || res.Height <= 0 {
		t.Errorf("invalid dimensions: %f x %f", res.Width, res.Height)
	}

	if len(res.Nodes) != 4 {
		t.Errorf("expected 4 layout nodes, got %d", len(res.Nodes))
	}

	if len(res.Edges) != 4 {
		t.Errorf("expected 4 layout edges, got %d", len(res.Edges))
	}

	// 验证回退边被正确标记
	foundRev := false
	for _, e := range res.Edges {
		if e.Edge.From == "C" && e.Edge.To == "B" {
			if e.IsReversed {
				foundRev = true
			}
		}
	}
	if !foundRev {
		t.Errorf("expected C->B to be marked as reversed cycle edge")
	}
}

func TestLayoutHorizontal(t *testing.T) {
	src := `graph LR
    A --> B --> C
`
	g, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	res := Layout(g, DefaultLayoutConfig())
	if res.Direction != DirectionLR {
		t.Errorf("expected LR direction, got %s", res.Direction)
	}

	nodeMap := make(map[string]*LayoutNode)
	for _, n := range res.Nodes {
		nodeMap[n.Node.ID] = n
	}

	// 在 LR 模式下，X 坐标应该依次递增：A.X < B.X < C.X
	if !(nodeMap["A"].X < nodeMap["B"].X && nodeMap["B"].X < nodeMap["C"].X) {
		t.Errorf("expected A.X < B.X < C.X, got A=%.1f, B=%.1f, C=%.1f",
			nodeMap["A"].X, nodeMap["B"].X, nodeMap["C"].X)
	}
}

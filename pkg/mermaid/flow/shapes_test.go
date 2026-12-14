package flow

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
	"liyp.cc/cofellow/pkg/mermaid/render"
)

// TestRenderShapesOffline paints the shapes without running dagre, so shape
// geometry can be checked while the layout engine is still being ported.
func TestRenderShapesOffline(t *testing.T) {
	th := render.DefaultTheme(false)
	d := &diagram.Diagram{
		Nodes: []*diagram.Node{
			{ID: "a", Label: "开始", Shape: diagram.ShapeRounded},
			{ID: "b", Label: "是否登录?", Shape: diagram.ShapeDiamond},
			{ID: "c", Label: "数据库", Shape: diagram.ShapeCylinder},
			{ID: "d", Label: "完成", Shape: diagram.ShapeStadium},
			{ID: "e", Label: "判断", Shape: diagram.ShapeHexagon},
			{ID: "f", Label: "圆形", Shape: diagram.ShapeCircle},
			{ID: "g", Label: "子程序", Shape: diagram.ShapeSubroutine},
			{ID: "h", Label: "输入", Shape: diagram.ShapeParallelogram},
		},
	}
	measureNodes(d, th)
	positions := [][2]float64{{80, 40}, {80, 140}, {80, 260}, {80, 380}, {260, 60}, {260, 160}, {260, 280}, {260, 400}}
	for i, n := range d.Nodes {
		n.X, n.Y = positions[i][0], positions[i][1]
	}
	doc := render.NewDoc()
	doc.SetSize(400, 480)
	for _, n := range d.Nodes {
		drawNode(doc, n, th)
	}
	edge := &diagram.Edge{
		From: "a", To: "b", Label: "是", EndMarker: "arrow",
		Points: []diagram.Point{{X: 80, Y: 60}, {X: 80, Y: 100}},
	}
	byID := d.NodeMap()
	clipEdge(edge, byID)
	drawEdgePath(doc, edge, th)
	drawEdgeLabel(doc, edge, edge.Points, th)
	svg := doc.String()
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ParseSVG: %v\n%s", err, svg)
	}
	if err := os.WriteFile("/tmp/flow-shapes.svg", []byte(svg), 0o644); err != nil {
		t.Fatal(err)
	}
}

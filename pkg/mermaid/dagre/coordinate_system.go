package dagre

import (
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/coordinate-system.js (adjust/undo). The layout always
// runs top-to-bottom; for the other rank directions the input dimensions are
// swapped before layout and the coordinates are mirrored afterwards.

// coordinateSystemAdjust adapts the graph to the requested rank direction.
func coordinateSystemAdjust(g *graph.Graph) {
	rankDir := strings.ToLower(graphLabelOf(g).Str("rankdir"))
	if rankDir == "lr" || rankDir == "rl" {
		swapWidthHeight(g)
	}
}

// coordinateSystemUndo mirrors the layout back into the requested direction.
func coordinateSystemUndo(g *graph.Graph) {
	rankDir := strings.ToLower(graphLabelOf(g).Str("rankdir"))
	if rankDir == "bt" || rankDir == "rl" {
		reverseY(g)
	}
	if rankDir == "lr" || rankDir == "rl" {
		swapXY(g)
		swapWidthHeight(g)
	}
}

func swapWidthHeight(g *graph.Graph) {
	for _, v := range g.Nodes() {
		swapWidthHeightOne(nodeLabelOf(g, v))
	}
	for _, e := range g.Edges() {
		swapWidthHeightOne(edgeLabel(g, e.V, e.W, e.Name))
	}
}

func swapWidthHeightOne(attrs Attributes) {
	if attrs == nil {
		return
	}
	w := attrs.Float("width")
	attrs.Set("width", attrs.Float("height"))
	attrs.Set("height", w)
}

func reverseY(g *graph.Graph) {
	for _, v := range g.Nodes() {
		reverseYOne(nodeLabelOf(g, v))
	}
	for _, e := range g.Edges() {
		edge := edgeLabel(g, e.V, e.W, e.Name)
		points := edge.Points("points")
		for i := range points {
			points[i].Y = -points[i].Y
		}
		edge.SetPoints("points", points)
		if edge.Has("y") {
			reverseYOne(edge)
		}
	}
}

func reverseYOne(attrs Attributes) {
	if attrs == nil {
		return
	}
	attrs.Set("y", -attrs.Float("y"))
}

func swapXY(g *graph.Graph) {
	for _, v := range g.Nodes() {
		swapXYOne(nodeLabelOf(g, v))
	}
	for _, e := range g.Edges() {
		edge := edgeLabel(g, e.V, e.W, e.Name)
		points := edge.Points("points")
		for i := range points {
			points[i].X, points[i].Y = points[i].Y, points[i].X
		}
		edge.SetPoints("points", points)
		if edge.Has("x") {
			swapXYOne(edge)
		}
	}
}

func swapXYOne(attrs Attributes) {
	if attrs == nil {
		return
	}
	x := attrs.Float("x")
	attrs.Set("x", attrs.Float("y"))
	attrs.Set("y", x)
}

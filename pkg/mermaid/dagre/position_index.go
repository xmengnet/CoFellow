package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/position/index.js.

// position assigns the y coordinate of every node (rank based) and then the x
// coordinate (Brandes-Köpf), writing both into the node labels.
func position(g *graph.Graph) {
	simple := asNonCompoundGraph(g)
	positionY(simple)
	for v, x := range positionX(simple) {
		nodeLabelOf(simple, v).Set("x", x)
	}
}

// positionY assigns y coordinates from the rank of every node.
func positionY(g *graph.Graph) {
	layering := buildLayerMatrix(g)
	rankSep := graphLabelOf(g).Float("ranksep")
	prevY := 0.0
	for _, layer := range layering {
		maxHeight := 0.0
		forEachLayerNode(layer, func(v string, _ int) {
			if h := nodeLabelOf(g, v).Float("height"); h > maxHeight {
				maxHeight = h
			}
		})
		forEachLayerNode(layer, func(v string, _ int) {
			nodeLabelOf(g, v).Set("y", prevY+maxHeight/2)
		})
		prevY += maxHeight + rankSep
	}
}

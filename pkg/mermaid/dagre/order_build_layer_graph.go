package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/order/build-layer-graph.js.

// buildLayerGraph builds the subgraph of the given rank (plus the subgraphs
// that span it) whose edges all point at the layer nodes, so that sortSubgraph
// can order it.
func buildLayerGraph(g *graph.Graph, rank int, relationship string) *graph.Graph {
	root := createRootNode(g)
	result := graph.NewWithOptions(graph.Options{Directed: true, Compound: true})
	result.SetGraph(Attributes{"root": root})
	result.SetDefaultNodeLabel(func(v string) any { return g.Node(v) })

	for _, v := range g.Nodes() {
		node := nodeLabelOf(g, v)
		parent := g.Parent(v)
		nodeRank := node.Float("rank")
		spans := node.Has("minRank") && node.Float("minRank") <= float64(rank) && float64(rank) <= node.Float("maxRank")
		if nodeRank != float64(rank) && !spans {
			continue
		}
		result.SetNode(v)
		if parent == "" {
			result.SetParent(v, root)
		} else {
			result.SetParent(v, parent)
		}
		var neighborEdges []graph.EdgeRef
		if relationship == "inEdges" {
			neighborEdges = g.InEdges(v)
		} else {
			neighborEdges = g.OutEdges(v)
		}
		for _, e := range neighborEdges {
			u := e.W
			if e.V != v {
				u = e.V
			}
			weight := 0.0
			if existing, ok := result.Edge(u, v).(Attributes); ok && existing != nil {
				weight = existing.Float("weight")
			}
			result.SetEdge(u, v, Attributes{"weight": edgeLabel(g, e.V, e.W, e.Name).Float("weight") + weight})
		}
		if node.Has("minRank") {
			left, right := "", ""
			if lefts, ok := node.Get("borderLeft"); ok {
				if m, ok := lefts.(map[int]string); ok {
					left = m[rank]
				}
			}
			if rights, ok := node.Get("borderRight"); ok {
				if m, ok := rights.(map[int]string); ok {
					right = m[rank]
				}
			}
			result.SetNode(v, Attributes{"borderLeft": left, "borderRight": right})
		}
	}
	return result
}

// createRootNode returns a fresh "_rootN" id that is not used by g.
func createRootNode(g *graph.Graph) string {
	var v string
	for {
		v = uniqueID("_root")
		if !g.HasNode(v) {
			break
		}
	}
	return v
}

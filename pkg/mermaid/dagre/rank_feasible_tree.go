package dagre

import (
	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/rank/feasible-tree.js.

// feasibleTree builds a tight spanning tree of the graph and shifts node ranks
// until every node is connected by tight edges.
func feasibleTree(g *graph.Graph) *graph.Graph {
	t := graph.NewWithOptions(graph.Options{Directed: false})
	nodes := g.Nodes()
	if len(nodes) == 0 {
		return t
	}
	start := nodes[0]
	size := g.NodeCount()
	t.SetNode(start, Attributes{})
	for iter := 0; ; iter++ {
		tight := tightTree(t, g)
		if tight >= size {
			break
		}
		// The upstream loop converges, but guard against a pathological
		// graph leaving the tree incomplete instead of spinning forever.
		if iter > 1000 {
			break
		}
		edge := findMinSlackEdge(t, g)
		if edge == nil {
			break
		}
		delta := slack(g, *edge)
		if !t.HasNode(edge.V) {
			delta = -delta
		}
		shiftRanks(t, g, delta)
	}
	return t
}

// tightTree grows the tight tree, returning the number of nodes it reaches.
func tightTree(t, g *graph.Graph) int {
	var dfs func(v string)
	dfs = func(v string) {
		for _, e := range g.NodeEdges(v) {
			// w is the other endpoint of the edge (upstream: `w = v === e.v ? e.w : e.v`).
			w := e.V
			if e.V == v {
				w = e.W
			}
			if !t.HasNode(w) && slack(g, e) == 0 {
				t.SetNode(w, Attributes{})
				t.SetEdge(v, w, Attributes{})
				dfs(w)
			}
		}
	}
	for _, v := range t.Nodes() {
		dfs(v)
	}
	return t.NodeCount()
}

// findMinSlackEdge returns the crossing edge with the smallest slack.
func findMinSlackEdge(t, g *graph.Graph) *graph.EdgeRef {
	var best *graph.EdgeRef
	bestSlack := 0.0
	for _, e := range g.Edges() {
		if t.HasNode(e.V) == t.HasNode(e.W) {
			continue
		}
		if s := slack(g, e); best == nil || s < bestSlack {
			edge := e
			best = &edge
			bestSlack = s
		}
	}
	return best
}

// shiftRanks moves every node of the tree by delta.
func shiftRanks(t, g *graph.Graph, delta float64) {
	for _, v := range t.Nodes() {
		label := nodeLabelOf(g, v)
		label.Set("rank", label.Float("rank")+delta)
	}
}

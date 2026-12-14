package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/acyclic.js (run/undo).

// acyclicRun makes the graph acyclic by reversing a feedback arc set. The
// algorithm is chosen by the graph label's "acyclicer" attribute ("greedy"
// selects greedyFAS, anything else uses a depth first search).
func acyclicRun(g *graph.Graph) {
	var fas []graph.EdgeRef
	if graphLabelOf(g).Str("acyclicer") == "greedy" {
		fas = greedyFAS(g, func(e graph.EdgeRef) float64 {
			return edgeLabel(g, e.V, e.W, e.Name).Float("weight")
		})
	} else {
		fas = dfsFAS(g)
	}
	for _, e := range fas {
		label := edgeLabel(g, e.V, e.W, e.Name)
		g.RemoveEdge(e.V, e.W, e.Name)
		label.Set("forwardName", e.Name)
		label.Set("reversed", true)
		g.SetEdge(e.W, e.V, label, uniqueID("rev"))
	}
}

// dfsFAS finds a feedback arc set with a depth first search.
func dfsFAS(g *graph.Graph) []graph.EdgeRef {
	var fas []graph.EdgeRef
	onStack := map[string]bool{}
	visited := map[string]bool{}
	var dfs func(v string)
	dfs = func(v string) {
		if visited[v] {
			return
		}
		visited[v] = true
		onStack[v] = true
		for _, e := range g.OutEdges(v) {
			if onStack[e.W] {
				fas = append(fas, e)
			} else {
				dfs(e.W)
			}
		}
		delete(onStack, v)
	}
	for _, v := range g.Nodes() {
		dfs(v)
	}
	return fas
}

// acyclicUndo restores the edges acyclicRun reversed.
func acyclicUndo(g *graph.Graph) {
	for _, e := range g.Edges() {
		label := edgeLabel(g, e.V, e.W, e.Name)
		if !label.Bool("reversed") {
			continue
		}
		g.RemoveEdge(e.V, e.W, e.Name)
		forwardName := label.Str("forwardName")
		label.Delete("reversed")
		label.Delete("forwardName")
		g.SetEdge(e.W, e.V, label, forwardName)
	}
}

// graphLabelOf returns the graph label as Attributes (empty when unset).
func graphLabelOf(g *graph.Graph) Attributes {
	if attrs, ok := g.Graph().(Attributes); ok && attrs != nil {
		return attrs
	}
	return Attributes{}
}

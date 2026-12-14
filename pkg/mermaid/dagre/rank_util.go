package dagre

import (
	"math"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/rank/util.js.

// longestPath assigns every node the rank of the longest path to a sink.
func longestPath(g *graph.Graph) {
	visited := map[string]bool{}
	var dfs func(v string) float64
	dfs = func(v string) float64 {
		label := nodeLabelOf(g, v)
		if visited[v] {
			return label.Float("rank")
		}
		visited[v] = true
		rank := math.Inf(1)
		for _, e := range g.OutEdges(v) {
			candidate := dfs(e.W) - edgeLabel(g, e.V, e.W, e.Name).Float("minlen")
			if candidate < rank {
				rank = candidate
			}
		}
		if math.IsInf(rank, 1) {
			rank = 0
		}
		label.Set("rank", rank)
		return rank
	}
	for _, v := range g.Sources() {
		dfs(v)
	}
}

// slack returns how far an edge is from being tight.
func slack(g *graph.Graph, e graph.EdgeRef) float64 {
	return nodeLabelOf(g, e.W).Float("rank") - nodeLabelOf(g, e.V).Float("rank") - edgeLabel(g, e.V, e.W, e.Name).Float("minlen")
}

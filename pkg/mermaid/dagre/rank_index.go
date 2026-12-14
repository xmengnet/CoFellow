package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/rank/index.js.

// rank assigns a rank to every node with the configured ranking algorithm.
func rank(g *graph.Graph) {
	switch graphLabelOf(g).Str("ranker") {
	case "tight-tree":
		tightTreeRanker(g)
	case "longest-path":
		longestPathRanker(g)
	default:
		// network-simplex and anything unknown
		networkSimplexRanker(g)
	}
}

func longestPathRanker(g *graph.Graph) { longestPath(g) }

func tightTreeRanker(g *graph.Graph) {
	longestPath(g)
	feasibleTree(g)
}

func networkSimplexRanker(g *graph.Graph) { networkSimplex(g) }

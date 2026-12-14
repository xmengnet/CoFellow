package dagre

import (
	"sort"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/order/init-order.js.

// initOrder assigns an initial order to every node by walking the graph depth
// first from the nodes of each rank.
func initOrder(g *graph.Graph) [][]string {
	visited := map[string]bool{}
	var simpleNodes []string
	for _, v := range g.Nodes() {
		if len(g.Children(v)) == 0 {
			simpleNodes = append(simpleNodes, v)
		}
	}
	maxRank := 0
	for _, v := range simpleNodes {
		if r := nodeLabelOf(g, v).Int("rank"); r > maxRank {
			maxRank = r
		}
	}
	layers := make([][]string, maxRank+1)
	var dfs func(v string)
	dfs = func(v string) {
		if visited[v] {
			return
		}
		visited[v] = true
		node := nodeLabelOf(g, v)
		rank := node.Int("rank")
		if rank >= 0 && rank < len(layers) {
			layers[rank] = append(layers[rank], v)
		}
		for _, w := range g.Successors(v) {
			dfs(w)
		}
	}
	orderedVs := make([]string, len(simpleNodes))
	copy(orderedVs, simpleNodes)
	sort.SliceStable(orderedVs, func(i, j int) bool {
		return nodeLabelOf(g, orderedVs[i]).Float("rank") < nodeLabelOf(g, orderedVs[j]).Float("rank")
	})
	for _, v := range orderedVs {
		dfs(v)
	}
	return layers
}

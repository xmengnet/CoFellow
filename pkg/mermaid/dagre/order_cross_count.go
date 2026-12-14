package dagre

import (
	"sort"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/order/cross-count.js.

// crossCount counts the number of edge crossings in a layering.
func crossCount(g *graph.Graph, layering [][]string) int {
	cc := 0
	for i := 1; i < len(layering); i++ {
		cc += twoLayerCrossCount(g, layering[i-1], layering[i])
	}
	return cc
}

// twoLayerCrossCount counts crossings between one pair of layers with the
// accumulator tree trick used by upstream (a Fenwick-style weighted count).
func twoLayerCrossCount(g *graph.Graph, northLayer, southLayer []string) int {
	southPos := make(map[string]int, len(southLayer))
	for i, v := range southLayer {
		if v == "" {
			continue
		}
		southPos[v] = i
	}

	type entry struct {
		pos    int
		weight float64
	}
	var southEntries []entry
	for _, v := range northLayer {
		if v == "" {
			continue
		}
		var entries []entry
		for _, e := range g.OutEdges(v) {
			pos, ok := southPos[e.W]
			if !ok {
				// Upstream would push pos === undefined; that never happens for
				// normalized graphs (every edge spans one rank), so skip instead
				// of poisoning the count with NaN.
				continue
			}
			entries = append(entries, entry{pos: pos, weight: edgeLabel(g, e.V, e.W, e.Name).Float("weight")})
		}
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].pos < entries[j].pos })
		southEntries = append(southEntries, entries...)
	}

	firstIndex := 1
	for firstIndex < len(southLayer) {
		firstIndex <<= 1
	}
	treeSize := 2*firstIndex - 1
	firstIndex--
	tree := make([]float64, treeSize)
	cc := 0.0
	for _, e := range southEntries {
		index := e.pos + firstIndex
		if index < 0 || index >= len(tree) {
			continue
		}
		tree[index] += e.weight
		weightSum := 0.0
		for index > 0 {
			if index%2 == 1 {
				weightSum += tree[index+1]
			}
			index = (index - 1) >> 1
			tree[index] += e.weight
		}
		cc += e.weight * weightSum
	}
	return int(cc)
}

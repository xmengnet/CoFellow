package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/order/index.js.

// order minimizes edge crossings by sweeping the layers up and down, sorting
// each layer by barycenter and keeping the best layering seen (four sweeps
// without improvement terminate the loop).
func order(g *graph.Graph) {
	maxRankValue := maxRank(g)
	downLayerGraphs := buildLayerGraphs(g, rangeInts(1, maxRankValue+1), "inEdges")
	upLayerGraphs := buildLayerGraphs(g, rangeInts(maxRankValue-1, -1), "outEdges")

	layering := initOrder(g)
	assignOrder(g, layering)

	bestCC := 0.0
	haveBest := false
	var best [][]string
	for i, lastBest := 0, 0; lastBest < 4; i, lastBest = i+1, lastBest+1 {
		if i%2 == 1 {
			sweepLayerGraphs(downLayerGraphs, i%4 >= 2)
		} else {
			sweepLayerGraphs(upLayerGraphs, i%4 >= 2)
		}
		layering = buildLayerMatrix(g)
		cc := float64(crossCount(g, layering))
		if !haveBest || cc < bestCC {
			lastBest = 0
			best = cloneLayering(layering)
			bestCC = cc
			haveBest = true
		}
	}
	if best != nil {
		assignOrder(g, best)
	}
}

func buildLayerGraphs(g *graph.Graph, ranks []int, relationship string) []*graph.Graph {
	out := make([]*graph.Graph, 0, len(ranks))
	for _, rank := range ranks {
		out = append(out, buildLayerGraph(g, rank, relationship))
	}
	return out
}

func sweepLayerGraphs(layerGraphs []*graph.Graph, biasRight bool) {
	cg := graph.New()
	for _, lg := range layerGraphs {
		root := graphLabelOf(lg).Str("root")
		sorted := sortSubgraph(lg, root, cg, biasRight)
		for i, v := range sorted.vs {
			nodeLabelOf(lg, v).Set("order", float64(i))
		}
		addSubgraphConstraints(lg, cg, sorted.vs)
	}
}

func assignOrder(g *graph.Graph, layering [][]string) {
	for _, layer := range layering {
		forEachLayerNode(layer, func(v string, i int) {
			nodeLabelOf(g, v).Set("order", float64(i))
		})
	}
}

// rangeInts mirrors lodash's _.range(start, end): ascending when start < end,
// descending otherwise (step is always ±1 here).
func rangeInts(start, end int) []int {
	var out []int
	if start < end {
		for i := start; i < end; i++ {
			out = append(out, i)
		}
		return out
	}
	for i := start; i > end; i-- {
		out = append(out, i)
	}
	return out
}

func cloneLayering(layering [][]string) [][]string {
	out := make([][]string, len(layering))
	for i, layer := range layering {
		cp := make([]string, len(layer))
		copy(cp, layer)
		out[i] = cp
	}
	return out
}

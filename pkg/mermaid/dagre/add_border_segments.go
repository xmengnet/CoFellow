package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/add-border-segments.js.

// addBorderSegments adds zero-width border dummy nodes on every rank a
// subgraph occupies, so the positioning phase can align subgraph edges.
func addBorderSegments(g *graph.Graph) {
	var dfs func(v string)
	dfs = func(v string) {
		children := g.Children(v)
		node := nodeLabelOf(g, v)
		for _, child := range children {
			dfs(child)
		}
		if node.Has("minRank") {
			node.Set("borderLeft", map[int]string{})
			node.Set("borderRight", map[int]string{})
			minRank := node.Int("minRank")
			maxRank := node.Int("maxRank")
			for rank := minRank; rank < maxRank+1; rank++ {
				addBorderSegment(g, "borderLeft", "_bl", v, node, rank)
				addBorderSegment(g, "borderRight", "_br", v, node, rank)
			}
		}
	}
	for _, v := range g.Children() {
		dfs(v)
	}
}

func addBorderSegment(g *graph.Graph, prop, prefix, sg string, sgNode Attributes, rank int) {
	label := Attributes{"width": 0.0, "height": 0.0, "rank": float64(rank), "borderType": prop}
	byRank, _ := sgNode.Get(prop)
	byRankMap, ok := byRank.(map[int]string)
	if !ok {
		byRankMap = map[int]string{}
		sgNode.Set(prop, byRankMap)
	}
	prev := byRankMap[rank-1]
	curr := addDummyNode(g, "border", label, prefix)
	byRankMap[rank] = curr
	sgNode.Set(prop, byRank)
	g.SetParent(curr, sg)
	if prev != "" {
		g.SetEdge(prev, curr, Attributes{"weight": 1.0})
	}
}

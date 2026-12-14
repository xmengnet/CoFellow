package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/nesting-graph.js (run/cleanup).

// nestingGraphRun connects the nesting hierarchy with weighted edges so that
// the ranker keeps subgraphs together, giving every node a rank that is at
// least nodeRankFactor apart.
func nestingGraphRun(g *graph.Graph) {
	root := addDummyNode(g, "root", Attributes{}, "_root")
	depths := treeDepths(g)
	height := 0
	for _, d := range depths {
		if d > height {
			height = d
		}
	}
	height--
	nodeSep := 2*height + 1
	graphLabelOf(g).Set("nestingRoot", root)
	for _, e := range g.Edges() {
		label := edgeLabel(g, e.V, e.W, e.Name)
		label.Set("minlen", label.Float("minlen")*float64(nodeSep))
	}
	weight := sumWeights(g) + 1
	for _, child := range g.Children() {
		nestingDFS(g, root, nodeSep, weight, height, depths, child)
	}
	graphLabelOf(g).Set("nodeRankFactor", float64(nodeSep))
}

func nestingDFS(g *graph.Graph, root string, nodeSep int, weight float64, height int, depths map[string]int, v string) {
	children := g.Children(v)
	if len(children) == 0 {
		if v != root {
			g.SetEdge(root, v, Attributes{"weight": 0.0, "minlen": float64(nodeSep)})
		}
		return
	}
	top := addBorderNode(g, "_bt")
	bottom := addBorderNode(g, "_bb")
	label := nodeLabelOf(g, v)
	g.SetParent(top, v)
	label.Set("borderTop", top)
	g.SetParent(bottom, v)
	label.Set("borderBottom", bottom)
	for _, child := range children {
		nestingDFS(g, root, nodeSep, weight, height, depths, child)
		childNode := nodeLabelOf(g, child)
		childTop := child
		if childNode.Has("borderTop") {
			childTop = childNode.Str("borderTop")
		}
		childBottom := child
		if childNode.Has("borderBottom") {
			childBottom = childNode.Str("borderBottom")
		}
		thisWeight := 2 * weight
		if childNode.Has("borderTop") {
			thisWeight = weight
		}
		minlen := float64(height - depths[v] + 1)
		if childTop != childBottom {
			minlen = 1
		}
		g.SetEdge(top, childTop, Attributes{
			"weight":      thisWeight,
			"minlen":      minlen,
			"nestingEdge": true,
		})
		g.SetEdge(childBottom, bottom, Attributes{
			"weight":      thisWeight,
			"minlen":      minlen,
			"nestingEdge": true,
		})
	}
	if g.Parent(v) == "" {
		g.SetEdge(root, top, Attributes{"weight": 0.0, "minlen": float64(height + depths[v])})
	}
}

// treeDepths returns the depth of every node in the nesting tree.
func treeDepths(g *graph.Graph) map[string]int {
	depths := map[string]int{}
	var dfs func(v string, depth int)
	dfs = func(v string, depth int) {
		children := g.Children(v)
		for _, child := range children {
			dfs(child, depth+1)
		}
		depths[v] = depth
	}
	for _, v := range g.Children() {
		dfs(v, 1)
	}
	return depths
}

// sumWeights sums the weight of every edge.
func sumWeights(g *graph.Graph) float64 {
	total := 0.0
	for _, e := range g.Edges() {
		total += edgeLabel(g, e.V, e.W, e.Name).Float("weight")
	}
	return total
}

// nestingGraphCleanup removes the nesting root and the nesting edges.
func nestingGraphCleanup(g *graph.Graph) {
	graphLabel := graphLabelOf(g)
	g.RemoveNode(graphLabel.Str("nestingRoot"))
	graphLabel.Delete("nestingRoot")
	for _, e := range g.Edges() {
		if edgeLabel(g, e.V, e.W, e.Name).Bool("nestingEdge") {
			g.RemoveEdge(e.V, e.W, e.Name)
		}
	}
}

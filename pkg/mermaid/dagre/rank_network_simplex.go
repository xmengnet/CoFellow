package dagre

import (
	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/rank/network-simplex.js.

// networkSimplex assigns ranks by solving the network simplex problem on the
// tight tree of the graph.
func networkSimplex(g *graph.Graph) {
	g = simplify(g)
	longestPath(g)
	t := feasibleTree(g)
	initLowLimValues(t, "")
	initCutValues(t, g)
	for {
		e := leaveEdge(t)
		if e == nil {
			break
		}
		f := enterEdge(t, g, *e)
		if f == nil {
			break
		}
		exchangeEdges(t, g, *e, *f)
	}
}

// initCutValues computes the cut value of every tree edge except the root.
func initCutValues(t, g *graph.Graph) {
	vs, err := graph.Postorder(t, t.Nodes())
	if err != nil {
		return
	}
	if len(vs) > 0 {
		vs = vs[:len(vs)-1]
	}
	for _, v := range vs {
		assignCutValue(t, g, v)
	}
}

func assignCutValue(t, g *graph.Graph, child string) {
	childLab := nodeLabelOf(t, child)
	parent := childLab.Str("parent")
	if label, ok := t.Edge(child, parent).(Attributes); ok && label != nil {
		label.Set("cutvalue", calcCutValue(t, g, child))
	}
}

func calcCutValue(t, g *graph.Graph, child string) float64 {
	childLab := nodeLabelOf(t, child)
	parent := childLab.Str("parent")
	childIsTail := true
	graphEdge, _ := g.Edge(child, parent).(Attributes)
	if graphEdge == nil {
		childIsTail = false
		graphEdge, _ = g.Edge(parent, child).(Attributes)
	}
	if graphEdge == nil {
		return 0
	}
	cutValue := graphEdge.Float("weight")
	for _, e := range g.NodeEdges(child) {
		isOutEdge := e.V == child
		other := e.V
		if isOutEdge {
			other = e.W
		}
		if other == parent {
			continue
		}
		pointsToHead := isOutEdge == childIsTail
		otherWeight := edgeLabel(g, e.V, e.W, e.Name).Float("weight")
		if pointsToHead {
			cutValue += otherWeight
		} else {
			cutValue -= otherWeight
		}
		if isTreeEdge(t, child, other) {
			otherCutValue := 0.0
			if label, ok := t.Edge(child, other).(Attributes); ok && label != nil {
				otherCutValue = label.Float("cutvalue")
			}
			if pointsToHead {
				cutValue -= otherCutValue
			} else {
				cutValue += otherCutValue
			}
		}
	}
	return cutValue
}

// initLowLimValues numbers the tree in depth first order.
func initLowLimValues(tree *graph.Graph, root string) {
	if root == "" {
		nodes := tree.Nodes()
		if len(nodes) == 0 {
			return
		}
		root = nodes[0]
	}
	visited := map[string]bool{}
	dfsAssignLowLim(tree, visited, 1, root, "")
}

func dfsAssignLowLim(tree *graph.Graph, visited map[string]bool, nextLim int, v, parent string) int {
	low := nextLim
	label := nodeLabelOf(tree, v)
	visited[v] = true
	for _, w := range tree.Neighbors(v) {
		if !visited[w] {
			nextLim = dfsAssignLowLim(tree, visited, nextLim, w, v)
		}
	}
	label.Set("low", float64(low))
	label.Set("lim", float64(nextLim))
	nextLim++
	if parent != "" {
		label.Set("parent", parent)
	} else {
		label.Delete("parent")
	}
	return nextLim
}

// leaveEdge returns the first tree edge with a negative cut value.
func leaveEdge(tree *graph.Graph) *graph.EdgeRef {
	for _, e := range tree.Edges() {
		if label, ok := tree.Edge(e.V, e.W, e.Name).(Attributes); ok && label != nil && label.Float("cutvalue") < 0 {
			edge := e
			return &edge
		}
	}
	return nil
}

// enterEdge returns the graph edge that should replace the leaving tree edge.
func enterEdge(t, g *graph.Graph, edge graph.EdgeRef) *graph.EdgeRef {
	v := edge.V
	w := edge.W
	if !g.HasEdge(v, w) {
		v, w = w, v
	}
	vLabel := nodeLabelOf(t, v)
	wLabel := nodeLabelOf(t, w)
	tailLabel := vLabel
	flip := false
	if vLabel.Float("lim") > wLabel.Float("lim") {
		tailLabel = wLabel
		flip = true
	}
	var best *graph.EdgeRef
	bestSlack := 0.0
	for _, e := range g.Edges() {
		if flip == isDescendant(t, nodeLabelOf(t, e.V), tailLabel) && flip != isDescendant(t, nodeLabelOf(t, e.W), tailLabel) {
			if s := slack(g, e); best == nil || s < bestSlack {
				candidate := e
				best = &candidate
				bestSlack = s
			}
		}
	}
	return best
}

func exchangeEdges(t, g *graph.Graph, e, f graph.EdgeRef) {
	t.RemoveEdge(e.V, e.W)
	t.SetEdge(f.V, f.W, Attributes{})
	initLowLimValues(t, "")
	initCutValues(t, g)
	updateRanks(t, g)
}

func updateRanks(t, g *graph.Graph) {
	root := ""
	for _, v := range t.Nodes() {
		if !nodeLabelOf(t, v).Has("parent") {
			root = v
			break
		}
	}
	if root == "" {
		return
	}
	vs, err := graph.Preorder(t, []string{root})
	if err != nil || len(vs) == 0 {
		return
	}
	for _, v := range vs[1:] {
		parent := nodeLabelOf(t, v).Str("parent")
		edge, ok := g.Edge(v, parent).(Attributes)
		flipped := false
		if !ok || edge == nil {
			edge, _ = g.Edge(parent, v).(Attributes)
			flipped = true
		}
		if edge == nil {
			continue
		}
		minlen := edge.Float("minlen")
		if flipped {
			nodeLabelOf(g, v).Set("rank", nodeLabelOf(g, parent).Float("rank")+minlen)
		} else {
			nodeLabelOf(g, v).Set("rank", nodeLabelOf(g, parent).Float("rank")-minlen)
		}
	}
}

func isTreeEdge(tree *graph.Graph, u, v string) bool { return tree.HasEdge(u, v) }

func isDescendant(tree *graph.Graph, vLabel, rootLabel Attributes) bool {
	return rootLabel.Float("low") <= vLabel.Float("lim") && vLabel.Float("lim") <= rootLabel.Float("lim")
}

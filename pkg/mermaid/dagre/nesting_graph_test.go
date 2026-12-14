package dagre

import (
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/nesting-graph.test.js.

func newNestingGraph() *graph.Graph {
	g := graph.NewWithOptions(graph.Options{Directed: true, Compound: true})
	g.SetGraph(Attributes{})
	g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{"weight": 1.0, "minlen": 1.0} })
	return g
}

// componentCount counts the weakly connected components (graphlib's components).
func componentCount(g *graph.Graph) int {
	seen := map[string]bool{}
	count := 0
	for _, start := range g.Nodes() {
		if seen[start] {
			continue
		}
		count++
		stack := []string{start}
		for len(stack) > 0 {
			v := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[v] {
				continue
			}
			seen[v] = true
			for _, w := range g.Neighbors(v) {
				if !seen[w] {
					stack = append(stack, w)
				}
			}
		}
	}
	return count
}

func TestNestingGraph_ConnectsDisconnectedGraph(t *testing.T) {
	g := newNestingGraph()
	g.SetNode("a", Attributes{})
	g.SetNode("b", Attributes{})
	if got := componentCount(g); got != 2 {
		t.Fatalf("components = %d, want 2", got)
	}
	nestingGraphRun(g)
	if got := componentCount(g); got != 1 {
		t.Fatalf("components after nesting = %d, want 1", got)
	}
	if !g.HasNode("a") || !g.HasNode("b") {
		t.Fatal("real nodes must survive")
	}
}

func TestNestingGraph_AddsBorderNodesToSubgraph(t *testing.T) {
	g := newNestingGraph()
	g.SetParent("a", "sg1")
	nestingGraphRun(g)
	sg := nodeLabelOf(g, "sg1")
	top, bottom := sg.Str("borderTop"), sg.Str("borderBottom")
	if top == "" || bottom == "" {
		t.Fatalf("border nodes missing: %v", sg)
	}
	if g.Parent(top) != "sg1" || g.Parent(bottom) != "sg1" {
		t.Fatalf("border parents = %q %q", g.Parent(top), g.Parent(bottom))
	}
	outTop := g.OutEdges(top, "a")
	if len(outTop) != 1 {
		t.Fatalf("borderTop -> a edges = %v", outTop)
	}
	if got := edgeLabel(g, top, "a", "").Float("minlen"); got != 1 {
		t.Fatalf("borderTop -> a minlen = %v", got)
	}
	outBottom := g.OutEdges("a", bottom)
	if len(outBottom) != 1 {
		t.Fatalf("a -> borderBottom edges = %v", outBottom)
	}
	if got := edgeLabel(g, "a", bottom, "").Float("minlen"); got != 1 {
		t.Fatalf("a -> borderBottom minlen = %v", got)
	}
	for _, v := range []string{top, bottom} {
		label := nodeLabelOf(g, v)
		if label.Float("width") != 0 || label.Float("height") != 0 || label.Str("dummy") != "border" {
			t.Fatalf("border node %s label = %v", v, label)
		}
	}
}

func TestNestingGraph_AddsEdgesBetweenNestedBorders(t *testing.T) {
	g := newNestingGraph()
	g.SetParent("sg2", "sg1")
	g.SetParent("a", "sg2")
	nestingGraphRun(g)
	sg1Top := nodeLabelOf(g, "sg1").Str("borderTop")
	sg1Bottom := nodeLabelOf(g, "sg1").Str("borderBottom")
	sg2Top := nodeLabelOf(g, "sg2").Str("borderTop")
	sg2Bottom := nodeLabelOf(g, "sg2").Str("borderBottom")
	if sg1Top == "" || sg1Bottom == "" || sg2Top == "" || sg2Bottom == "" {
		t.Fatal("nested border nodes missing")
	}
	if got := g.OutEdges(sg1Top, sg2Top); len(got) != 1 {
		t.Fatalf("sg1Top -> sg2Top = %v", got)
	}
	if got := edgeLabel(g, sg1Top, sg2Top, "").Float("minlen"); got != 1 {
		t.Fatalf("minlen = %v", got)
	}
	if got := g.OutEdges(sg2Bottom, sg1Bottom); len(got) != 1 {
		t.Fatalf("sg2Bottom -> sg1Bottom = %v", got)
	}
}

func TestNestingGraph_AddsWeightToBorderNodeEdges(t *testing.T) {
	g := newNestingGraph()
	g.SetParent("x", "sg")
	g.SetEdge("a", "x", Attributes{"weight": 100.0})
	g.SetEdge("x", "b", Attributes{"weight": 200.0})
	nestingGraphRun(g)
	top := nodeLabelOf(g, "sg").Str("borderTop")
	bottom := nodeLabelOf(g, "sg").Str("borderBottom")
	if got := edgeLabel(g, top, "x", "").Float("weight"); got <= 300 {
		t.Fatalf("borderTop -> x weight = %v, want > 300", got)
	}
	if got := edgeLabel(g, "x", bottom, "").Float("weight"); got <= 300 {
		t.Fatalf("x -> borderBottom weight = %v, want > 300", got)
	}
}

func TestNestingGraph_AddsRootEdges(t *testing.T) {
	t.Run("root to the top of top level subgraphs", func(t *testing.T) {
		g := newNestingGraph()
		g.SetParent("a", "sg1")
		nestingGraphRun(g)
		root := graphLabelOf(g).Str("nestingRoot")
		top := nodeLabelOf(g, "sg1").Str("borderTop")
		if root == "" || top == "" {
			t.Fatalf("root = %q top = %q", root, top)
		}
		if got := g.OutEdges(root, top); len(got) != 1 {
			t.Fatalf("root -> borderTop = %v", got)
		}
	})
	t.Run("root to every leaf node with the correct minlen", func(t *testing.T) {
		g := newNestingGraph()
		g.SetNode("a", Attributes{})
		g.SetNode("b", Attributes{})
		nestingGraphRun(g)
		root := graphLabelOf(g).Str("nestingRoot")
		for _, v := range []string{"a", "b"} {
			edges := g.OutEdges(root, v)
			if len(edges) != 1 {
				t.Fatalf("root -> %s = %v", v, edges)
			}
			if got := edgeLabel(g, root, v, "").Float("minlen"); got != 1 {
				t.Fatalf("minlen(root->%s) = %v, want 1", v, got)
			}
			if got := edgeLabel(g, root, v, "").Float("weight"); got != 0 {
				t.Fatalf("weight(root->%s) = %v, want 0", v, got)
			}
		}
	})
	t.Run("records the rank factor", func(t *testing.T) {
		g := newNestingGraph()
		g.SetParent("a", "sg1")
		nestingGraphRun(g)
		factor := graphLabelOf(g).Float("nodeRankFactor")
		if factor != 1 && factor != 3 {
			// height 1 => nodeSep 1 for a flat graph, 3 for one nested level.
			t.Fatalf("nodeRankFactor = %v", factor)
		}
	})
}

func TestNestingGraph_Cleanup(t *testing.T) {
	g := newNestingGraph()
	g.SetParent("a", "sg1")
	g.SetEdge("a", "b", Attributes{"weight": 1.0, "minlen": 1.0})
	nestingGraphRun(g)
	edgeCountWithNesting := g.EdgeCount()
	nestingGraphCleanup(g)
	if got := graphLabelOf(g).Str("nestingRoot"); got != "" && g.HasNode(got) {
		t.Fatalf("nesting root %q still in the graph", got)
	}
	for _, e := range g.Edges() {
		if edgeLabel(g, e.V, e.W, e.Name).Bool("nestingEdge") {
			t.Fatalf("nesting edge %v survived cleanup", e)
		}
	}
	if g.EdgeCount() >= edgeCountWithNesting {
		t.Fatalf("cleanup did not remove any edge: %d -> %d", edgeCountWithNesting, g.EdgeCount())
	}
	if !g.HasEdge("a", "b") {
		t.Fatal("real edges must survive cleanup")
	}
}

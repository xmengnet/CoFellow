package dagre

import (
	"reflect"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/normalize.test.js.

func newNormalizeGraph() *graph.Graph {
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})
	g.SetGraph(Attributes{})
	g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{} })
	return g
}

func TestNormalize_ShortEdgeUnchanged(t *testing.T) {
	g := newNormalizeGraph()
	g.SetNode("a", Attributes{"rank": 0.0})
	g.SetNode("b", Attributes{"rank": 1.0})
	g.SetEdge("a", "b", Attributes{})
	normalizeRun(g)
	if got := g.Edges(); !reflect.DeepEqual(got, []graph.EdgeRef{{V: "a", W: "b"}}) {
		t.Fatalf("edges = %v", got)
	}
	if nodeRank(g, "a") != 0 || nodeRank(g, "b") != 1 {
		t.Fatalf("ranks changed: %v %v", nodeRank(g, "a"), nodeRank(g, "b"))
	}
}

func TestNormalize_SplitsTwoLayerEdge(t *testing.T) {
	g := newNormalizeGraph()
	g.SetNode("a", Attributes{"rank": 0.0})
	g.SetNode("b", Attributes{"rank": 2.0})
	g.SetEdge("a", "b", Attributes{})
	normalizeRun(g)
	succs := g.Successors("a")
	if len(succs) != 1 {
		t.Fatalf("successors(a) = %v", succs)
	}
	dummy := succs[0]
	label := nodeLabelOf(g, dummy)
	if label.Str("dummy") != "edge" || label.Float("rank") != 1 {
		t.Fatalf("dummy label = %v", label)
	}
	if got := g.Successors(dummy); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("successors(dummy) = %v", got)
	}
	if nodeRank(g, "a") != 0 || nodeRank(g, "b") != 2 {
		t.Fatalf("ranks changed")
	}
	chains := graphLabelOf(g).Strings("dummyChains")
	if len(chains) != 1 || chains[0] != dummy {
		t.Fatalf("dummyChains = %v", chains)
	}
}

func TestNormalize_DummySizes(t *testing.T) {
	t.Run("plain edges get zero sized dummies", func(t *testing.T) {
		g := newNormalizeGraph()
		g.SetNode("a", Attributes{"rank": 0.0})
		g.SetNode("b", Attributes{"rank": 2.0})
		g.SetEdge("a", "b", Attributes{"width": 10.0, "height": 10.0})
		normalizeRun(g)
		dummy := g.Successors("a")[0]
		label := nodeLabelOf(g, dummy)
		if label.Float("width") != 0 || label.Float("height") != 0 {
			t.Fatalf("dummy size = %v", label)
		}
	})
	t.Run("label dummies get the label size", func(t *testing.T) {
		g := newNormalizeGraph()
		g.SetNode("a", Attributes{"rank": 0.0})
		g.SetNode("b", Attributes{"rank": 2.0})
		g.SetEdge("a", "b", Attributes{"width": 10.0, "height": 20.0, "minlen": 2.0, "weight": 3.0, "labelpos": "c", "labeloffset": 5.0, "labelRank": 1.0})
		normalizeRun(g)
		dummy := g.Successors("a")[0]
		label := nodeLabelOf(g, dummy)
		if label.Str("dummy") != "edge-label" || label.Float("width") != 10 || label.Float("height") != 20 || label.Str("labelpos") != "c" {
			t.Fatalf("label dummy = %v", label)
		}
		if got := edgeLabel(g, dummy, "b", "").Float("weight"); got != 3 {
			t.Fatalf("edge weight = %v, want 3", got)
		}
	})
}

func TestNormalize_PreservesEdgeNames(t *testing.T) {
	g := newNormalizeGraph()
	g.SetNode("a", Attributes{"rank": 0.0})
	g.SetNode("b", Attributes{"rank": 3.0})
	g.SetEdge("a", "b", Attributes{}, "foo")
	g.SetEdge("a", "b", Attributes{}, "bar")
	normalizeRun(g)
	if got := len(g.OutEdges("a")); got != 2 {
		t.Fatalf("outEdges(a) = %d, want 2", got)
	}
	normalizeUndo(g)
	if got := len(g.OutEdges("a")); got != 2 {
		t.Fatalf("after undo outEdges(a) = %d, want 2", got)
	}
	if !g.HasEdge("a", "b", "foo") || !g.HasEdge("a", "b", "bar") {
		t.Fatalf("named edges not restored: %v", g.Edges())
	}
}

func TestNormalize_UndoCollectsPoints(t *testing.T) {
	g := newNormalizeGraph()
	g.SetNode("a", Attributes{"rank": 0.0})
	g.SetNode("b", Attributes{"rank": 2.0})
	g.SetEdge("a", "b", Attributes{})
	normalizeRun(g)
	dummy := g.Successors("a")[0]
	nodeLabelOf(g, dummy).Set("x", 5.0)
	nodeLabelOf(g, dummy).Set("y", 10.0)
	normalizeUndo(g)
	if got := edgeLabel(g, "a", "b", "").Points("points"); !reflect.DeepEqual(got, []Point{{X: 5, Y: 10}}) {
		t.Fatalf("points = %v", got)
	}
}

func TestNormalize_UndoMergesPoints(t *testing.T) {
	g := newNormalizeGraph()
	g.SetNode("a", Attributes{"rank": 0.0})
	g.SetNode("b", Attributes{"rank": 4.0})
	g.SetEdge("a", "b", Attributes{})
	normalizeRun(g)
	first := g.Successors("a")[0]
	nodeLabelOf(g, first).Set("x", 5.0)
	nodeLabelOf(g, first).Set("y", 10.0)
	middle := g.Successors(first)[0]
	nodeLabelOf(g, middle).Set("x", 20.0)
	nodeLabelOf(g, middle).Set("y", 25.0)
	last := g.Predecessors("b")[0]
	nodeLabelOf(g, last).Set("x", 100.0)
	nodeLabelOf(g, last).Set("y", 200.0)
	normalizeUndo(g)
	want := []Point{{X: 5, Y: 10}, {X: 20, Y: 25}, {X: 100, Y: 200}}
	if got := edgeLabel(g, "a", "b", "").Points("points"); !reflect.DeepEqual(got, want) {
		t.Fatalf("points = %v, want %v", got, want)
	}
}

func TestNormalize_UndoSetsLabelCoordinates(t *testing.T) {
	g := newNormalizeGraph()
	g.SetNode("a", Attributes{"rank": 0.0})
	g.SetNode("b", Attributes{"rank": 2.0})
	g.SetEdge("a", "b", Attributes{"width": 10.0, "height": 20.0, "labelRank": 1.0})
	normalizeRun(g)
	labelNode := nodeLabelOf(g, g.Successors("a")[0])
	labelNode.Set("x", 50.0)
	labelNode.Set("y", 60.0)
	labelNode.Set("width", 20.0)
	labelNode.Set("height", 10.0)
	normalizeUndo(g)
	label := edgeLabel(g, "a", "b", "")
	if label.Float("x") != 50 || label.Float("y") != 60 || label.Float("width") != 20 || label.Float("height") != 10 {
		t.Fatalf("edge label = %v", label)
	}
}

// Ported from src/dagre/parent-dummy-chains.test.js.

func TestParentDummyChains(t *testing.T) {
	newGraph := func() *graph.Graph {
		g := graph.NewWithOptions(graph.Options{Directed: true, Compound: true})
		g.SetGraph(Attributes{})
		g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
		return g
	}
	t.Run("does not set a parent if both endpoints are top level", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{})
		g.SetNode("b", Attributes{})
		g.SetNode("d1", Attributes{"edgeObj": graph.EdgeRef{V: "a", W: "b"}})
		graphLabelOf(g).Set("dummyChains", []string{"d1"})
		g.SetPath([]string{"a", "d1", "b"})
		parentDummyChains(g)
		if got := g.Parent("d1"); got != "" {
			t.Fatalf("parent(d1) = %q, want root", got)
		}
	})
	t.Run("uses the tail's parent for the first node", func(t *testing.T) {
		g := newGraph()
		g.SetParent("a", "sg1")
		g.SetNode("sg1", Attributes{"minRank": 0.0, "maxRank": 2.0})
		g.SetNode("d1", Attributes{"edgeObj": graph.EdgeRef{V: "a", W: "b"}, "rank": 2.0})
		graphLabelOf(g).Set("dummyChains", []string{"d1"})
		g.SetPath([]string{"a", "d1", "b"})
		parentDummyChains(g)
		if got := g.Parent("d1"); got != "sg1" {
			t.Fatalf("parent(d1) = %q, want sg1", got)
		}
	})
	t.Run("uses the head's parent when the tail is top level", func(t *testing.T) {
		g := newGraph()
		g.SetParent("b", "sg1")
		g.SetNode("sg1", Attributes{"minRank": 1.0, "maxRank": 3.0})
		g.SetNode("d1", Attributes{"edgeObj": graph.EdgeRef{V: "a", W: "b"}, "rank": 1.0})
		graphLabelOf(g).Set("dummyChains", []string{"d1"})
		g.SetPath([]string{"a", "d1", "b"})
		parentDummyChains(g)
		if got := g.Parent("d1"); got != "sg1" {
			t.Fatalf("parent(d1) = %q, want sg1", got)
		}
	})
	t.Run("handles a long chain starting in a subgraph", func(t *testing.T) {
		g := newGraph()
		g.SetParent("a", "sg1")
		g.SetNode("sg1", Attributes{"minRank": 0.0, "maxRank": 2.0})
		g.SetNode("d1", Attributes{"edgeObj": graph.EdgeRef{V: "a", W: "b"}, "rank": 2.0})
		g.SetNode("d2", Attributes{"rank": 3.0})
		g.SetNode("d3", Attributes{"rank": 4.0})
		graphLabelOf(g).Set("dummyChains", []string{"d1"})
		g.SetPath([]string{"a", "d1", "d2", "d3", "b"})
		parentDummyChains(g)
		if got := g.Parent("d1"); got != "sg1" {
			t.Fatalf("parent(d1) = %q, want sg1", got)
		}
		if g.Parent("d2") != "" || g.Parent("d3") != "" {
			t.Fatalf("d2/d3 should be top level: %q %q", g.Parent("d2"), g.Parent("d3"))
		}
	})
	t.Run("handles a long chain ending in a subgraph", func(t *testing.T) {
		g := newGraph()
		g.SetParent("b", "sg1")
		g.SetNode("sg1", Attributes{"minRank": 3.0, "maxRank": 5.0})
		g.SetNode("d1", Attributes{"edgeObj": graph.EdgeRef{V: "a", W: "b"}, "rank": 1.0})
		g.SetNode("d2", Attributes{"rank": 2.0})
		g.SetNode("d3", Attributes{"rank": 3.0})
		graphLabelOf(g).Set("dummyChains", []string{"d1"})
		g.SetPath([]string{"a", "d1", "d2", "d3", "b"})
		parentDummyChains(g)
		if g.Parent("d1") != "" || g.Parent("d2") != "" {
			t.Fatalf("d1/d2 should be top level: %q %q", g.Parent("d1"), g.Parent("d2"))
		}
		if got := g.Parent("d3"); got != "sg1" {
			t.Fatalf("parent(d3) = %q, want sg1", got)
		}
	})
}

// Ported from src/dagre/add-border-segments.test.js.

func TestAddBorderSegments(t *testing.T) {
	t.Run("adds border nodes to a subgraph", func(t *testing.T) {
		g := graph.NewWithOptions(graph.Options{Directed: true, Compound: true})
		g.SetGraph(Attributes{})
		g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
		g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{} })
		g.SetParent("a", "sg")
		g.SetNode("sg", Attributes{"minRank": 0.0, "maxRank": 2.0})
		addBorderSegments(g)
		sg := nodeLabelOf(g, "sg")
		lefts, _ := sg.Get("borderLeft")
		rights, _ := sg.Get("borderRight")
		lm, _ := lefts.(map[int]string)
		rm, _ := rights.(map[int]string)
		if len(lm) != 3 || len(rm) != 3 {
			t.Fatalf("border nodes = %v / %v", lm, rm)
		}
		for rank := 0; rank < 3; rank++ {
			left := lm[rank]
			if g.Parent(left) != "sg" {
				t.Fatalf("parent(%s) = %q, want sg", left, g.Parent(left))
			}
			if got := nodeLabelOf(g, left).Str("borderType"); got != "borderLeft" {
				t.Fatalf("borderType = %q", got)
			}
			if got := nodeLabelOf(g, left).Float("rank"); got != float64(rank) {
				t.Fatalf("border rank = %v, want %v", got, rank)
			}
			if rank > 0 {
				prev := lm[rank-1]
				if !g.HasEdge(prev, left) {
					t.Fatalf("missing border chain edge %s->%s", prev, left)
				}
			}
		}
	})
}

// Ported from src/dagre/coordinate-system.test.js.

func TestCoordinateSystem(t *testing.T) {
	newGraph := func() *graph.Graph {
		g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true})
		g.SetGraph(Attributes{"rankdir": "tb"})
		g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
		g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{} })
		return g
	}

	t.Run("adjust does nothing for TB", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{"width": 10.0, "height": 20.0})
		g.SetEdge("a", "b", Attributes{"width": 30.0, "height": 40.0})
		coordinateSystemAdjust(g)
		if got := nodeLabelOf(g, "a").Float("width"); got != 10 {
			t.Fatalf("width = %v, want 10", got)
		}
	})
	t.Run("adjust swaps width and height for LR", func(t *testing.T) {
		g := newGraph()
		g.Graph().(Attributes).Set("rankdir", "LR")
		g.SetNode("a", Attributes{"width": 10.0, "height": 20.0})
		g.SetEdge("a", "b", Attributes{"width": 30.0, "height": 40.0})
		coordinateSystemAdjust(g)
		if nodeLabelOf(g, "a").Float("width") != 20 || edgeLabel(g, "a", "b", "").Float("width") != 40 {
			t.Fatalf("swap failed: %v %v", nodeLabelOf(g, "a"), edgeLabel(g, "a", "b", ""))
		}
	})
	t.Run("undo mirrors y for BT", func(t *testing.T) {
		g := newGraph()
		g.Graph().(Attributes).Set("rankdir", "BT")
		g.SetNode("a", Attributes{"x": 1.0, "y": 2.0})
		g.SetEdge("a", "b", Attributes{"points": []Point{{X: 1, Y: 2}}, "x": 3.0, "y": 4.0})
		coordinateSystemUndo(g)
		if nodeLabelOf(g, "a").Float("y") != -2 {
			t.Fatalf("node y = %v", nodeLabelOf(g, "a").Float("y"))
		}
		edge := edgeLabel(g, "a", "b", "")
		if edge.Points("points")[0].Y != -2 || edge.Float("y") != -4 {
			t.Fatalf("edge = %v", edge)
		}
	})
	t.Run("undo swaps x and y for LR", func(t *testing.T) {
		g := newGraph()
		g.Graph().(Attributes).Set("rankdir", "LR")
		g.SetNode("a", Attributes{"x": 1.0, "y": 2.0, "width": 10.0, "height": 20.0})
		g.SetEdge("a", "b", Attributes{"points": []Point{{X: 1, Y: 2}}, "x": 3.0, "y": 4.0})
		coordinateSystemUndo(g)
		label := nodeLabelOf(g, "a")
		if label.Float("x") != 2 || label.Float("y") != 1 || label.Float("width") != 20 || label.Float("height") != 10 {
			t.Fatalf("node = %v", label)
		}
		edge := edgeLabel(g, "a", "b", "")
		if edge.Float("x") != 4 || edge.Float("y") != 3 {
			t.Fatalf("edge = %v", edge)
		}
	})
	t.Run("undo swaps and mirrors for RL", func(t *testing.T) {
		g := newGraph()
		g.Graph().(Attributes).Set("rankdir", "RL")
		g.SetNode("a", Attributes{"x": 1.0, "y": 2.0})
		coordinateSystemUndo(g)
		label := nodeLabelOf(g, "a")
		if label.Float("x") != -2 || label.Float("y") != 1 {
			t.Fatalf("node = %v", label)
		}
	})
}

// Ported from src/dagre/util.test.js.

func TestUtil_IntersectRect(t *testing.T) {
	rect := Attributes{"x": 10.0, "y": 20.0, "width": 100.0, "height": 200.0}
	// Straight down: the intersection is the bottom edge midpoint.
	if got := intersectRect(rect, Point{X: 10, Y: 120}); got != (Point{X: 10, Y: 120}) {
		t.Fatalf("intersectRect = %v", got)
	}
	// Straight right: the intersection is the right edge midpoint.
	if got := intersectRect(rect, Point{X: 110, Y: 20}); got != (Point{X: 60, Y: 20}) {
		t.Fatalf("intersectRect = %v", got)
	}
	// A degenerate point (same as the centre) degrades to the centre instead of
	// throwing like upstream.
	if got := intersectRect(rect, Point{X: 10, Y: 20}); got != (Point{X: 10, Y: 20}) {
		t.Fatalf("intersectRect degenerate = %v", got)
	}
}

func TestUtil_BuildLayerMatrix(t *testing.T) {
	g := graph.New()
	g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0})
	g.SetNode("b", Attributes{"rank": 1.0, "order": 0.0})
	g.SetNode("c", Attributes{"rank": 1.0, "order": 1.0})
	m := buildLayerMatrix(g)
	if len(m) != 2 {
		t.Fatalf("layers = %v", m)
	}
	if !reflect.DeepEqual(m[0], []string{"a"}) || !reflect.DeepEqual(m[1], []string{"b", "c"}) {
		t.Fatalf("layering = %v", m)
	}
}

func TestUtil_NormalizeRanksAndRemoveEmptyRanks(t *testing.T) {
	g := graph.New()
	g.SetGraph(Attributes{"nodeRankFactor": 1.0})
	g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g.SetNode("a", Attributes{"rank": 10.0})
	g.SetNode("b", Attributes{"rank": 20.0})
	normalizeRanks(g)
	if nodeRank(g, "a") != 0 || nodeRank(g, "b") != 10 {
		t.Fatalf("ranks = %v %v", nodeRank(g, "a"), nodeRank(g, "b"))
	}
	// With nodeRankFactor 1 no layer is dropped (upstream behaviour).
	removeEmptyRanks(g)
	if nodeRank(g, "a") != 0 || nodeRank(g, "b") != 10 {
		t.Fatalf("ranks after removeEmptyRanks = %v %v", nodeRank(g, "a"), nodeRank(g, "b"))
	}
	g2 := graph.New()
	g2.SetGraph(Attributes{"nodeRankFactor": 3.0})
	g2.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g2.SetNode("a", Attributes{"rank": 0.0})
	g2.SetNode("b", Attributes{"rank": 4.0})
	removeEmptyRanks(g2)
	// Ranks 1..3 are empty; only ranks that are not multiples of
	// nodeRankFactor shrink the offset, so rank 4 collapses to 2 (upstream
	// does exactly the same).
	if nodeRank(g2, "b") != 2 {
		t.Fatalf("rank(b) = %v, want 2", nodeRank(g2, "b"))
	}
}

func TestUtil_SimplifyAndAsNonCompound(t *testing.T) {
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})
	g.SetGraph(Attributes{})
	g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{} })
	g.SetNode("a", Attributes{"width": 10.0})
	g.SetNode("b", Attributes{})
	g.SetEdge("a", "b", Attributes{"weight": 2.0, "minlen": 1.0})
	g.SetEdge("a", "b", Attributes{"weight": 3.0, "minlen": 2.0}, "multi")
	simple := simplify(g)
	label := edgeLabel(simple, "a", "b", "")
	if label.Float("weight") != 5 || label.Float("minlen") != 2 {
		t.Fatalf("simplified = %v", label)
	}
	if simple.EdgeCount() != 1 {
		t.Fatalf("edgeCount = %d", simple.EdgeCount())
	}

	g.SetParent("a", "sg")
	g.SetNode("sg", Attributes{})
	nonCompound := asNonCompoundGraph(g)
	if nonCompound.HasNode("sg") {
		t.Fatal("compound nodes must be dropped")
	}
	if !nonCompound.HasNode("a") || !nonCompound.HasNode("b") {
		t.Fatal("leaf nodes must be kept")
	}
}

func TestUtil_Partition(t *testing.T) {
	lhs, rhs := partition([]int{1, 2, 3, 4}, func(v int) bool { return v%2 == 0 })
	if !reflect.DeepEqual(lhs, []int{2, 4}) || !reflect.DeepEqual(rhs, []int{1, 3}) {
		t.Fatalf("partition = %v / %v", lhs, rhs)
	}
}

func TestUtil_MaxRankAndAddDummyNode(t *testing.T) {
	g := graph.New()
	g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g.SetNode("a", Attributes{"rank": 2.0})
	g.SetNode("b", Attributes{"rank": 5.0})
	if got := maxRank(g); got != 5 {
		t.Fatalf("maxRank = %d", got)
	}
	v := addDummyNode(g, "edge", Attributes{}, "_d")
	if label := nodeLabelOf(g, v); label.Str("dummy") != "edge" {
		t.Fatalf("dummy label = %v", label)
	}
}

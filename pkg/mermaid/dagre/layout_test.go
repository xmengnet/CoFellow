package dagre

import (
	"fmt"
	"math"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/layout.test.js plus end-to-end property checks.

// layoutTestGraph builds the graph shape layout.test.js uses: a directed
// compound multigraph whose edge labels carry dagre's defaults.
func layoutTestGraph() *graph.Graph {
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})
	g.SetGraph(Attributes{})
	g.SetDefaultEdgeLabel(func(string, string, string) any {
		return Attributes{"minlen": 1.0, "weight": 1.0, "width": 0.0, "height": 0.0, "labelpos": "r"}
	})
	return g
}

func setNodeSize(g *graph.Graph, v string, w, h float64) {
	g.SetNode(v, &NodeLabel{Width: w, Height: h})
}

// mustLayout runs Layout and fails the test on error.
func mustLayout(t *testing.T, g *graph.Graph, opts Options) {
	t.Helper()
	if err := Layout(g, opts); err != nil {
		t.Fatalf("layout: %v", err)
	}
}

// nodeXY reads x/y from a *NodeLabel label.
func nodeXY(t *testing.T, g *graph.Graph, v string) (float64, float64) {
	t.Helper()
	label, ok := g.Node(v).(*NodeLabel)
	if !ok {
		t.Fatalf("node %s does not carry a *NodeLabel", v)
	}
	return label.X, label.Y
}

// edgeLabelOf reads the *EdgeLabel of an edge.
func edgeLabelOf(t *testing.T, g *graph.Graph, v, w string) *EdgeLabel {
	t.Helper()
	label, ok := g.Edge(v, w).(*EdgeLabel)
	if !ok {
		t.Fatalf("edge %s->%s does not carry a *EdgeLabel", v, w)
	}
	return label
}

func TestLayout_SingleNode(t *testing.T) {
	g := layoutTestGraph()
	setNodeSize(g, "a", 50, 100)
	mustLayout(t, g, Options{})
	x, y := nodeXY(t, g, "a")
	if x != 25 || y != 50 {
		t.Fatalf("a = (%v, %v), want (25, 50)", x, y)
	}
}

func TestLayout_TwoNodesOnTheSameRank(t *testing.T) {
	g := layoutTestGraph()
	setNodeSize(g, "a", 50, 100)
	setNodeSize(g, "b", 75, 200)
	mustLayout(t, g, Options{Nodesep: 200})
	ax, ay := nodeXY(t, g, "a")
	bx, by := nodeXY(t, g, "b")
	if ax != 25 || ay != 100 {
		t.Fatalf("a = (%v, %v)", ax, ay)
	}
	if want := 50.0 + 200 + 75.0/2; bx != want || by != 100 {
		t.Fatalf("b = (%v, %v), want (%v, 100)", bx, by, want)
	}
}

func TestLayout_TwoNodesConnectedByAnEdge(t *testing.T) {
	g := layoutTestGraph()
	setNodeSize(g, "a", 50, 100)
	setNodeSize(g, "b", 75, 200)
	g.SetEdge("a", "b", &EdgeLabel{})
	mustLayout(t, g, Options{Ranksep: 300})
	ax, ay := nodeXY(t, g, "a")
	bx, by := nodeXY(t, g, "b")
	if ax != 37.5 || ay != 50 {
		t.Fatalf("a = (%v, %v)", ax, ay)
	}
	if bx != 37.5 || by != 100+300+100 {
		t.Fatalf("b = (%v, %v)", bx, by)
	}
	label := edgeLabelOf(t, g, "a", "b")
	if label.HasXY {
		t.Fatalf("an edge with no label must not get a label position")
	}
}

func TestLayout_EdgeWithLabel(t *testing.T) {
	g := layoutTestGraph()
	setNodeSize(g, "a", 50, 100)
	setNodeSize(g, "b", 75, 200)
	g.SetEdge("a", "b", &EdgeLabel{Width: 60, Height: 70, Labelpos: "c"})
	mustLayout(t, g, Options{Ranksep: 300})
	ax, ay := nodeXY(t, g, "a")
	bx, by := nodeXY(t, g, "b")
	if ax != 37.5 || ay != 50 {
		t.Fatalf("a = (%v, %v)", ax, ay)
	}
	if bx != 37.5 || by != 100+150+70+150+100 {
		t.Fatalf("b = (%v, %v), want (37.5, %v)", bx, by, 100+150+70+150+100)
	}
	label := edgeLabelOf(t, g, "a", "b")
	if !label.HasXY || label.X != 37.5 || label.Y != 100+150+70.0/2 {
		t.Fatalf("edge label position = (%v, %v) hasXY=%v", label.X, label.Y, label.HasXY)
	}
}

func TestLayout_LongEdgeLabelWidensTheDrawing(t *testing.T) {
	for _, rankdir := range []string{"TB", "BT", "LR", "RL"} {
		rankdir := rankdir
		t.Run(rankdir, func(t *testing.T) {
			g := layoutTestGraph()
			for _, v := range []string{"a", "b", "c", "d"} {
				setNodeSize(g, v, 10, 10)
			}
			g.SetEdge("a", "c", &EdgeLabel{Width: 2000, Height: 10, Labelpos: "c"})
			g.SetEdge("b", "d", &EdgeLabel{Width: 1, Height: 1})
			mustLayout(t, g, Options{Rankdir: rankdir, Nodesep: 10, Edgesep: 10})

			var p1, p2 float64
			if rankdir == "TB" || rankdir == "BT" {
				e1 := edgeLabelOf(t, g, "a", "c")
				b, _ := nodeXY(t, g, "b")
				p1 = e1.X
				p2 = b
			} else {
				ax, _ := nodeXY(t, g, "a")
				cx, _ := nodeXY(t, g, "c")
				p1, p2 = ax, cx
			}
			if math.Abs(p1-p2) <= 1000 {
				t.Fatalf("expected the label to separate the nodes, got |%v - %v|", p1, p2)
			}
		})
	}
}

func TestLayout_LabelOffset(t *testing.T) {
	for _, rankdir := range []string{"TB", "BT", "LR", "RL"} {
		rankdir := rankdir
		t.Run(rankdir, func(t *testing.T) {
			g := layoutTestGraph()
			for _, v := range []string{"a", "b", "c", "d"} {
				setNodeSize(g, v, 10, 10)
			}
			g.SetEdge("a", "b", &EdgeLabel{Width: 10, Height: 10, Labelpos: "l", Labeloffset: 1000})
			g.SetEdge("c", "d", &EdgeLabel{Width: 10, Height: 10, Labelpos: "r", Labeloffset: 1000})
			mustLayout(t, g, Options{Rankdir: rankdir, Nodesep: 10, Edgesep: 10})

			ab := edgeLabelOf(t, g, "a", "b")
			cd := edgeLabelOf(t, g, "c", "d")
			if rankdir == "TB" || rankdir == "BT" {
				if got, want := ab.X-ab.Points[0].X, -1000-10.0/2; got != want {
					t.Fatalf("a->b label offset = %v, want %v", got, want)
				}
				if got, want := cd.X-cd.Points[0].X, 1000+10.0/2; got != want {
					t.Fatalf("c->d label offset = %v, want %v", got, want)
				}
			} else {
				if got, want := ab.Y-ab.Points[0].Y, -1000-10.0/2; got != want {
					t.Fatalf("a->b label offset = %v, want %v", got, want)
				}
				if got, want := cd.Y-cd.Points[0].Y, 1000+10.0/2; got != want {
					t.Fatalf("c->d label offset = %v, want %v", got, want)
				}
			}
		})
	}
}

func TestLayout_LongEdgeWithLabel(t *testing.T) {
	g := layoutTestGraph()
	setNodeSize(g, "a", 50, 100)
	setNodeSize(g, "b", 75, 200)
	g.SetEdge("a", "b", &EdgeLabel{Width: 60, Height: 70, Minlen: 2, Labelpos: "c"})
	mustLayout(t, g, Options{Ranksep: 300})
	label := edgeLabelOf(t, g, "a", "b")
	_, ay := nodeXY(t, g, "a")
	_, by := nodeXY(t, g, "b")
	if label.X != 37.5 {
		t.Fatalf("edge x = %v, want 37.5", label.X)
	}
	if !(label.Y > ay && label.Y < by) {
		t.Fatalf("edge y = %v, want between %v and %v", label.Y, ay, by)
	}
}

func TestLayout_ShortCycle(t *testing.T) {
	g := layoutTestGraph()
	setNodeSize(g, "a", 100, 100)
	setNodeSize(g, "b", 100, 100)
	g.SetEdge("a", "b", &EdgeLabel{Weight: 2})
	g.SetEdge("b", "a", &EdgeLabel{})
	mustLayout(t, g, Options{Ranksep: 200})
	ax, ay := nodeXY(t, g, "a")
	bx, by := nodeXY(t, g, "b")
	if ax != 50 || ay != 50 || bx != 50 || by != 100+200+50 {
		t.Fatalf("a = (%v,%v) b = (%v,%v)", ax, ay, bx, by)
	}
	ab := edgeLabelOf(t, g, "a", "b")
	if len(ab.Points) < 2 || !(ab.Points[1].Y > ab.Points[0].Y) {
		t.Fatalf("a->b points = %v", ab.Points)
	}
	ba := edgeLabelOf(t, g, "b", "a")
	if len(ba.Points) < 2 || !(ba.Points[0].Y > ba.Points[1].Y) {
		t.Fatalf("b->a points = %v", ba.Points)
	}
}

func TestLayout_AddsRectangleIntersects(t *testing.T) {
	g := layoutTestGraph()
	setNodeSize(g, "a", 100, 100)
	setNodeSize(g, "b", 100, 100)
	g.SetEdge("a", "b", &EdgeLabel{})
	mustLayout(t, g, Options{Ranksep: 200})
	points := edgeLabelOf(t, g, "a", "b").Points
	want := []Point{
		{X: 50, Y: 100},
		{X: 50, Y: 100 + 200.0/2},
		{X: 50, Y: 100 + 200},
	}
	if len(points) != len(want) {
		t.Fatalf("points = %v, want %v", points, want)
	}
	for i := range want {
		if points[i] != want[i] {
			t.Fatalf("point %d = %v, want %v", i, points[i], want[i])
		}
	}
}

func TestLayout_AddsRectangleIntersectsForMultiRankEdges(t *testing.T) {
	g := layoutTestGraph()
	setNodeSize(g, "a", 100, 100)
	setNodeSize(g, "b", 100, 100)
	g.SetEdge("a", "b", &EdgeLabel{Minlen: 2})
	mustLayout(t, g, Options{Ranksep: 200})
	points := edgeLabelOf(t, g, "a", "b").Points
	want := []Point{
		{X: 50, Y: 100},
		{X: 50, Y: 100 + 200.0/2},
		{X: 50, Y: 100 + 400.0/2},
		{X: 50, Y: 100 + 600.0/2},
		{X: 50, Y: 100 + 800.0/2},
	}
	if len(points) != len(want) {
		t.Fatalf("points = %v, want %v", points, want)
	}
	for i := range want {
		if points[i] != want[i] {
			t.Fatalf("point %d = %v, want %v", i, points[i], want[i])
		}
	}
}

func TestLayout_SelfLoop(t *testing.T) {
	for _, rankdir := range []string{"TB", "BT", "LR", "RL"} {
		rankdir := rankdir
		t.Run("in rankdir = "+rankdir, func(t *testing.T) {
			g := layoutTestGraph()
			setNodeSize(g, "a", 100, 100)
			g.SetEdge("a", "a", &EdgeLabel{Width: 50, Height: 50})
			mustLayout(t, g, Options{Rankdir: rankdir, Edgesep: 75})
			node := g.Node("a").(*NodeLabel)
			points := edgeLabelOf(t, g, "a", "a").Points
			if len(points) != 7 {
				t.Fatalf("self loop points = %d, want 7", len(points))
			}
			for _, p := range points {
				if rankdir != "LR" && rankdir != "RL" {
					if !(p.X > node.X) {
						t.Fatalf("point %v should be right of the node (%v)", p, node.X)
					}
					if math.Abs(p.Y-node.Y) > node.Height/2 {
						t.Fatalf("point %v outside the node height", p)
					}
				} else {
					if !(p.Y > node.Y) {
						t.Fatalf("point %v should be below the node (%v)", p, node.Y)
					}
					if math.Abs(p.X-node.X) > node.Width/2 {
						t.Fatalf("point %v outside the node width", p)
					}
				}
			}
		})
	}
}

func TestLayout_Subgraphs(t *testing.T) {
	t.Run("can layout a graph with subgraphs", func(t *testing.T) {
		g := layoutTestGraph()
		setNodeSize(g, "a", 50, 50)
		g.SetParent("a", "sg1")
		g.SetNode("sg1", &NodeLabel{})
		mustLayout(t, g, Options{})
		sg := g.Node("sg1").(*NodeLabel)
		if sg.Width <= 50 || sg.Height <= 50 {
			t.Fatalf("subgraph size = %vx%v", sg.Width, sg.Height)
		}
	})

	t.Run("minimizes the height of subgraphs", func(t *testing.T) {
		g := layoutTestGraph()
		for _, v := range []string{"a", "b", "c", "d", "x", "y"} {
			setNodeSize(g, v, 50, 50)
		}
		g.SetPath([]string{"a", "b", "c", "d"})
		g.SetEdge("a", "x", &EdgeLabel{Weight: 100})
		g.SetEdge("y", "d", &EdgeLabel{Weight: 100})
		g.SetParent("x", "sg")
		g.SetParent("y", "sg")
		g.SetNode("sg", &NodeLabel{})
		mustLayout(t, g, Options{})
		_, xy := nodeXY(t, g, "x")
		_, yy := nodeXY(t, g, "y")
		if xy != yy {
			t.Fatalf("x.y = %v, y.y = %v, want them on the same rank", xy, yy)
		}
	})

	t.Run("can layout subgraphs with different rankdirs", func(t *testing.T) {
		g := layoutTestGraph()
		setNodeSize(g, "a", 50, 50)
		g.SetNode("sg", &NodeLabel{})
		g.SetParent("a", "sg")
		for _, rankdir := range []string{"tb", "bt", "lr", "rl"} {
			mustLayout(t, g, Options{Rankdir: rankdir})
			sg := g.Node("sg").(*NodeLabel)
			if sg.Width <= 50 || sg.Height <= 50 || sg.X <= 25 || sg.Y <= 25 {
				t.Fatalf("%s: sg = (%v,%v) %vx%v", rankdir, sg.X, sg.Y, sg.Width, sg.Height)
			}
		}
	})
}

func TestLayout_AddsDimensionsToTheGraph(t *testing.T) {
	g := layoutTestGraph()
	setNodeSize(g, "a", 100, 50)
	mustLayout(t, g, Options{})
	label := g.Graph().(Attributes)
	if label.Float("width") != 100 || label.Float("height") != 50 {
		t.Fatalf("graph size = %vx%v", label.Float("width"), label.Float("height"))
	}
}

func TestLayout_KeepsCoordinatesInTheBoundingBox(t *testing.T) {
	for _, rankdir := range []string{"TB", "BT", "LR", "RL"} {
		rankdir := rankdir
		t.Run(rankdir, func(t *testing.T) {
			t.Run("node", func(t *testing.T) {
				g := layoutTestGraph()
				setNodeSize(g, "a", 100, 200)
				mustLayout(t, g, Options{Rankdir: rankdir})
				x, y := nodeXY(t, g, "a")
				if x != 50 || y != 100 {
					t.Fatalf("a = (%v, %v), want (50, 100)", x, y)
				}
			})
			t.Run("edge labelpos l", func(t *testing.T) {
				g := layoutTestGraph()
				setNodeSize(g, "a", 100, 100)
				setNodeSize(g, "b", 100, 100)
				g.SetEdge("a", "b", &EdgeLabel{Width: 1000, Height: 2000, Labelpos: "l", Labeloffset: 0})
				mustLayout(t, g, Options{Rankdir: rankdir})
				label := edgeLabelOf(t, g, "a", "b")
				if rankdir == "TB" || rankdir == "BT" {
					if label.X != 500 {
						t.Fatalf("edge x = %v, want 500", label.X)
					}
				} else if label.Y != 1000 {
					t.Fatalf("edge y = %v, want 1000", label.Y)
				}
			})
		})
	}
}

func TestLayout_TreatsAttributesCaseInsensitively(t *testing.T) {
	g := layoutTestGraph()
	// Note the capital S, like the upstream test.
	g.Graph().(Attributes).Set("nodeSep", 200.0)
	setNodeSize(g, "a", 50, 100)
	setNodeSize(g, "b", 75, 200)
	mustLayout(t, g, Options{})
	ax, ay := nodeXY(t, g, "a")
	bx, _ := nodeXY(t, g, "b")
	if ax != 25 || ay != 100 || bx != 50+200+37.5 {
		t.Fatalf("a = (%v,%v) b.x = %v", ax, ay, bx)
	}
}

/* === end-to-end property checks ========================================= */

// loginFlowGraph is the mermaid "login flow" the CoFellow flow renderer draws:
// a long edge (B->C), a cross edge (F->C) and the back edge G->E that closes a
// cycle. It used to collapse C and G onto the same coordinate.
func loginFlowGraph() *graph.Graph {
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})
	g.SetGraph(Attributes{})
	g.SetDefaultEdgeLabel(func(string, string, string) any {
		return Attributes{"minlen": 1.0, "weight": 1.0, "width": 0.0, "height": 0.0, "labelpos": "r"}
	})
	sizes := map[string][2]float64{
		"A": {100, 40}, "B": {120, 40}, "C": {120, 40}, "D": {140, 40},
		"E": {140, 40}, "F": {140, 40}, "G": {120, 40}, "H": {100, 40},
	}
	for _, v := range []string{"A", "B", "C", "D", "E", "F", "G", "H"} {
		g.SetNode(v, &NodeLabel{Width: sizes[v][0], Height: sizes[v][1]})
	}
	label := func() *EdgeLabel { return &EdgeLabel{Width: 30, Height: 20, Labelpos: "c"} }
	g.SetEdge("A", "B", &EdgeLabel{})
	g.SetEdge("B", "C", label())
	g.SetEdge("B", "D", label())
	g.SetEdge("D", "E", &EdgeLabel{})
	g.SetEdge("E", "F", &EdgeLabel{})
	g.SetEdge("F", "C", label())
	g.SetEdge("F", "G", label())
	g.SetEdge("G", "E", &EdgeLabel{})
	g.SetEdge("C", "H", &EdgeLabel{})
	return g
}

func TestLayout_LoginFlowRegression(t *testing.T) {
	g := loginFlowGraph()
	if err := Layout(g, Options{}); err != nil {
		t.Fatalf("layout: %v", err)
	}

	// C and G are on the same rank but must be side by side, not collapsed.
	cx, cy := nodeXY(t, g, "C")
	gx, gy := nodeXY(t, g, "G")
	if cy != gy {
		t.Fatalf("C.y = %v, G.y = %v, want the same rank", cy, gy)
	}
	if math.Abs(cx-gx) < 100 {
		t.Fatalf("C = (%v,%v) and G = (%v,%v) collapsed", cx, cy, gx, gy)
	}

	// B->C spans several ranks, so it must be a routed polyline, not a straight
	// vertical segment through D/E/F.
	bc := edgeLabelOf(t, g, "B", "C")
	if len(bc.Points) < 5 {
		t.Fatalf("B->C has %d points, want a routed long edge", len(bc.Points))
	}
	straight := true
	for _, p := range bc.Points[1:] {
		if math.Abs(p.X-bc.Points[0].X) > 1e-9 {
			straight = false
			break
		}
	}
	if straight {
		t.Fatalf("B->C is a straight vertical line: %v", bc.Points)
	}

	// Nothing may overlap, every edge must have points and the ranks must grow
	// downwards.
	assertLayoutSane(t, g)
	assertDirections(t, g, "TB")
}

func TestLayout_EndToEndProperties(t *testing.T) {
	cases := []struct {
		name  string
		build func() *graph.Graph
	}{
		{"chain", func() *graph.Graph { return chainGraph() }},
		{"diamond", func() *graph.Graph { return diamondGraph() }},
		{"cycle", func() *graph.Graph { return cycleGraph() }},
		{"multi edge", func() *graph.Graph { return multiEdgeGraph() }},
		{"nested subgraphs", func() *graph.Graph { return nestedGraph() }},
		{"login flow", func() *graph.Graph { return loginFlowGraph() }},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			for _, rankdir := range []string{"TB", "BT", "LR", "RL"} {
				g := tc.build()
				if err := Layout(g, Options{Rankdir: rankdir}); err != nil {
					t.Fatalf("%s: layout: %v", rankdir, err)
				}
				assertLayoutSane(t, g)
				assertDirections(t, g, rankdir)
				label := g.Graph().(Attributes)
				if label.Float("width") <= 0 || label.Float("height") <= 0 {
					t.Fatalf("%s: graph size = %vx%v", rankdir, label.Float("width"), label.Float("height"))
				}
			}
		})
	}
}

func chainGraph() *graph.Graph {
	g := layoutTestGraph()
	for _, v := range []string{"A", "B", "C"} {
		setNodeSize(g, v, 60, 40)
	}
	g.SetEdge("A", "B", &EdgeLabel{})
	g.SetEdge("B", "C", &EdgeLabel{})
	return g
}

func diamondGraph() *graph.Graph {
	g := layoutTestGraph()
	for _, v := range []string{"A", "B", "C", "D"} {
		setNodeSize(g, v, 50, 40)
	}
	g.SetEdge("A", "B", &EdgeLabel{})
	g.SetEdge("A", "C", &EdgeLabel{})
	g.SetEdge("B", "D", &EdgeLabel{})
	g.SetEdge("C", "D", &EdgeLabel{})
	return g
}

func cycleGraph() *graph.Graph {
	g := layoutTestGraph()
	for _, v := range []string{"A", "B", "C"} {
		setNodeSize(g, v, 50, 40)
	}
	g.SetEdge("A", "B", &EdgeLabel{})
	g.SetEdge("B", "C", &EdgeLabel{})
	g.SetEdge("C", "A", &EdgeLabel{})
	return g
}

func multiEdgeGraph() *graph.Graph {
	g := layoutTestGraph()
	setNodeSize(g, "A", 50, 40)
	setNodeSize(g, "B", 50, 40)
	g.SetEdge("A", "B", &EdgeLabel{}, "one")
	g.SetEdge("A", "B", &EdgeLabel{}, "two")
	return g
}

func nestedGraph() *graph.Graph {
	g := layoutTestGraph()
	for _, v := range []string{"A", "B", "C", "D"} {
		setNodeSize(g, v, 50, 40)
	}
	g.SetNode("outer", &NodeLabel{})
	g.SetNode("inner", &NodeLabel{})
	g.SetParent("A", "inner")
	g.SetParent("B", "inner")
	g.SetParent("inner", "outer")
	g.SetParent("C", "outer")
	g.SetNode("other", &NodeLabel{})
	g.SetParent("D", "other")
	g.SetEdge("A", "C", &EdgeLabel{})
	g.SetEdge("B", "D", &EdgeLabel{})
	g.SetEdge("C", "D", &EdgeLabel{})
	return g
}

// assertLayoutSane checks the invariants every dagre layout must satisfy.
func assertLayoutSane(t *testing.T, g *graph.Graph) {
	t.Helper()
	nodes := g.Nodes()
	for _, v := range nodes {
		label, ok := g.Node(v).(*NodeLabel)
		if !ok {
			t.Fatalf("node %s has no *NodeLabel", v)
		}
		if math.IsNaN(label.X) || math.IsNaN(label.Y) {
			t.Fatalf("node %s has NaN coordinates", v)
		}
		if label.Width <= 0 || label.Height <= 0 {
			t.Fatalf("node %s has a non positive size: %vx%v", v, label.Width, label.Height)
		}
		if label.X-label.Width/2 < -1e-6 || label.Y-label.Height/2 < -1e-6 {
			t.Fatalf("node %s is outside the drawing: (%v,%v) %vx%v", v, label.X, label.Y, label.Width, label.Height)
		}
	}
	// No two leaf nodes may overlap. Compound nodes (subgraphs) are bounding
	// boxes around their children, so they do overlap them by design.
	leaves := make([]string, 0, len(nodes))
	for _, v := range nodes {
		if len(g.Children(v)) == 0 {
			leaves = append(leaves, v)
		}
	}
	for i := 0; i < len(leaves); i++ {
		for j := i + 1; j < len(leaves); j++ {
			a := g.Node(leaves[i]).(*NodeLabel)
			b := g.Node(leaves[j]).(*NodeLabel)
			dx := math.Abs(a.X - b.X)
			dy := math.Abs(a.Y - b.Y)
			if dx < (a.Width+b.Width)/2-1e-6 && dy < (a.Height+b.Height)/2-1e-6 {
				t.Fatalf("nodes %s and %s overlap: %+v %+v", leaves[i], leaves[j], *a, *b)
			}
		}
	}
	// Every edge must have points and no NaNs.
	for _, e := range g.Edges() {
		el, ok := g.Edge(e.V, e.W, e.Name).(*EdgeLabel)
		if !ok {
			t.Fatalf("edge %v has no *EdgeLabel", e)
		}
		if len(el.Points) < 3 {
			t.Fatalf("edge %v has %d points", e, len(el.Points))
		}
		for _, p := range el.Points {
			if math.IsNaN(p.X) || math.IsNaN(p.Y) {
				t.Fatalf("edge %v has NaN points", e)
			}
		}
		// Upstream's bounding box only covers nodes and labelled edges, so edge
		// points may stick out; they must at least stay in the drawing when the
		// margin absorbs them. Nothing to assert beyond finiteness here.
	}
	if len(g.Edges()) == 0 && g.EdgeCount() != 0 {
		t.Fatalf("edge bookkeeping is inconsistent")
	}
}

// assertDirections checks that successors are placed in the requested direction
// relative to their predecessors (reversed edges excluded).
func assertDirections(t *testing.T, g *graph.Graph, rankdir string) {
	t.Helper()
	for _, e := range g.Edges() {
		from := nodeLabelOf(g, e.V)
		to := nodeLabelOf(g, e.W)
		if !from.Has("rank") || !to.Has("rank") {
			continue
		}
		if to.Float("rank") <= from.Float("rank") {
			continue // a reversed (cycle breaking) edge
		}
		fx, fy := from.Float("x"), from.Float("y")
		tx, ty := to.Float("x"), to.Float("y")
		switch rankdir {
		case "TB":
			if ty <= fy {
				t.Fatalf("edge %v: %v should be below %v", e, ty, fy)
			}
		case "BT":
			if ty >= fy {
				t.Fatalf("edge %v: %v should be above %v", e, ty, fy)
			}
		case "LR":
			if tx <= fx {
				t.Fatalf("edge %v: %v should be right of %v", e, tx, fx)
			}
		case "RL":
			if tx >= fx {
				t.Fatalf("edge %v: %v should be left of %v", e, tx, fx)
			}
		}
	}
}

// TestLayout_SelfLoopsWithClusters documents a known (and deliberately
// unfixed) divergence from dagre-d3-es 7.0.14: when the only edges of a graph
// are self loops *and* the nodes live in clusters, every layering ties on the
// crossing count, and upstream keeps a different horizontal order for the two
// cluster blocks than this port does (the clusters mirror). The layout is still
// sane, which is what this test pins down; see the package comment.
func TestLayout_SelfLoopsWithClusters(t *testing.T) {
	g, opts := refSelfLoopsClusters()(t)
	if err := Layout(g, opts); err != nil {
		t.Fatalf("layout: %v", err)
	}
	for _, v := range []string{"n0", "n1", "n2", "n3", "sg0", "sg1"} {
		label, ok := g.Node(v).(Attributes)
		if !ok {
			t.Fatalf("node %s has no label", v)
		}
		if math.IsNaN(label.Float("x")) || math.IsNaN(label.Float("y")) {
			t.Fatalf("node %s has NaN coordinates", v)
		}
	}
	// The self loops must still be routed with the usual 5 point fan plus the
	// two node intersections.
	for _, name := range []string{"e0", "e1"} {
		label, ok := g.Edge("n0", "n0", name).(Attributes)
		if !ok {
			label, ok = g.Edge("n3", "n3", name).(Attributes)
		}
		if !ok {
			t.Fatalf("self loop %s missing", name)
		}
		if got := len(label.Points("points")); got != 7 {
			t.Fatalf("self loop %s points = %d, want 7", name, got)
		}
	}
}

func TestLayout_ErrorsOnUnsupportedLabels(t *testing.T) {
	g := layoutTestGraph()
	g.SetNode("a", struct{ Foo int }{1})
	if err := Layout(g, Options{}); err == nil {
		t.Fatal("expected an error for an unsupported node label type")
	}
	g2 := layoutTestGraph()
	setNodeSize(g2, "a", 10, 10)
	setNodeSize(g2, "b", 10, 10)
	g2.SetEdge("a", "b", "a string is not a label")
	if err := Layout(g2, Options{}); err == nil {
		t.Fatal("expected an error for an unsupported edge label type")
	}
	if err := Layout(nil, Options{}); err == nil {
		t.Fatal("expected an error for a nil graph")
	}
}

func TestLayout_MapLabels(t *testing.T) {
	// map[string]any labels must work as well and receive the results.
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})
	g.SetGraph(Attributes{})
	setNode := func(v string, w, h float64) {
		g.SetNode(v, map[string]any{"Width": w, "Height": h})
	}
	setNode("a", 40, 20)
	setNode("b", 40, 20)
	g.SetEdge("a", "b", map[string]any{"weight": 1.0, "minlen": 1.0})
	if err := Layout(g, Options{Rankdir: "LR"}); err != nil {
		t.Fatalf("layout: %v", err)
	}
	a := g.Node("a").(map[string]any)
	b := g.Node("b").(map[string]any)
	if a["x"] == nil || b["x"] == nil {
		t.Fatalf("map labels did not receive coordinates: %v %v", a, b)
	}
	if !(b["x"].(float64) > a["x"].(float64)) {
		t.Fatalf("LR layout should place b right of a: %v %v", a["x"], b["x"])
	}
	label := g.Edge("a", "b").(map[string]any)
	points, ok := label["points"].([]map[string]float64)
	if !ok || len(points) != 3 {
		t.Fatalf("edge points = %v", label["points"])
	}
}

func TestLayout_DebugTiming(t *testing.T) {
	g := chainGraph()
	if err := Layout(g, Options{DebugTiming: true}); err != nil {
		t.Fatalf("layout: %v", err)
	}
}

func TestOptions_Defaults(t *testing.T) {
	def := DefaultOptions()
	if def.Rankdir != "tb" || def.Nodesep != 50 || def.Ranksep != 50 || def.Edgesep != 20 || def.Ranker != "network-simplex" {
		t.Fatalf("defaults = %+v", def)
	}
	if fmt.Sprint(Options{}.withDefaults().Edgesep) != "20" {
		t.Fatalf("withDefaults().Edgesep = %v", Options{}.withDefaults().Edgesep)
	}
}

package dagre

import (
	"reflect"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/position/bk.test.js.

func newBKGraph() *graph.Graph {
	g := graph.New()
	g.SetGraph(Attributes{})
	g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{} })
	return g
}

// bkTwoLayer builds the 4-node, 2-layer graph most of the conflict tests use.
func bkTwoLayer(g *graph.Graph) {
	g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0})
	g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0})
	g.SetNode("c", Attributes{"rank": 1.0, "order": 0.0})
	g.SetNode("d", Attributes{"rank": 1.0, "order": 1.0})
	g.SetEdge("a", "d", nil)
	g.SetEdge("b", "c", nil)
}

func TestBK_FindType1Conflicts(t *testing.T) {
	g := newBKGraph()
	bkTwoLayer(g)
	layering := buildLayerMatrix(g)

	t.Run("does not mark edges that have no conflict", func(t *testing.T) {
		g := newBKGraph()
		bkTwoLayer(g)
		g.RemoveEdge("a", "d")
		g.RemoveEdge("b", "c")
		g.SetEdge("a", "c", nil)
		g.SetEdge("b", "d", nil)
		conflicts := findType1Conflicts(g, buildLayerMatrix(g))
		if hasConflict(conflicts, "a", "c") || hasConflict(conflicts, "b", "d") {
			t.Fatal("non crossing edges must not be marked")
		}
	})

	t.Run("does not mark type-0 conflicts (no dummies)", func(t *testing.T) {
		conflicts := findType1Conflicts(g, layering)
		if hasConflict(conflicts, "a", "d") || hasConflict(conflicts, "b", "c") {
			t.Fatal("type-0 conflicts must not be marked")
		}
	})

	for _, v := range []string{"a", "b", "c", "d"} {
		t.Run("does not mark type-0 conflicts ("+v+" is dummy)", func(t *testing.T) {
			g := newBKGraph()
			bkTwoLayer(g)
			nodeLabelOf(g, v).Set("dummy", true)
			conflicts := findType1Conflicts(g, buildLayerMatrix(g))
			if hasConflict(conflicts, "a", "d") || hasConflict(conflicts, "b", "c") {
				t.Fatal("type-0 conflicts must not be marked")
			}
		})
	}

	for _, v := range []string{"a", "b", "c", "d"} {
		t.Run("does mark type-1 conflicts ("+v+" is non-dummy)", func(t *testing.T) {
			g := newBKGraph()
			bkTwoLayer(g)
			for _, w := range []string{"a", "b", "c", "d"} {
				if w != v {
					nodeLabelOf(g, w).Set("dummy", true)
				}
			}
			conflicts := findType1Conflicts(g, buildLayerMatrix(g))
			if v == "a" || v == "d" {
				if !hasConflict(conflicts, "a", "d") || hasConflict(conflicts, "b", "c") {
					t.Fatalf("conflicts = %v", conflicts)
				}
			} else {
				if hasConflict(conflicts, "a", "d") || !hasConflict(conflicts, "b", "c") {
					t.Fatalf("conflicts = %v", conflicts)
				}
			}
		})
	}
}

func TestBK_FindType2Conflicts(t *testing.T) {
	t.Run("favors border segments #1", func(t *testing.T) {
		g := newBKGraph()
		bkTwoLayer(g)
		for _, v := range []string{"a", "d"} {
			nodeLabelOf(g, v).Set("dummy", true)
		}
		for _, v := range []string{"b", "c"} {
			nodeLabelOf(g, v).Set("dummy", "border")
		}
		conflicts := findType2Conflicts(g, buildLayerMatrix(g))
		if !hasConflict(conflicts, "a", "d") || hasConflict(conflicts, "b", "c") {
			t.Fatalf("conflicts = %v", conflicts)
		}
	})
	t.Run("favors border segments #2", func(t *testing.T) {
		g := newBKGraph()
		bkTwoLayer(g)
		for _, v := range []string{"b", "c"} {
			nodeLabelOf(g, v).Set("dummy", true)
		}
		for _, v := range []string{"a", "d"} {
			nodeLabelOf(g, v).Set("dummy", "border")
		}
		conflicts := findType2Conflicts(g, buildLayerMatrix(g))
		if hasConflict(conflicts, "a", "d") || !hasConflict(conflicts, "b", "c") {
			t.Fatalf("conflicts = %v", conflicts)
		}
	})
}

func TestBK_AddAndHasConflict(t *testing.T) {
	set := conflicts{}
	addConflict(set, "b", "a")
	if !hasConflict(set, "a", "b") || !hasConflict(set, "b", "a") {
		t.Fatal("conflicts must be symmetric")
	}
	addConflict(set, "a", "c")
	if !hasConflict(set, "a", "b") || !hasConflict(set, "a", "c") {
		t.Fatal("multiple conflicts with the same node must work")
	}
	proto := conflicts{}
	addConflict(proto, "__proto__", "myAdminKey")
	if !hasConflict(proto, "__proto__", "myAdminKey") {
		t.Fatal("weird node names must work")
	}
}

func TestBK_VerticalAlignment(t *testing.T) {
	cases := []struct {
		name  string
		build func(g *graph.Graph)
		want  map[string]string // node -> align value
		wantR map[string]string // node -> root value
	}{
		{
			name: "aligns with itself if the node has no adjacencies",
			build: func(g *graph.Graph) {
				g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0})
				g.SetNode("b", Attributes{"rank": 1.0, "order": 0.0})
			},
			wantR: map[string]string{"a": "a", "b": "b"},
			want:  map[string]string{"a": "a", "b": "b"},
		},
		{
			name: "aligns with its sole adjacency",
			build: func(g *graph.Graph) {
				g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0})
				g.SetNode("b", Attributes{"rank": 1.0, "order": 0.0})
				g.SetEdge("a", "b", nil)
			},
			wantR: map[string]string{"a": "a", "b": "a"},
			want:  map[string]string{"a": "b", "b": "a"},
		},
		{
			name: "aligns with its left median when possible",
			build: func(g *graph.Graph) {
				g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0})
				g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0})
				g.SetNode("c", Attributes{"rank": 1.0, "order": 0.0})
				g.SetEdge("a", "c", nil)
				g.SetEdge("b", "c", nil)
			},
			wantR: map[string]string{"a": "a", "b": "b", "c": "a"},
			want:  map[string]string{"a": "c", "b": "b", "c": "a"},
		},
		{
			name: "aligns correctly regardless of insertion order",
			build: func(g *graph.Graph) {
				g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0})
				g.SetNode("c", Attributes{"rank": 1.0, "order": 0.0})
				g.SetNode("z", Attributes{"rank": 0.0, "order": 0.0})
				g.SetEdge("z", "c", nil)
				g.SetEdge("b", "c", nil)
			},
			wantR: map[string]string{"z": "z", "b": "b", "c": "z"},
			want:  map[string]string{"z": "c", "b": "b", "c": "z"},
		},
		{
			name: "aligns with the single median for an odd number of adjacencies",
			build: func(g *graph.Graph) {
				g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0})
				g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0})
				g.SetNode("c", Attributes{"rank": 0.0, "order": 2.0})
				g.SetNode("d", Attributes{"rank": 1.0, "order": 0.0})
				g.SetEdge("a", "d", nil)
				g.SetEdge("b", "d", nil)
				g.SetEdge("c", "d", nil)
			},
			wantR: map[string]string{"a": "a", "b": "b", "c": "c", "d": "b"},
			want:  map[string]string{"a": "a", "b": "d", "c": "c", "d": "b"},
		},
		{
			name: "aligns blocks across multiple layers",
			build: func(g *graph.Graph) {
				g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0})
				g.SetNode("b", Attributes{"rank": 1.0, "order": 0.0})
				g.SetNode("c", Attributes{"rank": 1.0, "order": 1.0})
				g.SetNode("d", Attributes{"rank": 2.0, "order": 0.0})
				g.SetPath([]string{"a", "b", "d"})
				g.SetPath([]string{"a", "c", "d"})
			},
			wantR: map[string]string{"a": "a", "b": "a", "c": "c", "d": "a"},
			want:  map[string]string{"a": "b", "b": "d", "c": "c", "d": "a"},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			g := newBKGraph()
			tc.build(g)
			root, align := verticalAlignment(g, buildLayerMatrix(g), conflicts{}, g.Predecessors)
			if !reflect.DeepEqual(root, tc.wantR) {
				t.Fatalf("root = %v, want %v", root, tc.wantR)
			}
			if !reflect.DeepEqual(align, tc.want) {
				t.Fatalf("align = %v, want %v", align, tc.want)
			}
		})
	}

	t.Run("aligns with its right median when left is unavailable", func(t *testing.T) {
		g := newBKGraph()
		g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0})
		g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0})
		g.SetNode("c", Attributes{"rank": 1.0, "order": 0.0})
		g.SetEdge("a", "c", nil)
		g.SetEdge("b", "c", nil)
		set := conflicts{}
		addConflict(set, "a", "c")
		root, align := verticalAlignment(g, buildLayerMatrix(g), set, g.Predecessors)
		if want := map[string]string{"a": "a", "b": "b", "c": "b"}; !reflect.DeepEqual(root, want) {
			t.Fatalf("root = %v, want %v", root, want)
		}
		if want := map[string]string{"a": "a", "b": "c", "c": "b"}; !reflect.DeepEqual(align, want) {
			t.Fatalf("align = %v, want %v", align, want)
		}
	})
}

func TestBK_HorizontalCompaction(t *testing.T) {
	t.Run("places the center of a single node graph at origin", func(t *testing.T) {
		g := newBKGraph()
		g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0})
		xs := horizontalCompaction(g, buildLayerMatrix(g),
			map[string]string{"a": "a"}, map[string]string{"a": "a"}, false)
		if xs["a"] != 0 {
			t.Fatalf("xs.a = %v, want 0", xs["a"])
		}
	})

	t.Run("separates adjacent nodes by node separation", func(t *testing.T) {
		g := newBKGraph()
		g.Graph().(Attributes).Set("nodesep", 100.0)
		g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0, "width": 100.0})
		g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0, "width": 200.0})
		xs := horizontalCompaction(g, buildLayerMatrix(g),
			map[string]string{"a": "a", "b": "b"}, map[string]string{"a": "a", "b": "b"}, false)
		if xs["a"] != 0 {
			t.Fatalf("xs.a = %v, want 0", xs["a"])
		}
		if want := 100.0/2 + 100 + 200.0/2; xs["b"] != want {
			t.Fatalf("xs.b = %v, want %v", xs["b"], want)
		}
	})

	t.Run("cascades class shift", func(t *testing.T) {
		g := newBKGraph()
		g.Graph().(Attributes).Set("nodesep", 75.0)
		g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0, "width": 50.0})
		g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0, "width": 50.0})
		g.SetNode("c", Attributes{"rank": 1.0, "order": 0.0, "width": 50.0})
		g.SetNode("d", Attributes{"rank": 1.0, "order": 1.0, "width": 50.0})
		g.SetNode("e", Attributes{"rank": 1.0, "order": 2.0, "width": 50.0})
		g.SetNode("f", Attributes{"rank": 2.0, "order": 0.0, "width": 50.0})
		g.SetNode("g", Attributes{"rank": 2.0, "order": 1.0, "width": 50.0})
		root := map[string]string{"a": "a", "b": "b", "c": "c", "d": "d", "e": "b", "f": "f", "g": "d"}
		align := map[string]string{"a": "a", "b": "e", "c": "c", "d": "g", "e": "b", "f": "f", "g": "d"}
		xs := horizontalCompaction(g, buildLayerMatrix(g), root, align, false)
		if xs["a"] != xs["b"]-50.0/2-75-50.0/2 {
			t.Fatalf("xs.a = %v (b %v)", xs["a"], xs["b"])
		}
		if xs["b"] != xs["e"] || xs["c"] != xs["f"] {
			t.Fatalf("aligned blocks must share an x: %v", xs)
		}
		if xs["d"] != xs["c"]+50.0/2+75+50.0/2 {
			t.Fatalf("xs.d = %v", xs["d"])
		}
		if xs["e"] != xs["d"]+50.0/2+75+50.0/2 {
			t.Fatalf("xs.e = %v", xs["e"])
		}
		if xs["g"] != xs["f"]+50.0/2+75+50.0/2 {
			t.Fatalf("xs.g = %v", xs["g"])
		}
	})

	for _, tc := range []struct {
		labelpos string
		// wantB and wantC are expressed as functions of the previous x.
		wantB func(a float64) float64
		wantC func(b float64) float64
	}{
		{labelpos: "l", wantB: func(a float64) float64 { return a + 100.0/2 + 50 + 200 }, wantC: func(b float64) float64 { return b + 0 + 50 + 300.0/2 }},
		{labelpos: "c", wantB: func(a float64) float64 { return a + 100.0/2 + 50 + 200.0/2 }, wantC: func(b float64) float64 { return b + 200.0/2 + 50 + 300.0/2 }},
		{labelpos: "r", wantB: func(a float64) float64 { return a + 100.0/2 + 50 }, wantC: func(b float64) float64 { return b + 200 + 50 + 300.0/2 }},
	} {
		tc := tc
		t.Run("handles labelpos = "+tc.labelpos, func(t *testing.T) {
			g := newBKGraph()
			g.Graph().(Attributes).Set("edgesep", 50.0)
			g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0, "width": 100.0, "dummy": "edge"})
			g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0, "width": 200.0, "dummy": "edge-label", "labelpos": tc.labelpos})
			g.SetNode("c", Attributes{"rank": 0.0, "order": 2.0, "width": 300.0, "dummy": "edge"})
			root := map[string]string{"a": "a", "b": "b", "c": "c"}
			xs := horizontalCompaction(g, buildLayerMatrix(g), root, root, false)
			if xs["a"] != 0 {
				t.Fatalf("xs.a = %v, want 0", xs["a"])
			}
			if want := tc.wantB(xs["a"]); xs["b"] != want {
				t.Fatalf("xs.b = %v, want %v", xs["b"], want)
			}
			if want := tc.wantC(xs["b"]); xs["c"] != want {
				t.Fatalf("xs.c = %v, want %v", xs["c"], want)
			}
		})
	}
}

func TestBK_AlignCoordinates(t *testing.T) {
	xss := map[string]map[string]float64{
		"ul": {"a": 50, "b": 1000},
		"ur": {"a": 100, "b": 900},
		"dl": {"a": 150, "b": 800},
		"dr": {"a": 200, "b": 700},
	}
	alignCoordinates(xss, "ul")
	want := map[string]map[string]float64{
		"ul": {"a": 50, "b": 1000},
		"ur": {"a": 200, "b": 1000},
		"dl": {"a": 50, "b": 700},
		"dr": {"a": 500, "b": 1000},
	}
	for name, w := range want {
		if !reflect.DeepEqual(xss[name], w) {
			t.Fatalf("%s = %v, want %v", name, xss[name], w)
		}
	}
}

func TestBK_FindSmallestWidthAlignment(t *testing.T) {
	t.Run("finds the alignment with the smallest width", func(t *testing.T) {
		g := newBKGraph()
		g.SetNode("a", Attributes{"width": 50.0})
		g.SetNode("b", Attributes{"width": 50.0})
		xss := map[string]map[string]float64{
			"ul": {"a": 0, "b": 1000},
			"ur": {"a": -5, "b": 1000},
			"dl": {"a": 5, "b": 2000},
			"dr": {"a": 0, "b": 200},
		}
		if got := findSmallestWidthAlignment(g, xss); got != "dr" {
			t.Fatalf("smallest alignment = %q, want dr", got)
		}
	})
	t.Run("takes node width into account", func(t *testing.T) {
		g := newBKGraph()
		g.SetNode("a", Attributes{"width": 50.0})
		g.SetNode("b", Attributes{"width": 50.0})
		g.SetNode("c", Attributes{"width": 200.0})
		xss := map[string]map[string]float64{
			"ul": {"a": 0, "b": 100, "c": 75},
			"ur": {"a": 0, "b": 100, "c": 80},
			"dl": {"a": 0, "b": 100, "c": 85},
			"dr": {"a": 0, "b": 100, "c": 90},
		}
		if got := findSmallestWidthAlignment(g, xss); got != "ul" {
			t.Fatalf("smallest alignment = %q, want ul", got)
		}
	})
}

func TestBK_Balance(t *testing.T) {
	xss := map[string]map[string]float64{
		"ul": {"a": 0},
		"ur": {"a": 100},
		"dl": {"a": 100},
		"dr": {"a": 200},
	}
	if got := balance(xss, ""); got["a"] != 100 {
		t.Fatalf("balance single node = %v, want 100", got)
	}
	xss = map[string]map[string]float64{
		"ul": {"a": 0},
		"ur": {"a": 75},
		"dl": {"a": 125},
		"dr": {"a": 200},
	}
	if got := balance(xss, ""); got["a"] != 100 {
		t.Fatalf("balance average = %v, want 100", got)
	}
	xss = map[string]map[string]float64{
		"ul": {"a": 0, "b": 50},
		"ur": {"a": 75, "b": 0},
		"dl": {"a": 125, "b": 60},
		"dr": {"a": 200, "b": 75},
	}
	got := balance(xss, "")
	if got["a"] != 100 || got["b"] != 55 {
		t.Fatalf("balance multiple = %v", got)
	}
	if got := balance(xss, "UL"); got["a"] != 0 || got["b"] != 50 {
		t.Fatalf("balance with align = %v", got)
	}
}

func TestBK_PositionX(t *testing.T) {
	t.Run("positions a single node at origin", func(t *testing.T) {
		g := newBKGraph()
		g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0, "width": 100.0})
		pos := positionX(g)
		if len(pos) != 1 || pos["a"] != 0 {
			t.Fatalf("pos = %v, want {a: 0}", pos)
		}
	})
	t.Run("positions a single node block at origin", func(t *testing.T) {
		g := newBKGraph()
		g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0, "width": 100.0})
		g.SetNode("b", Attributes{"rank": 1.0, "order": 0.0, "width": 100.0})
		g.SetEdge("a", "b", nil)
		pos := positionX(g)
		if pos["a"] != 0 || pos["b"] != 0 {
			t.Fatalf("pos = %v, want {a:0, b:0}", pos)
		}
	})
	t.Run("centers a node that is a predecessor of two same sized nodes", func(t *testing.T) {
		g := newBKGraph()
		g.Graph().(Attributes).Set("nodesep", 10.0)
		g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0, "width": 20.0})
		g.SetNode("b", Attributes{"rank": 1.0, "order": 0.0, "width": 50.0})
		g.SetNode("c", Attributes{"rank": 1.0, "order": 1.0, "width": 50.0})
		g.SetEdge("a", "b", nil)
		g.SetEdge("a", "c", nil)
		pos := positionX(g)
		if pos["b"] != pos["a"]-(25+5) || pos["c"] != pos["a"]+(25+5) {
			t.Fatalf("pos = %v", pos)
		}
	})
	t.Run("shifts blocks on both sides of an aligned block", func(t *testing.T) {
		g := newBKGraph()
		g.Graph().(Attributes).Set("nodesep", 10.0)
		g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0, "width": 50.0})
		g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0, "width": 60.0})
		g.SetNode("c", Attributes{"rank": 1.0, "order": 0.0, "width": 70.0})
		g.SetNode("d", Attributes{"rank": 1.0, "order": 1.0, "width": 80.0})
		g.SetEdge("b", "c", nil)
		pos := positionX(g)
		if pos["a"] != pos["b"]-60.0/2-10-50.0/2 {
			t.Fatalf("pos.a = %v (b %v)", pos["a"], pos["b"])
		}
		if pos["b"] != pos["c"] {
			t.Fatalf("b and c should align: %v", pos)
		}
		if pos["d"] != pos["c"]+70.0/2+10+80.0/2 {
			t.Fatalf("pos.d = %v", pos["d"])
		}
	})
	t.Run("aligns inner segments", func(t *testing.T) {
		g := newBKGraph()
		// Upstream only sets nodesep here; with edgesep unset the JS numbers
		// become NaN and the assertion degenerates. Setting both keeps the
		// original intent (the expected formulas only need edgesep == nodesep).
		g.Graph().(Attributes).Set("nodesep", 10.0)
		g.Graph().(Attributes).Set("edgesep", 10.0)
		g.SetNode("a", Attributes{"rank": 0.0, "order": 0.0, "width": 50.0, "dummy": true})
		g.SetNode("b", Attributes{"rank": 0.0, "order": 1.0, "width": 60.0})
		g.SetNode("c", Attributes{"rank": 1.0, "order": 0.0, "width": 70.0})
		g.SetNode("d", Attributes{"rank": 1.0, "order": 1.0, "width": 80.0, "dummy": true})
		g.SetEdge("b", "c", nil)
		g.SetEdge("a", "d", nil)
		pos := positionX(g)
		if pos["a"] != pos["d"] {
			t.Fatalf("a and d should align: %v", pos)
		}
		if pos["b"] != pos["a"]+50.0/2+10+60.0/2 {
			t.Fatalf("pos.b = %v", pos["b"])
		}
		if pos["c"] != pos["d"]-70.0/2-10-80.0/2 {
			t.Fatalf("pos.c = %v", pos["c"])
		}
	})
}

func TestBK_Sep(t *testing.T) {
	g := newBKGraph()
	g.SetNode("v", Attributes{"width": 100.0, "dummy": "edge", "labelpos": "l"})
	g.SetNode("w", Attributes{"width": 50.0})
	sepFn := sep(50, 20, false)
	// v is a dummy: edgesep/2 = 10; labelpos l adds width/2 = 50 on v; w is a
	// real node: nodesep/2 = 25.
	want := 100.0/2 + 50 + 10 + 25 + 50.0/2
	if got := sepFn(g, "v", "w"); got != want {
		t.Fatalf("sep = %v, want %v", got, want)
	}
	if got := width(g, "v"); got != 100 {
		t.Fatalf("width = %v", got)
	}
}

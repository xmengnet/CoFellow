package dagre

import (
	"reflect"
	"sort"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/greedy-fas.test.js and src/graphlib/alg/find-cycles.js.

func fasTestGraph() *graph.Graph {
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true})
	g.SetDefaultEdgeLabel(func(string, string, string) any { return 1.0 })
	return g
}

// checkFAS removes the feedback arcs and asserts that the graph became acyclic.
func checkFAS(t *testing.T, g *graph.Graph, fas []graph.EdgeRef) {
	t.Helper()
	n := g.NodeCount()
	m := g.EdgeCount()
	for _, e := range fas {
		g.RemoveEdge(e.V, e.W, e.Name)
	}
	if cycles := graph.FindCycles(g); len(cycles) != 0 {
		t.Fatalf("cycles remain after removing the FAS: %v", cycles)
	}
	if len(fas) > m/2-n/6 {
		t.Fatalf("FAS too large: %d > %d/2 - %d/6", len(fas), m, n)
	}
}

func TestGreedyFAS_EmptyAndAcyclic(t *testing.T) {
	if got := greedyFAS(fasTestGraph(), nil); len(got) != 0 {
		t.Fatalf("empty graph FAS = %v", got)
	}
	single := fasTestGraph()
	single.SetNode("a")
	if got := greedyFAS(single, nil); len(got) != 0 {
		t.Fatalf("single node FAS = %v", got)
	}
	acyclic := fasTestGraph()
	acyclic.SetEdge("a", "b", nil)
	acyclic.SetEdge("b", "c", nil)
	acyclic.SetEdge("b", "d", nil)
	acyclic.SetEdge("a", "e", nil)
	if got := greedyFAS(acyclic, nil); len(got) != 0 {
		t.Fatalf("acyclic FAS = %v", got)
	}
}

func TestGreedyFAS_SimpleCycle(t *testing.T) {
	g := fasTestGraph()
	g.SetEdge("a", "b", nil)
	g.SetEdge("b", "a", nil)
	fas := greedyFAS(g, nil)
	if len(fas) != 1 {
		t.Fatalf("FAS = %v, want one edge", fas)
	}
	checkFAS(t, g, fas)
}

func TestGreedyFAS_LargerCycles(t *testing.T) {
	t.Run("4-node cycle", func(t *testing.T) {
		g := fasTestGraph()
		g.SetEdge("n1", "n2", nil)
		g.SetPath([]string{"n2", "n3", "n4", "n5", "n2"})
		g.SetEdge("n3", "n5", nil)
		g.SetEdge("n4", "n2", nil)
		g.SetEdge("n4", "n6", nil)
		checkFAS(t, g, greedyFAS(g, nil))
	})
	t.Run("two 4-node cycles", func(t *testing.T) {
		g := fasTestGraph()
		g.SetEdge("n1", "n2", nil)
		g.SetPath([]string{"n2", "n3", "n4", "n5", "n2"})
		g.SetEdge("n3", "n5", nil)
		g.SetEdge("n4", "n2", nil)
		g.SetEdge("n4", "n6", nil)
		g.SetPath([]string{"n6", "n7", "n8", "n9", "n6"})
		g.SetEdge("n7", "n9", nil)
		g.SetEdge("n8", "n6", nil)
		g.SetEdge("n8", "n10", nil)
		// Upstream only asserts that removing the FAS leaves an acyclic graph and
		// that the set stays below floor(m/2) - floor(n/6); it does not pin the
		// exact edges. (For the record, dagre-d3-es 7.0.14 returns n3->n4,
		// n6->n7, n2->n3 for this input and the port returns the same three,
		// but the assertion below deliberately sticks to the upstream checks.)
		checkFAS(t, g, greedyFAS(g, nil))
	})
}

func TestGreedyFAS_UsesWeights(t *testing.T) {
	g1 := fasTestGraph()
	g1.SetEdge("n1", "n2", 2.0)
	g1.SetEdge("n2", "n1", 1.0)
	fas := greedyFAS(g1, func(e graph.EdgeRef) float64 { return g1.Edge(e.V, e.W, e.Name).(float64) })
	if want := []graph.EdgeRef{{V: "n2", W: "n1"}}; !reflect.DeepEqual(fas, want) {
		t.Fatalf("FAS = %v, want %v", fas, want)
	}

	g2 := fasTestGraph()
	g2.SetEdge("n1", "n2", 1.0)
	g2.SetEdge("n2", "n1", 2.0)
	fas = greedyFAS(g2, func(e graph.EdgeRef) float64 { return g2.Edge(e.V, e.W, e.Name).(float64) })
	if want := []graph.EdgeRef{{V: "n1", W: "n2"}}; !reflect.DeepEqual(fas, want) {
		t.Fatalf("FAS = %v, want %v", fas, want)
	}
}

func TestGreedyFAS_Multigraph(t *testing.T) {
	g := fasTestGraph()
	g.SetEdge("a", "b", 5.0, "foo")
	g.SetEdge("b", "a", 2.0, "bar")
	g.SetEdge("b", "a", 2.0, "baz")
	fas := greedyFAS(g, func(e graph.EdgeRef) float64 { return g.Edge(e.V, e.W, e.Name).(float64) })
	sort.Slice(fas, func(i, j int) bool { return fas[i].Name < fas[j].Name })
	want := []graph.EdgeRef{{V: "b", W: "a", Name: "bar"}, {V: "b", W: "a", Name: "baz"}}
	if !reflect.DeepEqual(fas, want) {
		t.Fatalf("FAS = %v, want %v", fas, want)
	}
}

// Ported from src/dagre/acyclic.test.js.

func acyclicTestGraph() *graph.Graph {
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true})
	g.SetDefaultEdgeLabel(func(string, string, string) any {
		return Attributes{"minlen": 1.0, "weight": 1.0}
	})
	return g
}

func TestAcyclic_Run(t *testing.T) {
	for _, acyclicer := range []string{"greedy", "dfs", "unknown-should-still-work"} {
		acyclicer := acyclicer
		t.Run(acyclicer+"/does not change an already acyclic graph", func(t *testing.T) {
			g := acyclicTestGraph()
			g.SetGraph(Attributes{"acyclicer": acyclicer})
			g.SetPath([]string{"a", "b", "d"})
			g.SetPath([]string{"a", "c", "d"})
			acyclicRun(g)
			want := []graph.EdgeRef{{V: "a", W: "b"}, {V: "a", W: "c"}, {V: "b", W: "d"}, {V: "c", W: "d"}}
			got := g.Edges()
			sort.Slice(got, func(i, j int) bool {
				if got[i].V != got[j].V {
					return got[i].V < got[j].V
				}
				return got[i].W < got[j].W
			})
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("edges = %v, want %v", got, want)
			}
		})
		t.Run(acyclicer+"/breaks cycles in the input graph", func(t *testing.T) {
			g := acyclicTestGraph()
			g.SetGraph(Attributes{"acyclicer": acyclicer})
			g.SetPath([]string{"a", "b", "c", "d", "a"})
			acyclicRun(g)
			if cycles := graph.FindCycles(g); len(cycles) != 0 {
				t.Fatalf("cycles = %v", cycles)
			}
		})
		t.Run(acyclicer+"/creates a multi-edge where necessary", func(t *testing.T) {
			g := acyclicTestGraph()
			g.SetGraph(Attributes{"acyclicer": acyclicer})
			g.SetPath([]string{"a", "b", "a"})
			acyclicRun(g)
			if cycles := graph.FindCycles(g); len(cycles) != 0 {
				t.Fatalf("cycles = %v", cycles)
			}
			if g.HasEdge("a", "b") {
				if got := len(g.OutEdges("a", "b")); got != 2 {
					t.Fatalf("outEdges(a, b) = %d, want 2", got)
				}
			} else if got := len(g.OutEdges("b", "a")); got != 2 {
				t.Fatalf("outEdges(b, a) = %d, want 2", got)
			}
			if got := g.EdgeCount(); got != 2 {
				t.Fatalf("edgeCount = %d, want 2", got)
			}
		})
	}
}

func TestAcyclic_Undo(t *testing.T) {
	t.Run("does not change edges where the original graph was acyclic", func(t *testing.T) {
		g := acyclicTestGraph()
		g.SetEdge("a", "b", Attributes{"minlen": 2.0, "weight": 3.0})
		acyclicRun(g)
		acyclicUndo(g)
		label := edgeLabel(g, "a", "b", "")
		if label.Float("minlen") != 2 || label.Float("weight") != 3 {
			t.Fatalf("label = %v", label)
		}
		if g.EdgeCount() != 1 {
			t.Fatalf("edgeCount = %d", g.EdgeCount())
		}
	})
	t.Run("can restore previously reversed edges", func(t *testing.T) {
		g := acyclicTestGraph()
		g.SetEdge("a", "b", Attributes{"minlen": 2.0, "weight": 3.0})
		g.SetEdge("b", "a", Attributes{"minlen": 3.0, "weight": 4.0})
		acyclicRun(g)
		acyclicUndo(g)
		if got := edgeLabel(g, "a", "b", "").Float("minlen"); got != 2 {
			t.Fatalf("minlen(a->b) = %v", got)
		}
		if got := edgeLabel(g, "b", "a", "").Float("minlen"); got != 3 {
			t.Fatalf("minlen(b->a) = %v", got)
		}
		if g.EdgeCount() != 2 {
			t.Fatalf("edgeCount = %d", g.EdgeCount())
		}
	})
}

func TestAcyclic_GreedyPrefersLowWeightEdges(t *testing.T) {
	g := acyclicTestGraph()
	g.SetGraph(Attributes{"acyclicer": "greedy"})
	g.SetDefaultEdgeLabel(func(string, string, string) any {
		return Attributes{"minlen": 1.0, "weight": 2.0}
	})
	g.SetPath([]string{"a", "b", "c", "d", "a"})
	g.SetEdge("c", "d", Attributes{"weight": 1.0})
	acyclicRun(g)
	if cycles := graph.FindCycles(g); len(cycles) != 0 {
		t.Fatalf("cycles = %v", cycles)
	}
	if g.HasEdge("c", "d") {
		t.Fatal("the low weight edge c->d should be reversed")
	}
}

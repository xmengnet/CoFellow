package graph

import (
	"reflect"
	"testing"
)

// Ported from src/graphlib/graph.test.js and the dagre usage patterns.

func TestGraph_SetNode_StoresLabel(t *testing.T) {
	g := New()
	g.SetNode("a", "label-a")
	if got := g.Node("a"); got != "label-a" {
		t.Fatalf("Node(a) = %v, want label-a", got)
	}
	if !g.HasNode("a") || g.NodeCount() != 1 {
		t.Fatalf("HasNode/NodeCount wrong: %v %d", g.HasNode("a"), g.NodeCount())
	}
	g.SetNode("a", "updated")
	if got := g.Node("a"); got != "updated" {
		t.Fatalf("Node(a) = %v, want updated", got)
	}
	if g.NodeCount() != 1 {
		t.Fatalf("NodeCount = %d, want 1", g.NodeCount())
	}
}

func TestGraph_SetNode_DefaultLabel(t *testing.T) {
	g := New().SetDefaultNodeLabelValue(map[string]any{"width": 10.0})
	g.SetNode("a")
	if !reflect.DeepEqual(g.Node("a"), map[string]any{"width": 10.0}) {
		t.Fatalf("default label not applied: %v", g.Node("a"))
	}
	g2 := New().SetDefaultNodeLabel(func(v string) any { return "node-" + v })
	g2.SetNode("x")
	if g2.Node("x") != "node-x" {
		t.Fatalf("default label fn not applied: %v", g2.Node("x"))
	}
}

func TestGraph_RemoveNode_RemovesIncidentEdges(t *testing.T) {
	g := New()
	g.SetEdge("a", "b", nil)
	g.SetEdge("b", "c", nil)
	g.RemoveNode("b")
	if g.HasNode("b") {
		t.Fatal("b should be gone")
	}
	if g.EdgeCount() != 0 {
		t.Fatalf("EdgeCount = %d, want 0", g.EdgeCount())
	}
	if got := g.Successors("a"); len(got) != 0 {
		t.Fatalf("Successors(a) = %v, want empty", got)
	}
}

func TestGraph_SetEdge_UpdatesAndCounts(t *testing.T) {
	g := New()
	g.SetEdge("a", "b", "first")
	if got := g.Edge("a", "b"); got != "first" {
		t.Fatalf("Edge = %v", got)
	}
	g.SetEdge("a", "b", "second")
	if got := g.Edge("a", "b"); got != "second" {
		t.Fatalf("Edge = %v, want second", got)
	}
	if g.EdgeCount() != 1 {
		t.Fatalf("EdgeCount = %d, want 1", g.EdgeCount())
	}
	// setEdge creates the endpoints, like graphlib.
	if !g.HasNode("a") || !g.HasNode("b") {
		t.Fatal("setEdge should create nodes")
	}
	if g.EdgeCount() != 1 || g.NodeCount() != 2 {
		t.Fatalf("counts = %d edges / %d nodes", g.EdgeCount(), g.NodeCount())
	}
}

func TestGraph_SetEdge_NamedEdgesRequireMultigraph(t *testing.T) {
	g := New()
	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic when naming an edge of a non-multigraph")
		}
	}()
	g.SetEdge("a", "b", nil, "name")
}

func TestGraph_Multigraph_ParallelEdges(t *testing.T) {
	g := NewWithOptions(Options{Directed: true, Multigraph: true})
	g.SetEdge("a", "b", 1.0, "one")
	g.SetEdge("a", "b", 2.0, "two")
	if g.EdgeCount() != 2 {
		t.Fatalf("EdgeCount = %d, want 2", g.EdgeCount())
	}
	if g.Edge("a", "b", "one") != 1.0 || g.Edge("a", "b", "two") != 2.0 {
		t.Fatal("named labels wrong")
	}
	if got := g.Edge("a", "b"); got != nil {
		t.Fatalf("unnamed edge should not exist, got %v", got)
	}
	if got := len(g.OutEdges("a")); got != 2 {
		t.Fatalf("OutEdges(a) len = %d, want 2", got)
	}
	g.RemoveEdge("a", "b", "one")
	if g.EdgeCount() != 1 || g.HasEdge("a", "b", "one") {
		t.Fatal("removeEdge(name) failed")
	}
}

func TestGraph_InOutAndNodeEdges(t *testing.T) {
	g := New()
	g.SetEdge("a", "b", nil)
	g.SetEdge("c", "b", nil)
	g.SetEdge("b", "d", nil)

	if got := g.Predecessors("b"); !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Fatalf("Predecessors(b) = %v", got)
	}
	if got := g.Successors("b"); !reflect.DeepEqual(got, []string{"d"}) {
		t.Fatalf("Successors(b) = %v", got)
	}
	if got := len(g.InEdges("b")); got != 2 {
		t.Fatalf("InEdges(b) = %d", got)
	}
	if got := len(g.InEdges("b", "a")); got != 1 {
		t.Fatalf("InEdges(b, a) = %d", got)
	}
	if got := len(g.NodeEdges("b")); got != 3 {
		t.Fatalf("NodeEdges(b) = %d, want 3", got)
	}
	if got := g.Sources(); !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Fatalf("Sources = %v", got)
	}
	if got := g.Sinks(); !reflect.DeepEqual(got, []string{"d"}) {
		t.Fatalf("Sinks = %v", got)
	}
	if g.InEdges("missing") != nil {
		t.Fatal("InEdges of a missing node should be nil")
	}
}

func TestGraph_Compound_ParentChildren(t *testing.T) {
	g := NewCompound()
	g.SetNode("a", 1)
	g.SetNode("b", 2)
	g.SetParent("a", "sg")
	g.SetParent("b", "sg")
	if got := g.Parent("a"); got != "sg" {
		t.Fatalf("Parent(a) = %q", got)
	}
	if !g.HasNode("sg") {
		t.Fatal("setParent must create the parent node")
	}
	if got := g.Children("sg"); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("Children(sg) = %v", got)
	}
	if got := g.Children("sg"); len(got) != 2 {
		t.Fatalf("Children(sg) = %v", got)
	}
	if got := g.Parent("sg"); got != "" {
		t.Fatalf("Parent(sg) = %q, want root", got)
	}
	if got := g.Children(); !reflect.DeepEqual(got, []string{"sg"}) {
		t.Fatalf("Children() = %v", got)
	}
	g.SetParent("a")
	if got := g.Children("sg"); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("after reparent Children(sg) = %v", got)
	}
}

func TestGraph_Compound_RejectsCycles(t *testing.T) {
	g := NewCompound()
	g.SetParent("a", "b")
	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic on a parent cycle")
		}
	}()
	g.SetParent("b", "a")
}

func TestGraph_FilterNodes_KeepsEdgesOnlyBetweenKeptNodes(t *testing.T) {
	g := NewCompound()
	g.SetEdge("a", "b", nil)
	g.SetEdge("b", "c", nil)
	g.SetParent("a", "sg1")
	g.SetParent("b", "sg1")
	filtered := g.FilterNodes(func(v string) bool { return v != "c" })
	if filtered.HasNode("c") {
		t.Fatal("c should be filtered out")
	}
	if filtered.EdgeCount() != 1 || !filtered.HasEdge("a", "b") {
		t.Fatalf("filtered edges = %v", filtered.Edges())
	}
	if got := filtered.Parent("a"); got != "sg1" {
		t.Fatalf("Parent(a) = %q", got)
	}
	if got := filtered.Parent("sg1"); got != "" {
		t.Fatalf("sg1 parent = %q, want root", got)
	}
}

func TestGraph_EdgeRefsAndPaths(t *testing.T) {
	g := New()
	g.SetPath([]string{"a", "b", "c"}, 7)
	if got := g.Edges(); len(got) != 2 {
		t.Fatalf("Edges = %v", got)
	} else {
		want := []EdgeRef{{V: "a", W: "b"}, {V: "b", W: "c"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Edges = %v, want %v", got, want)
		}
	}
	if got := g.EdgeObj(EdgeRef{V: "b", W: "c"}); got != 7 {
		t.Fatalf("EdgeObj = %v, want 7", got)
	}
	g.RemoveEdgeObj(EdgeRef{V: "b", W: "c"})
	if g.EdgeCount() != 1 {
		t.Fatalf("EdgeCount = %d", g.EdgeCount())
	}
}

func TestGraph_Undirected_UsesSortedEndpoint(t *testing.T) {
	g := NewWithOptions(Options{Directed: false})
	g.SetEdge("b", "a", "label")
	if got := g.Edge("a", "b"); got != "label" {
		t.Fatalf("Edge(a,b) = %v", got)
	}
	if !g.HasEdge("b", "a") {
		t.Fatal("HasEdge(b,a) should be true")
	}
}

func TestGraph_NodesFollowJavaScriptOrder(t *testing.T) {
	g := New()
	g.SetNode("b")
	g.SetNode("a")
	g.SetNode("10")
	g.SetNode("2")
	// JavaScript orders array-index keys numerically first, then insertion order.
	want := []string{"2", "10", "b", "a"}
	if got := g.Nodes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Nodes = %v, want %v", got, want)
	}
}

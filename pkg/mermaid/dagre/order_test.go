package dagre

import (
	"fmt"
	"reflect"
	"sort"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/order/*.test.js.

func newOrderGraph() *graph.Graph {
	g := graph.NewWithOptions(graph.Options{Directed: true, Compound: true})
	g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{"weight": 1.0} })
	return g
}

func TestOrder_InitOrder(t *testing.T) {
	t.Run("assigns non-overlapping orders for each rank in a tree", func(t *testing.T) {
		g := newOrderGraph()
		for v, rank := range map[string]float64{"a": 0, "b": 1, "c": 2, "d": 2, "e": 1} {
			g.SetNode(v, Attributes{"rank": rank})
		}
		g.SetPath([]string{"a", "b", "c"})
		g.SetEdge("b", "d", nil)
		g.SetEdge("a", "e", nil)
		layering := initOrder(g)
		if !reflect.DeepEqual(layering[0], []string{"a"}) {
			t.Fatalf("layer 0 = %v", layering[0])
		}
		assertSameSet(t, "layer 1", layering[1], []string{"b", "e"})
		assertSameSet(t, "layer 2", layering[2], []string{"c", "d"})
	})
	t.Run("assigns non-overlapping orders for each rank in a DAG", func(t *testing.T) {
		g := newOrderGraph()
		for v, rank := range map[string]float64{"a": 0, "b": 1, "c": 1, "d": 2} {
			g.SetNode(v, Attributes{"rank": rank})
		}
		g.SetPath([]string{"a", "b", "d"})
		g.SetPath([]string{"a", "c", "d"})
		layering := initOrder(g)
		assertSameSet(t, "layer 1", layering[1], []string{"b", "c"})
		assertSameSet(t, "layer 2", layering[2], []string{"d"})
	})
	t.Run("does not assign an order to subgraph nodes", func(t *testing.T) {
		g := newOrderGraph()
		g.SetNode("a", Attributes{"rank": 0.0})
		g.SetNode("sg1", Attributes{})
		g.SetParent("a", "sg1")
		if got := initOrder(g); !reflect.DeepEqual(got, [][]string{{"a"}}) {
			t.Fatalf("layering = %v", got)
		}
	})
}

func TestOrder_Barycenter(t *testing.T) {
	newGraph := func() *graph.Graph {
		g := graph.New()
		g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
		g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{"weight": 1.0} })
		return g
	}
	t.Run("assigns an undefined barycenter for a node with no predecessors", func(t *testing.T) {
		g := newGraph()
		g.SetNode("x", Attributes{})
		got := barycenter(g, []string{"x"})
		if len(got) != 1 || got[0].v != "x" || got[0].hasBarycenter {
			t.Fatalf("barycenter = %+v", got)
		}
	})
	t.Run("assigns the position of the sole predecessor", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{"order": 2.0})
		g.SetEdge("a", "x", nil)
		got := barycenter(g, []string{"x"})
		if len(got) != 1 || got[0].barycenter != 2 || got[0].weight != 1 {
			t.Fatalf("barycenter = %+v", got[0])
		}
	})
	t.Run("assigns the average of multiple predecessors", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{"order": 2.0})
		g.SetNode("b", Attributes{"order": 4.0})
		g.SetEdge("a", "x", nil)
		g.SetEdge("b", "x", nil)
		got := barycenter(g, []string{"x"})
		if got[0].barycenter != 3 || got[0].weight != 2 {
			t.Fatalf("barycenter = %+v", got[0])
		}
	})
	t.Run("takes the weight of edges into account", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{"order": 2.0})
		g.SetNode("b", Attributes{"order": 4.0})
		g.SetEdge("a", "x", Attributes{"weight": 3.0})
		g.SetEdge("b", "x", nil)
		got := barycenter(g, []string{"x"})
		if got[0].barycenter != 2.5 || got[0].weight != 4 {
			t.Fatalf("barycenter = %+v", got[0])
		}
	})
}

func TestOrder_CrossCount(t *testing.T) {
	newGraph := func() *graph.Graph {
		g := graph.New()
		g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{"weight": 1.0} })
		return g
	}
	t.Run("returns 0 for an empty layering", func(t *testing.T) {
		if got := crossCount(newGraph(), nil); got != 0 {
			t.Fatalf("crossCount = %d", got)
		}
	})
	t.Run("returns 0 for a layering with no crossings", func(t *testing.T) {
		g := newGraph()
		g.SetEdge("a1", "b1", nil)
		g.SetEdge("a2", "b2", nil)
		if got := crossCount(g, [][]string{{"a1", "a2"}, {"b1", "b2"}}); got != 0 {
			t.Fatalf("crossCount = %d", got)
		}
	})
	t.Run("returns 1 for a layering with 1 crossing", func(t *testing.T) {
		g := newGraph()
		g.SetEdge("a1", "b1", nil)
		g.SetEdge("a2", "b2", nil)
		if got := crossCount(g, [][]string{{"a1", "a2"}, {"b2", "b1"}}); got != 1 {
			t.Fatalf("crossCount = %d", got)
		}
	})
	t.Run("returns a weighted crossing count", func(t *testing.T) {
		g := newGraph()
		g.SetEdge("a1", "b1", Attributes{"weight": 2.0})
		g.SetEdge("a2", "b2", Attributes{"weight": 3.0})
		if got := crossCount(g, [][]string{{"a1", "a2"}, {"b2", "b1"}}); got != 6 {
			t.Fatalf("crossCount = %d, want 6", got)
		}
	})
	t.Run("calculates crossings across layers", func(t *testing.T) {
		g := newGraph()
		g.SetPath([]string{"a1", "b1", "c1"})
		g.SetPath([]string{"a2", "b2", "c2"})
		if got := crossCount(g, [][]string{{"a1", "a2"}, {"b2", "b1"}, {"c1", "c2"}}); got != 2 {
			t.Fatalf("crossCount = %d, want 2", got)
		}
	})
}

func TestOrder_SortSubgraph(t *testing.T) {
	newGraph := func() (*graph.Graph, *graph.Graph) {
		g := graph.NewWithOptions(graph.Options{Directed: true, Compound: true})
		g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
		g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{"weight": 1.0} })
		for v := 0; v < 5; v++ {
			g.SetNode(itoa(v), Attributes{"order": float64(v)})
		}
		return g, graph.New()
	}

	t.Run("sorts a flat subgraph based on barycenter", func(t *testing.T) {
		g, cg := newGraph()
		g.SetEdge("3", "x", nil)
		g.SetEdge("1", "y", Attributes{"weight": 2.0})
		g.SetEdge("4", "y", nil)
		for _, v := range []string{"x", "y"} {
			g.SetParent(v, "movable")
		}
		if got := sortSubgraph(g, "movable", cg, false).vs; !reflect.DeepEqual(got, []string{"y", "x"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("preserves the position of a node without neighbors", func(t *testing.T) {
		g, cg := newGraph()
		g.SetEdge("3", "x", nil)
		g.SetNode("y", Attributes{})
		g.SetEdge("1", "z", Attributes{"weight": 2.0})
		g.SetEdge("4", "z", nil)
		for _, v := range []string{"x", "y", "z"} {
			g.SetParent(v, "movable")
		}
		if got := sortSubgraph(g, "movable", cg, false).vs; !reflect.DeepEqual(got, []string{"z", "y", "x"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("biases to the left without reverse bias", func(t *testing.T) {
		g, cg := newGraph()
		g.SetEdge("1", "x", nil)
		g.SetEdge("1", "y", nil)
		for _, v := range []string{"x", "y"} {
			g.SetParent(v, "movable")
		}
		if got := sortSubgraph(g, "movable", cg, false).vs; !reflect.DeepEqual(got, []string{"x", "y"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("biases to the right with reverse bias", func(t *testing.T) {
		g, cg := newGraph()
		g.SetEdge("1", "x", nil)
		g.SetEdge("1", "y", nil)
		for _, v := range []string{"x", "y"} {
			g.SetParent(v, "movable")
		}
		if got := sortSubgraph(g, "movable", cg, true).vs; !reflect.DeepEqual(got, []string{"y", "x"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("aggregates stats about the subgraph", func(t *testing.T) {
		g, cg := newGraph()
		g.SetEdge("3", "x", nil)
		g.SetEdge("1", "y", Attributes{"weight": 2.0})
		g.SetEdge("4", "y", nil)
		for _, v := range []string{"x", "y"} {
			g.SetParent(v, "movable")
		}
		res := sortSubgraph(g, "movable", cg, false)
		if res.barycenter != 2.25 || res.weight != 4 {
			t.Fatalf("result = %+v, want barycenter 2.25 weight 4", res)
		}
	})
	t.Run("can sort a nested subgraph with no barycenter", func(t *testing.T) {
		g, cg := newGraph()
		g.SetNodes([]string{"a", "b", "c"})
		for _, v := range []string{"a", "b", "c"} {
			g.SetParent(v, "y")
		}
		g.SetEdge("0", "x", nil)
		g.SetEdge("1", "z", nil)
		g.SetEdge("2", "y", nil)
		for _, v := range []string{"x", "y", "z"} {
			g.SetParent(v, "movable")
		}
		if got := sortSubgraph(g, "movable", cg, false).vs; !reflect.DeepEqual(got, []string{"x", "z", "a", "b", "c"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("can sort a nested subgraph with a barycenter", func(t *testing.T) {
		g, cg := newGraph()
		g.SetNodes([]string{"a", "b", "c"})
		for _, v := range []string{"a", "b", "c"} {
			g.SetParent(v, "y")
		}
		g.SetEdge("0", "a", Attributes{"weight": 3.0})
		g.SetEdge("0", "x", nil)
		g.SetEdge("1", "z", nil)
		g.SetEdge("2", "y", nil)
		for _, v := range []string{"x", "y", "z"} {
			g.SetParent(v, "movable")
		}
		if got := sortSubgraph(g, "movable", cg, false).vs; !reflect.DeepEqual(got, []string{"x", "a", "b", "c", "z"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("can sort a nested subgraph with no in-edges", func(t *testing.T) {
		g, cg := newGraph()
		g.SetNodes([]string{"a", "b", "c"})
		for _, v := range []string{"a", "b", "c"} {
			g.SetParent(v, "y")
		}
		g.SetEdge("0", "a", nil)
		g.SetEdge("1", "b", nil)
		g.SetEdge("0", "x", nil)
		g.SetEdge("1", "z", nil)
		for _, v := range []string{"x", "y", "z"} {
			g.SetParent(v, "movable")
		}
		if got := sortSubgraph(g, "movable", cg, false).vs; !reflect.DeepEqual(got, []string{"x", "a", "b", "c", "z"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("sorts border nodes to the extremes of the subgraph", func(t *testing.T) {
		g, cg := newGraph()
		g.SetEdge("0", "x", nil)
		g.SetEdge("1", "y", nil)
		g.SetEdge("2", "z", nil)
		g.SetNode("sg1", Attributes{"borderLeft": "bl", "borderRight": "br"})
		for _, v := range []string{"x", "y", "z", "bl", "br"} {
			g.SetParent(v, "sg1")
		}
		if got := sortSubgraph(g, "sg1", cg, false).vs; !reflect.DeepEqual(got, []string{"bl", "x", "y", "z", "br"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("assigns a barycenter based on previous border nodes", func(t *testing.T) {
		g, cg := newGraph()
		g.SetNode("bl1", Attributes{"order": 0.0})
		g.SetNode("br1", Attributes{"order": 1.0})
		g.SetEdge("bl1", "bl2", nil)
		g.SetEdge("br1", "br2", nil)
		for _, v := range []string{"bl2", "br2"} {
			g.SetParent(v, "sg")
		}
		g.SetNode("sg", Attributes{"borderLeft": "bl2", "borderRight": "br2"})
		res := sortSubgraph(g, "sg", cg, false)
		if res.barycenter != 0.5 || res.weight != 2 || !reflect.DeepEqual(res.vs, []string{"bl2", "br2"}) {
			t.Fatalf("result = %+v", res)
		}
	})
}

func TestOrder_BuildLayerGraph(t *testing.T) {
	newGraph := func() *graph.Graph {
		return graph.NewWithOptions(graph.Options{Directed: true, Compound: true, Multigraph: true})
	}
	t.Run("places movable nodes with no parents under the root node", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{"rank": 1.0})
		g.SetNode("b", Attributes{"rank": 1.0})
		g.SetNode("c", Attributes{"rank": 2.0})
		g.SetNode("d", Attributes{"rank": 3.0})
		lg := buildLayerGraph(g, 1, "inEdges")
		root := graphLabelOf(lg).Str("root")
		if !lg.HasNode(root) {
			t.Fatal("layer graph must have a root node")
		}
		if got := lg.Children(); !reflect.DeepEqual(got, []string{root}) {
			t.Fatalf("children = %v", got)
		}
		if got := lg.Children(root); !reflect.DeepEqual(got, []string{"a", "b"}) {
			t.Fatalf("children(root) = %v", got)
		}
	})
	t.Run("copies edges incident on rank nodes (inEdges)", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{"rank": 1.0})
		g.SetNode("b", Attributes{"rank": 1.0})
		g.SetNode("c", Attributes{"rank": 2.0})
		g.SetNode("d", Attributes{"rank": 3.0})
		g.SetEdge("a", "c", Attributes{"weight": 2.0})
		g.SetEdge("b", "c", Attributes{"weight": 3.0})
		g.SetEdge("c", "d", Attributes{"weight": 4.0})
		if got := buildLayerGraph(g, 1, "inEdges").EdgeCount(); got != 0 {
			t.Fatalf("edgeCount(rank 1) = %d", got)
		}
		lg := buildLayerGraph(g, 2, "inEdges")
		if lg.EdgeCount() != 2 {
			t.Fatalf("edgeCount(rank 2) = %d", lg.EdgeCount())
		}
		if got := edgeLabel(lg, "a", "c", "").Float("weight"); got != 2 {
			t.Fatalf("edge a->c weight = %v", got)
		}
		if got := edgeLabel(buildLayerGraph(g, 3, "inEdges"), "c", "d", "").Float("weight"); got != 4 {
			t.Fatalf("edge c->d weight = %v", got)
		}
	})
	t.Run("copies edges incident on rank nodes (outEdges)", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{"rank": 1.0})
		g.SetNode("b", Attributes{"rank": 1.0})
		g.SetNode("c", Attributes{"rank": 2.0})
		g.SetNode("d", Attributes{"rank": 3.0})
		g.SetEdge("a", "c", Attributes{"weight": 2.0})
		g.SetEdge("b", "c", Attributes{"weight": 3.0})
		g.SetEdge("c", "d", Attributes{"weight": 4.0})
		lg := buildLayerGraph(g, 1, "outEdges")
		if lg.EdgeCount() != 2 {
			t.Fatalf("edgeCount = %d", lg.EdgeCount())
		}
		if got := edgeLabel(lg, "c", "a", "").Float("weight"); got != 2 {
			t.Fatalf("edge c->a weight = %v", got)
		}
		if got := buildLayerGraph(g, 3, "outEdges").EdgeCount(); got != 0 {
			t.Fatalf("edgeCount(rank 3) = %d", got)
		}
	})
	t.Run("collapses multi-edges", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{"rank": 1.0})
		g.SetNode("b", Attributes{"rank": 2.0})
		g.SetEdge("a", "b", Attributes{"weight": 2.0})
		g.SetEdge("a", "b", Attributes{"weight": 3.0}, "multi")
		if got := edgeLabel(buildLayerGraph(g, 2, "inEdges"), "a", "b", "").Float("weight"); got != 5 {
			t.Fatalf("collapsed weight = %v", got)
		}
	})
	t.Run("preserves hierarchy for the movable layer", func(t *testing.T) {
		g := newGraph()
		g.SetNode("a", Attributes{"rank": 0.0})
		g.SetNode("b", Attributes{"rank": 0.0})
		g.SetNode("c", Attributes{"rank": 0.0})
		g.SetNode("sg", Attributes{"minRank": 0.0, "maxRank": 0.0, "borderLeft": map[int]string{0: "bl"}, "borderRight": map[int]string{0: "br"}})
		g.SetParent("a", "sg")
		g.SetParent("b", "sg")
		lg := buildLayerGraph(g, 0, "inEdges")
		root := graphLabelOf(lg).Str("root")
		assertSameSet(t, "children(root)", lg.Children(root), []string{"c", "sg"})
		if lg.Parent("a") != "sg" || lg.Parent("b") != "sg" {
			t.Fatalf("parents = %v %v", lg.Parent("a"), lg.Parent("b"))
		}
	})
}

func TestOrder_AddSubgraphConstraints(t *testing.T) {
	t.Run("does not change cg for a flat set of nodes", func(t *testing.T) {
		g := newOrderGraph()
		cg := graph.New()
		vs := []string{"a", "b", "c", "d"}
		g.SetNodes(vs)
		addSubgraphConstraints(g, cg, vs)
		if cg.NodeCount() != 0 || cg.EdgeCount() != 0 {
			t.Fatalf("cg = %d nodes %d edges", cg.NodeCount(), cg.EdgeCount())
		}
	})
	t.Run("does not create a constraint for contiguous subgraph nodes", func(t *testing.T) {
		g := newOrderGraph()
		cg := graph.New()
		vs := []string{"a", "b", "c"}
		for _, v := range vs {
			g.SetParent(v, "sg")
		}
		addSubgraphConstraints(g, cg, vs)
		if cg.NodeCount() != 0 || cg.EdgeCount() != 0 {
			t.Fatalf("cg = %d nodes %d edges", cg.NodeCount(), cg.EdgeCount())
		}
	})
	t.Run("adds a constraint for adjacent nodes with different parents", func(t *testing.T) {
		g := newOrderGraph()
		cg := graph.New()
		g.SetParent("a", "sg1")
		g.SetParent("b", "sg2")
		addSubgraphConstraints(g, cg, []string{"a", "b"})
		want := []graph.EdgeRef{{V: "sg1", W: "sg2"}}
		if !reflect.DeepEqual(cg.Edges(), want) {
			t.Fatalf("cg edges = %v", cg.Edges())
		}
	})
	t.Run("works for multiple levels", func(t *testing.T) {
		g := newOrderGraph()
		cg := graph.New()
		vs := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
		g.SetNodes(vs)
		g.SetParent("b", "sg2")
		g.SetParent("sg2", "sg1")
		g.SetParent("c", "sg1")
		g.SetParent("d", "sg3")
		g.SetParent("sg3", "sg1")
		g.SetParent("f", "sg4")
		g.SetParent("g", "sg5")
		g.SetParent("sg5", "sg4")
		addSubgraphConstraints(g, cg, vs)
		edges := cg.Edges()
		sort.Slice(edges, func(i, j int) bool { return edges[i].V < edges[j].V })
		want := []graph.EdgeRef{{V: "sg1", W: "sg4"}, {V: "sg2", W: "sg3"}}
		if !reflect.DeepEqual(edges, want) {
			t.Fatalf("cg edges = %v, want %v", edges, want)
		}
	})
}

func TestOrder_ResolveConflicts(t *testing.T) {
	t.Run("returns all entries when there are no constraints", func(t *testing.T) {
		cg := graph.New()
		entries := []*barycenterEntry{
			{v: "a", barycenter: 1, hasBarycenter: true, weight: 1},
			{v: "b", barycenter: 2, hasBarycenter: true, weight: 1},
		}
		got := resolveConflicts(entries, cg)
		// Upstream pops the source set from the end, so unconstrained entries
		// come back in reverse insertion order (sort.js re-sorts them anyway).
		if len(got) != 2 || !reflect.DeepEqual(got[0].vs, []string{"b"}) || !reflect.DeepEqual(got[1].vs, []string{"a"}) {
			t.Fatalf("resolved = %s", describeEntries(got))
		}
	})
	t.Run("keeps entries ordered by the constraint graph", func(t *testing.T) {
		cg := graph.New()
		cg.SetEdge("a", "b", nil)
		entries := []*barycenterEntry{
			{v: "a", barycenter: 1, hasBarycenter: true, weight: 1},
			{v: "b", barycenter: 2, hasBarycenter: true, weight: 1},
		}
		got := resolveConflicts(entries, cg)
		if len(got) != 2 || !reflect.DeepEqual(got[0].vs, []string{"a"}) || !reflect.DeepEqual(got[1].vs, []string{"b"}) {
			t.Fatalf("resolved = %s", describeEntries(got))
		}
	})
	t.Run("merges entries that a constraint forces together", func(t *testing.T) {
		cg := graph.New()
		cg.SetEdge("a", "b", nil)
		entries := []*barycenterEntry{
			{v: "a", barycenter: 2, hasBarycenter: true, weight: 1},
			{v: "b", barycenter: 1, hasBarycenter: true, weight: 1},
		}
		got := resolveConflicts(entries, cg)
		if len(got) != 1 || !reflect.DeepEqual(got[0].vs, []string{"a", "b"}) || got[0].barycenter != 1.5 {
			t.Fatalf("resolved = %s", describeEntries(got))
		}
	})
}

func TestOrder_SortEntries(t *testing.T) {
	// Ported from src/dagre/order/sort.test.js.
	t.Run("sorts by barycenter", func(t *testing.T) {
		entries := []*sortEntry{
			{vs: []string{"a"}, i: 0, barycenter: 2, hasBarycenter: true, weight: 1},
			{vs: []string{"b"}, i: 1, barycenter: 1, hasBarycenter: true, weight: 1},
		}
		if got := sortEntries(entries, false).vs; !reflect.DeepEqual(got, []string{"b", "a"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("keeps unsortable entries at their index", func(t *testing.T) {
		// Upstream's sort.js consumes the unsortable entries once the sorted
		// prefix covers their index, so "c" comes first and "b" follows it.
		entries := []*sortEntry{
			{vs: []string{"a"}, i: 0, barycenter: 2, hasBarycenter: true, weight: 1},
			{vs: []string{"b"}, i: 1},
			{vs: []string{"c"}, i: 2, barycenter: 1, hasBarycenter: true, weight: 1},
		}
		if got := sortEntries(entries, false).vs; !reflect.DeepEqual(got, []string{"c", "b", "a"}) {
			t.Fatalf("vs = %v", got)
		}
	})
	t.Run("biases ties to the right", func(t *testing.T) {
		entries := []*sortEntry{
			{vs: []string{"a"}, i: 0, barycenter: 1, hasBarycenter: true, weight: 1},
			{vs: []string{"b"}, i: 1, barycenter: 1, hasBarycenter: true, weight: 1},
		}
		if got := sortEntries(entries, true).vs; !reflect.DeepEqual(got, []string{"b", "a"}) {
			t.Fatalf("vs = %v", got)
		}
		if got := sortEntries(entries, false).vs; !reflect.DeepEqual(got, []string{"a", "b"}) {
			t.Fatalf("vs = %v", got)
		}
	})
}

func TestOrder_OrderReducesCrossings(t *testing.T) {
	// End-to-end sanity check of the ordering sweep: the reversed second layer
	// must be re-ordered to remove the crossing.
	g := graph.NewWithOptions(graph.Options{Directed: true, Compound: true})
	g.SetGraph(Attributes{})
	g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{"weight": 1.0} })
	for _, v := range []string{"a1", "a2"} {
		g.SetNode(v, Attributes{"rank": 0.0})
	}
	for _, v := range []string{"b1", "b2"} {
		g.SetNode(v, Attributes{"rank": 1.0})
	}
	g.SetEdge("a1", "b2", nil)
	g.SetEdge("a2", "b1", nil)
	previous := crossCount(g, initOrder(g))
	order(g)
	if got := crossCount(g, buildLayerMatrix(g)); got > previous {
		t.Fatalf("crossings after ordering = %d, before = %d", got, previous)
	}
}

// describeEntries renders entries for failure messages.
func describeEntries(entries []*sortEntry) string {
	out := ""
	for i, e := range entries {
		if i > 0 {
			out += "; "
		}
		out += fmt.Sprintf("vs=%v barycenter=%.2f weight=%.2f", e.vs, e.barycenter, e.weight)
	}
	return "[" + out + "]"
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var digits []byte
	for v > 0 {
		digits = append([]byte{byte('0' + v%10)}, digits...)
		v /= 10
	}
	return string(digits)
}

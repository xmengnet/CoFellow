package dagre

import (
	"math"
	"sort"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/rank/{index,util,feasible-tree,network-simplex}.test.js.

func rankTestGraph() *graph.Graph {
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true})
	g.SetDefaultNodeLabel(func(string) any { return Attributes{} })
	g.SetDefaultEdgeLabel(func(string, string, string) any { return Attributes{"minlen": 1.0, "weight": 1.0} })
	return g
}

func nodeRank(g *graph.Graph, v string) float64 { return nodeLabelOf(g, v).Float("rank") }

func TestRank_LongestPath(t *testing.T) {
	t.Run("single node", func(t *testing.T) {
		g := rankTestGraph()
		g.SetNode("a")
		longestPath(g)
		normalizeRanks(g)
		if got := nodeRank(g, "a"); got != 0 {
			t.Fatalf("rank(a) = %v, want 0", got)
		}
	})
	t.Run("unconnected nodes", func(t *testing.T) {
		g := rankTestGraph()
		g.SetNode("a")
		g.SetNode("b")
		longestPath(g)
		normalizeRanks(g)
		if nodeRank(g, "a") != 0 || nodeRank(g, "b") != 0 {
			t.Fatalf("ranks = %v %v", nodeRank(g, "a"), nodeRank(g, "b"))
		}
	})
	t.Run("connected nodes", func(t *testing.T) {
		g := rankTestGraph()
		g.SetEdge("a", "b", nil)
		longestPath(g)
		normalizeRanks(g)
		if nodeRank(g, "a") != 0 || nodeRank(g, "b") != 1 {
			t.Fatalf("ranks = %v %v", nodeRank(g, "a"), nodeRank(g, "b"))
		}
	})
	t.Run("diamond", func(t *testing.T) {
		g := rankTestGraph()
		g.SetPath([]string{"a", "b", "d"})
		g.SetPath([]string{"a", "c", "d"})
		longestPath(g)
		normalizeRanks(g)
		want := map[string]float64{"a": 0, "b": 1, "c": 1, "d": 2}
		for v, w := range want {
			if got := nodeRank(g, v); got != w {
				t.Fatalf("rank(%s) = %v, want %v", v, got, w)
			}
		}
	})
	t.Run("uses minlen", func(t *testing.T) {
		g := rankTestGraph()
		g.SetPath([]string{"a", "b", "d"})
		g.SetEdge("a", "c", nil)
		g.SetEdge("c", "d", Attributes{"minlen": 2.0})
		longestPath(g)
		normalizeRanks(g)
		want := map[string]float64{"a": 0, "b": 2, "c": 1, "d": 3}
		for v, w := range want {
			if got := nodeRank(g, v); got != w {
				t.Fatalf("rank(%s) = %v, want %v", v, got, w)
			}
		}
	})
}

func TestRank_FeasibleTree_TrivialGraph(t *testing.T) {
	g := rankTestGraph()
	g.SetNode("a", Attributes{"rank": 0.0})
	g.SetNode("b", Attributes{"rank": 1.0})
	g.SetEdge("a", "b", Attributes{"minlen": 1.0})
	tree := feasibleTree(g)
	if nodeRank(g, "b") != nodeRank(g, "a")+1 {
		t.Fatalf("rank(b) = %v, want rank(a)+1", nodeRank(g, "b"))
	}
	if got := tree.Neighbors("a"); len(got) != 1 || got[0] != "b" {
		t.Fatalf("neighbors(a) = %v", got)
	}
}

func TestRank_FeasibleTree_ShortensSlack(t *testing.T) {
	t.Run("pull up", func(t *testing.T) {
		g := rankTestGraph()
		g.SetNode("a", Attributes{"rank": 0.0})
		g.SetNode("b", Attributes{"rank": 1.0})
		g.SetNode("c", Attributes{"rank": 2.0})
		g.SetNode("d", Attributes{"rank": 2.0})
		g.SetPath([]string{"a", "b", "c"}, Attributes{"minlen": 1.0})
		g.SetEdge("a", "d", Attributes{"minlen": 1.0})
		tree := feasibleTree(g)
		if nodeRank(g, "b") != nodeRank(g, "a")+1 || nodeRank(g, "c") != nodeRank(g, "b")+1 || nodeRank(g, "d") != nodeRank(g, "a")+1 {
			t.Fatalf("ranks = a%v b%v c%v d%v", nodeRank(g, "a"), nodeRank(g, "b"), nodeRank(g, "c"), nodeRank(g, "d"))
		}
		assertSameSet(t, "neighbors(a)", tree.Neighbors("a"), []string{"b", "d"})
		assertSameSet(t, "neighbors(b)", tree.Neighbors("b"), []string{"a", "c"})
		assertSameSet(t, "neighbors(c)", tree.Neighbors("c"), []string{"b"})
		assertSameSet(t, "neighbors(d)", tree.Neighbors("d"), []string{"a"})
	})
	t.Run("pull down", func(t *testing.T) {
		g := rankTestGraph()
		g.SetNode("a", Attributes{"rank": 2.0})
		g.SetNode("b", Attributes{"rank": 0.0})
		g.SetNode("c", Attributes{"rank": 2.0})
		g.SetEdge("b", "a", Attributes{"minlen": 1.0})
		g.SetEdge("b", "c", Attributes{"minlen": 1.0})
		feasibleTree(g)
		if nodeRank(g, "a") != nodeRank(g, "b")+1 || nodeRank(g, "c") != nodeRank(g, "b")+1 {
			t.Fatalf("ranks = a%v b%v c%v", nodeRank(g, "a"), nodeRank(g, "b"), nodeRank(g, "c"))
		}
	})
}

func assertSameSet(t *testing.T, what string, got, want []string) {
	t.Helper()
	g := append([]string(nil), got...)
	w := append([]string(nil), want...)
	sort.Strings(g)
	sort.Strings(w)
	if len(g) != len(w) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
	for i := range g {
		if g[i] != w[i] {
			t.Fatalf("%s = %v, want %v", what, got, want)
		}
	}
}

func TestRank_NetworkSimplex_AssignsRanks(t *testing.T) {
	cases := []struct {
		name  string
		build func(g *graph.Graph)
		want  map[string]float64
	}{
		{
			name:  "single node",
			build: func(g *graph.Graph) { g.SetNode("a") },
			want:  map[string]float64{"a": 0},
		},
		{
			name:  "two connected nodes",
			build: func(g *graph.Graph) { g.SetEdge("a", "b", nil) },
			want:  map[string]float64{"a": 0, "b": 1},
		},
		{
			name: "diamond",
			build: func(g *graph.Graph) {
				g.SetPath([]string{"a", "b", "d"})
				g.SetPath([]string{"a", "c", "d"})
			},
			want: map[string]float64{"a": 0, "b": 1, "c": 1, "d": 2},
		},
		{
			name: "minlen",
			build: func(g *graph.Graph) {
				g.SetPath([]string{"a", "b", "d"})
				g.SetEdge("a", "c", nil)
				g.SetEdge("c", "d", Attributes{"minlen": 2.0})
			},
			want: map[string]float64{"a": 0, "b": 2, "c": 1, "d": 3},
		},
		{
			name: "gansner graph",
			build: func(g *graph.Graph) {
				g.SetPath([]string{"a", "b", "c", "d", "h"})
				g.SetPath([]string{"a", "e", "g", "h"})
				g.SetPath([]string{"a", "f", "g"})
			},
			want: map[string]float64{"a": 0, "b": 1, "c": 2, "d": 3, "h": 4, "e": 1, "f": 1, "g": 2},
		},
		{
			name: "multi edges",
			build: func(g *graph.Graph) {
				g.SetPath([]string{"a", "b", "c", "d"})
				g.SetEdge("a", "e", Attributes{"weight": 2.0, "minlen": 1.0})
				g.SetEdge("e", "d", nil)
				g.SetEdge("b", "c", Attributes{"weight": 1.0, "minlen": 2.0}, "multi")
			},
			want: map[string]float64{"a": 0, "b": 1, "c": 3, "d": 4, "e": 1},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			g := rankTestGraph()
			tc.build(g)
			networkSimplex(g)
			// Upstream's test helper normalizes the ranks before asserting.
			normalizeRanks(g)
			for v, want := range tc.want {
				if got := nodeRank(g, v); math.Abs(got-want) > 1e-9 {
					t.Fatalf("rank(%s) = %v, want %v", v, got, want)
				}
			}
		})
	}
}

func TestRank_LeaveAndEnterEdge(t *testing.T) {
	tree := graph.NewWithOptions(graph.Options{Directed: false})
	tree.SetEdge("a", "b", Attributes{"cutvalue": 1.0})
	tree.SetEdge("b", "c", Attributes{"cutvalue": 1.0})
	if e := leaveEdge(tree); e != nil {
		t.Fatalf("leaveEdge = %v, want nil", e)
	}
	tree.SetEdge("b", "c", Attributes{"cutvalue": -1.0})
	if e := leaveEdge(tree); e == nil {
		t.Fatal("leaveEdge = nil, want the negative cut value edge")
	}
}

func TestRank_RankersRespectMinlen(t *testing.T) {
	for _, ranker := range []string{"longest-path", "tight-tree", "network-simplex", "unknown-should-still-work"} {
		ranker := ranker
		t.Run(ranker, func(t *testing.T) {
			g := rankTestGraph()
			g.SetGraph(Attributes{"ranker": ranker})
			g.SetPath([]string{"a", "b", "c", "d", "h"})
			g.SetPath([]string{"a", "e", "g", "h"})
			g.SetPath([]string{"a", "f", "g"})
			rank(g)
			for _, e := range g.Edges() {
				vRank := nodeRank(g, e.V)
				wRank := nodeRank(g, e.W)
				minlen := edgeLabel(g, e.V, e.W, e.Name).Float("minlen")
				if wRank-vRank < minlen {
					t.Fatalf("edge %v: rank difference %v < minlen %v", e, wRank-vRank, minlen)
				}
			}
			single := rankTestGraph()
			single.SetGraph(Attributes{"ranker": ranker})
			single.SetNode("a", Attributes{})
			rank(single)
			if got := nodeRank(single, "a"); got != 0 {
				t.Fatalf("single node rank = %v, want 0", got)
			}
		})
	}
}

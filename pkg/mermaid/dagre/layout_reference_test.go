package dagre

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// The reference files under testdata/reference were produced by
// dagre-d3-es@7.0.14 itself (see testdata/reference/README.md). Every case here
// mirrors one entry of dump.mjs, node insertion order included.

type refNode struct {
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Width   float64 `json:"width"`
	Height  float64 `json:"height"`
	Cluster bool    `json:"cluster"`
}

type refPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type refEdge struct {
	V      string     `json:"v"`
	W      string     `json:"w"`
	Name   string     `json:"name"`
	Points []refPoint `json:"points"`
	X      *float64   `json:"x"`
	Y      *float64   `json:"y"`
}

type refCase struct {
	Case  string `json:"case"`
	Graph struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"graph"`
	Nodes   map[string]refNode `json:"nodes"`
	Edges   []refEdge          `json:"edges"`
	Parents map[string]string  `json:"parents"`
}

// tolerance is the maximum coordinate difference allowed against dagre-d3-es.
const tolerance = 0.5

// referenceCases maps every reference dump to the graph builder that recreates
// it.
func referenceCases() map[string]func(t *testing.T) (*graph.Graph, Options) {
	return map[string]func(t *testing.T) (*graph.Graph, Options){
		"chain":          refChain(),
		"diamond":        refDiamond(),
		"cycle":          refCycle(),
		"multiedge":      refMultiedge(),
		"nested":         refNested(),
		"nestedDeep":     refNestedDeep(),
		"chainLR":        refChainRankdir("LR"),
		"chainBT":        refChainRankdir("BT"),
		"chainRL":        refChainRankdir("RL"),
		"edgeLabel":      refEdgeLabel(),
		"selfLoop":       refSelfLoop(),
		"diamondAlignUL": refDiamondAlign("UL"),
		"twoComponents":  refTwoComponents(),
		"cycleGreedy":    refCycleGreedy(),
		"fan":            refFan(),
		"long":           refLongChain(),
		"login":          refLogin(false),
		"loginLabelled":  refLogin(true),
		"selfLoopsOnly":  refSelfLoopsOnly(),
	}
}

func TestLayout_MatchesDagreD3ESReference(t *testing.T) {
	cases := referenceCases()
	names := make([]string, 0, len(cases))
	for name := range cases {
		names = append(names, name)
	}
	for _, name := range names {
		name := name
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", "reference", name+".json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read reference: %v", err)
			}
			var want refCase
			if err := json.Unmarshal(raw, &want); err != nil {
				t.Fatalf("decode reference: %v", err)
			}
			g, opts := cases[name](t)
			width, height, err := LayoutSize(g, opts)
			if err != nil {
				t.Fatalf("layout: %v", err)
			}
			if math.Abs(width-want.Graph.Width) > tolerance || math.Abs(height-want.Graph.Height) > tolerance {
				t.Errorf("graph size = %.2fx%.2f, want %.2fx%.2f", width, height, want.Graph.Width, want.Graph.Height)
			}
			for v, wn := range want.Nodes {
				label, ok := g.Node(v).(Attributes)
				if !ok {
					t.Errorf("node %s missing", v)
					continue
				}
				assertClose(t, "node "+v+" x", label.Float("x"), wn.X)
				assertClose(t, "node "+v+" y", label.Float("y"), wn.Y)
				if wn.Cluster {
					assertClose(t, "node "+v+" width", label.Float("width"), wn.Width)
					assertClose(t, "node "+v+" height", label.Float("height"), wn.Height)
				}
			}
			if len(g.Edges()) != len(want.Edges) {
				t.Errorf("edge count = %d, want %d", len(g.Edges()), len(want.Edges))
			}
			for _, we := range want.Edges {
				label, ok := g.Edge(we.V, we.W, we.Name).(Attributes)
				if !ok {
					t.Errorf("edge %s->%s(%q) missing", we.V, we.W, we.Name)
					continue
				}
				points := label.Points("points")
				if len(points) != len(we.Points) {
					t.Errorf("edge %s->%s points = %d, want %d", we.V, we.W, len(points), len(we.Points))
					continue
				}
				for i, p := range we.Points {
					assertClose(t, fmt.Sprintf("edge %s->%s point %d x", we.V, we.W, i), points[i].X, p.X)
					assertClose(t, fmt.Sprintf("edge %s->%s point %d y", we.V, we.W, i), points[i].Y, p.Y)
				}
				if we.X != nil {
					if !label.Has("x") {
						t.Errorf("edge %s->%s has no label x", we.V, we.W)
					} else {
						assertClose(t, "edge "+we.V+"->"+we.W+" label x", label.Float("x"), *we.X)
						assertClose(t, "edge "+we.V+"->"+we.W+" label y", label.Float("y"), *we.Y)
					}
				} else if label.Has("x") {
					t.Errorf("edge %s->%s unexpectedly has a label position", we.V, we.W)
				}
			}
			for v, parent := range want.Parents {
				if got := g.Parent(v); got != parent {
					t.Errorf("parent(%s) = %q, want %q", v, got, parent)
				}
			}
		})
	}
}

func assertClose(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Errorf("%s = %.3f, want %.3f (delta %.3f)", what, got, want, got-want)
	}
}

// newRefGraph creates the graph shape dump.mjs uses: multigraph + compound with
// the default edge label dagre-d3-es gets in the reference run.
func newRefGraph() *graph.Graph {
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})
	g.SetGraph(Attributes{"nodesep": 50.0, "ranksep": 50.0, "edgesep": 20.0})
	g.SetDefaultEdgeLabel(func(string, string, string) any {
		return Attributes{"weight": 1.0, "minlen": 1.0, "width": 0.0, "height": 0.0, "labelpos": "r"}
	})
	return g
}

func refNodeSize(g *graph.Graph, id string, w, h float64) {
	g.SetNode(id, Attributes{"width": w, "height": h})
}

func refChain() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "a", 60, 40)
		refNodeSize(g, "b", 80, 50)
		refNodeSize(g, "c", 40, 60)
		g.SetEdge("a", "b", nil)
		g.SetEdge("b", "c", nil)
		return g, Options{}
	}
}

func refDiamond() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		for _, v := range []string{"a", "b", "c", "d"} {
			refNodeSize(g, v, 50, 40)
		}
		g.SetEdge("a", "b", nil)
		g.SetEdge("a", "c", nil)
		g.SetEdge("b", "d", nil)
		g.SetEdge("c", "d", nil)
		return g, Options{}
	}
}

func refDiamondAlign(align string) func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g, _ := refDiamond()(t)
		return g, Options{Align: align}
	}
}

func refCycle() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		for _, v := range []string{"a", "b", "c"} {
			refNodeSize(g, v, 50, 40)
		}
		g.SetEdge("a", "b", nil)
		g.SetEdge("b", "c", nil)
		g.SetEdge("c", "a", nil)
		return g, Options{}
	}
}

func refMultiedge() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "a", 50, 40)
		refNodeSize(g, "b", 50, 40)
		g.SetEdge("a", "b", Attributes{"width": 0.0, "height": 0.0}, "one")
		g.SetEdge("a", "b", Attributes{"width": 0.0, "height": 0.0}, "two")
		return g, Options{}
	}
}

func refNested() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "a", 50, 40)
		refNodeSize(g, "b", 50, 40)
		refNodeSize(g, "c", 50, 40)
		g.SetNode("sg1", Attributes{})
		g.SetNode("sg2", Attributes{})
		g.SetParent("a", "sg1")
		g.SetParent("b", "sg1")
		g.SetParent("c", "sg2")
		g.SetEdge("a", "c", nil)
		g.SetEdge("b", "c", nil)
		return g, Options{}
	}
}

func refNestedDeep() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "a", 50, 40)
		refNodeSize(g, "b", 50, 40)
		refNodeSize(g, "c", 50, 40)
		g.SetNode("sg1", Attributes{})
		g.SetNode("sg2", Attributes{})
		g.SetNode("outer", Attributes{})
		g.SetParent("a", "sg1")
		g.SetParent("b", "sg1")
		g.SetParent("sg1", "outer")
		g.SetParent("c", "sg2")
		g.SetParent("sg2", "outer")
		g.SetEdge("a", "c", nil)
		g.SetEdge("b", "c", nil)
		return g, Options{}
	}
}

func refChainRankdir(rankdir string) func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "a", 60, 40)
		refNodeSize(g, "b", 80, 50)
		refNodeSize(g, "c", 40, 60)
		g.SetEdge("a", "b", nil)
		g.SetEdge("b", "c", nil)
		return g, Options{Rankdir: rankdir}
	}
}

func refEdgeLabel() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "a", 50, 40)
		refNodeSize(g, "b", 50, 40)
		g.SetEdge("a", "b", Attributes{"width": 60.0, "height": 20.0, "labelpos": "c", "minlen": 2.0})
		return g, Options{}
	}
}

func refSelfLoop() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "a", 100, 60)
		refNodeSize(g, "b", 60, 40)
		g.SetEdge("a", "a", Attributes{"width": 40.0, "height": 20.0})
		g.SetEdge("a", "b", nil)
		return g, Options{}
	}
}

func refTwoComponents() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "a", 50, 40)
		refNodeSize(g, "b", 50, 40)
		refNodeSize(g, "c", 80, 90)
		refNodeSize(g, "d", 80, 90)
		g.SetEdge("a", "b", nil)
		g.SetEdge("c", "d", nil)
		return g, Options{}
	}
}

func refCycleGreedy() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		for _, v := range []string{"a", "b", "c", "d"} {
			refNodeSize(g, v, 50, 40)
		}
		g.SetEdge("a", "b", nil)
		g.SetEdge("b", "c", nil)
		g.SetEdge("c", "d", nil)
		g.SetEdge("d", "a", Attributes{"weight": 1.0})
		return g, Options{Acyclicer: "greedy"}
	}
}

func refFan() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "root", 50, 40)
		for i := 0; i < 5; i++ {
			refNodeSize(g, fmt.Sprintf("l%d", i), 40, 30)
			refNodeSize(g, fmt.Sprintf("r%d", i), 40, 30)
			g.SetEdge("root", fmt.Sprintf("l%d", i), nil)
			g.SetEdge(fmt.Sprintf("l%d", i), fmt.Sprintf("r%d", 4-i), nil)
		}
		return g, Options{}
	}
}

// refLogin is the mermaid "login flow" regression case: a long edge (B->C), a
// cross edge (F->C) and a back edge (G->E) that closes a cycle.
func refLogin(labelled bool) func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		sizes := []struct {
			id   string
			w, h float64
		}{
			{"A", 100, 40}, {"B", 120, 40}, {"C", 120, 40}, {"D", 140, 40},
			{"E", 140, 40}, {"F", 140, 40}, {"G", 120, 40}, {"H", 100, 40},
		}
		for _, n := range sizes {
			refNodeSize(g, n.id, n.w, n.h)
		}
		label := func() any {
			if !labelled {
				return nil
			}
			return Attributes{"width": 30.0, "height": 20.0, "labelpos": "c"}
		}
		g.SetEdge("A", "B", nil)
		g.SetEdge("B", "C", label())
		g.SetEdge("B", "D", label())
		g.SetEdge("D", "E", nil)
		g.SetEdge("E", "F", nil)
		g.SetEdge("F", "C", label())
		g.SetEdge("F", "G", label())
		g.SetEdge("G", "E", nil)
		g.SetEdge("C", "H", nil)
		return g, Options{}
	}
}

// refSelfLoopsOnly has nothing but self loops, which makes every layering tie
// on the crossing count (upstream then keeps the first one).
func refSelfLoopsOnly() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "n0", 70, 35)
		refNodeSize(g, "n1", 75, 49)
		refNodeSize(g, "n2", 55, 60)
		refNodeSize(g, "n3", 39, 45)
		g.SetEdge("n0", "n0", Attributes{"width": 0.0, "height": 0.0}, "e0")
		g.SetEdge("n3", "n3", Attributes{"width": 23.0, "height": 17.0}, "e1")
		return g, Options{}
	}
}

// refSelfLoopsClusters is the randomised case 8: self loops plus two clusters
// and rankdir RL, where the clusters end up stacked in one column.
func refSelfLoopsClusters() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		refNodeSize(g, "n0", 70, 35)
		refNodeSize(g, "n1", 75, 49)
		refNodeSize(g, "n2", 55, 60)
		refNodeSize(g, "n3", 39, 45)
		g.SetNode("sg0", Attributes{})
		g.SetNode("sg1", Attributes{})
		g.SetParent("n0", "sg1")
		g.SetParent("n1", "sg0")
		g.SetEdge("n0", "n0", Attributes{"width": 0.0, "height": 0.0}, "e0")
		g.SetEdge("n3", "n3", Attributes{"width": 23.0, "height": 17.0}, "e1")
		return g, Options{Rankdir: "RL"}
	}
}

func refLongChain() func(*testing.T) (*graph.Graph, Options) {
	return func(t *testing.T) (*graph.Graph, Options) {
		g := newRefGraph()
		for i := 0; i < 8; i++ {
			refNodeSize(g, fmt.Sprintf("n%d", i), 40+float64(i%3)*10, 30)
		}
		for i := 0; i < 7; i++ {
			g.SetEdge(fmt.Sprintf("n%d", i), fmt.Sprintf("n%d", i+1), nil)
		}
		g.SetEdge("n0", "n4", nil)
		g.SetEdge("n2", "n6", Attributes{"minlen": 1.0})
		return g, Options{Nodesep: 30, Ranksep: 30, Edgesep: 10}
	}
}

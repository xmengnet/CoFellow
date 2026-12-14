package dagre

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"sync/atomic"
	"time"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/util.js.

// idCounter mirrors lodash's module level counter used by _.uniqueId.
// A single counter is shared by every prefix, exactly like lodash.
var idCounter int64

func uniqueID(prefix string) string {
	return fmt.Sprintf("%s%d", prefix, atomic.AddInt64(&idCounter, 1))
}

// addDummyNode inserts a new dummy node with the given type and attributes.
func addDummyNode(g *graph.Graph, typ string, attrs Attributes, name string) string {
	var v string
	for {
		v = uniqueID(name)
		if !g.HasNode(v) {
			break
		}
	}
	attrs["dummy"] = typ
	g.SetNode(v, attrs)
	return v
}

// simplify returns a graph where parallel edges are merged into one edge whose
// weight is the sum and whose minlen is the maximum of the original edges.
func simplify(g *graph.Graph) *graph.Graph {
	simplified := graph.New()
	simplified.SetGraph(g.Graph())
	for _, v := range g.Nodes() {
		simplified.SetNode(v, g.Node(v))
	}
	for _, e := range g.Edges() {
		simpleLabel := Attributes{"weight": 0.0, "minlen": 1.0}
		if prev, ok := simplified.Edge(e.V, e.W).(Attributes); ok && prev != nil {
			simpleLabel = prev
		}
		label := edgeLabel(g, e.V, e.W, e.Name)
		simplified.SetEdge(e.V, e.W, Attributes{
			"weight": simpleLabel.Float("weight") + label.Float("weight"),
			"minlen": math.Max(simpleLabel.Float("minlen"), label.Float("minlen")),
		})
	}
	return simplified
}

// asNonCompoundGraph returns a copy of g without compound nodes (nodes that
// have children are dropped, everything else keeps its label).
func asNonCompoundGraph(g *graph.Graph) *graph.Graph {
	simplified := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: g.IsMultigraph()})
	simplified.SetGraph(g.Graph())
	for _, v := range g.Nodes() {
		if len(g.Children(v)) == 0 {
			simplified.SetNode(v, g.Node(v))
		}
	}
	for _, e := range g.Edges() {
		simplified.SetEdge(e.V, e.W, g.Edge(e.V, e.W, e.Name), e.Name)
	}
	return simplified
}

// successorWeights maps every node to the summed edge weight per successor.
func successorWeights(g *graph.Graph) map[string]map[string]float64 {
	out := make(map[string]map[string]float64, g.NodeCount())
	for _, v := range g.Nodes() {
		sucs := map[string]float64{}
		for _, e := range g.OutEdges(v) {
			sucs[e.W] += edgeLabel(g, e.V, e.W, e.Name).Float("weight")
		}
		out[v] = sucs
	}
	return out
}

// predecessorWeights maps every node to the summed edge weight per predecessor.
func predecessorWeights(g *graph.Graph) map[string]map[string]float64 {
	out := make(map[string]map[string]float64, g.NodeCount())
	for _, v := range g.Nodes() {
		preds := map[string]float64{}
		for _, e := range g.InEdges(v) {
			preds[e.V] += edgeLabel(g, e.V, e.W, e.Name).Float("weight")
		}
		out[v] = preds
	}
	return out
}

// intersectRect finds the point where the segment from the centre of rect to
// point leaves the rectangle. Upstream throws when point equals the centre; we
// return the centre instead so malformed input cannot stop a layout.
func intersectRect(rect Attributes, point Point) Point {
	x := rect.Float("x")
	y := rect.Float("y")
	dx := point.X - x
	dy := point.Y - y
	w := rect.Float("width") / 2
	h := rect.Float("height") / 2
	if dx == 0 && dy == 0 {
		return Point{X: x, Y: y}
	}
	var sx, sy float64
	if math.Abs(dy)*w > math.Abs(dx)*h {
		if dy < 0 {
			h = -h
		}
		sx = (h * dx) / dy
		sy = h
	} else {
		if dx < 0 {
			w = -w
		}
		sx = w
		sy = (w * dy) / dx
	}
	return Point{X: x + sx, Y: y + sy}
}

// buildLayerMatrix returns layering[rank][order] = node id. Layers are padded
// with "" for holes, mirroring the sparse arrays of the JS implementation.
func buildLayerMatrix(g *graph.Graph) [][]string {
	layering := make([][]string, maxRank(g)+1)
	for _, v := range g.Nodes() {
		label := nodeLabelOf(g, v)
		if !label.Has("rank") || !label.Has("order") {
			// Upstream assigns layering[rank][order]; with an undefined order that
			// becomes a non-index property which every lodash array iteration
			// ignores, so such nodes are simply not part of the layering (this is
			// what keeps subgraph nodes out of the layers).
			continue
		}
		rank := label.Float("rank")
		order := label.Float("order")
		if rank != math.Trunc(rank) || order != math.Trunc(order) {
			// JavaScript would attach this as a non-index property, which all
			// array iterations skip.
			continue
		}
		ri, oi := int(rank), int(order)
		if ri < 0 || ri >= len(layering) || oi < 0 {
			continue
		}
		for len(layering[ri]) <= oi {
			layering[ri] = append(layering[ri], "")
		}
		layering[ri][oi] = v
	}
	return layering
}

// forEachLayerNode visits the nodes of one (possibly sparse) layer, skipping
// holes the way _.forEach skips them.
func forEachLayerNode(layer []string, fn func(v string, i int)) {
	for i, v := range layer {
		if v == "" {
			continue
		}
		fn(v, i)
	}
}

// normalizeRanks shifts every rank so that the minimum rank becomes 0.
func normalizeRanks(g *graph.Graph) {
	min := math.Inf(1)
	for _, v := range g.Nodes() {
		if r := nodeLabelOf(g, v).Float("rank"); r < min {
			min = r
		}
	}
	if math.IsInf(min, 1) {
		return
	}
	for _, v := range g.Nodes() {
		label := nodeLabelOf(g, v)
		if label.Has("rank") {
			label.Set("rank", label.Float("rank")-min)
		}
	}
}

// removeEmptyRanks compacts the rank space, keeping every nodeRankFactor-th
// rank (used to leave room for the nesting graph ranks).
func removeEmptyRanks(g *graph.Graph) {
	offset := math.Inf(1)
	for _, v := range g.Nodes() {
		if r := nodeLabelOf(g, v).Float("rank"); r < offset {
			offset = r
		}
	}
	if math.IsInf(offset, 1) {
		return
	}
	layers := map[int][]string{}
	for _, v := range g.Nodes() {
		rank := nodeLabelOf(g, v).Float("rank") - offset
		if rank != math.Trunc(rank) {
			// Non-index property in JS: never visited.
			continue
		}
		ri := int(rank)
		layers[ri] = append(layers[ri], v)
	}
	delta := 0
	nodeRankFactor := g.Graph().(Attributes).Float("nodeRankFactor")
	if nodeRankFactor <= 0 {
		nodeRankFactor = 1
	}
	maxLayer := -1
	for r := range layers {
		if r > maxLayer {
			maxLayer = r
		}
	}
	for i := 0; i <= maxLayer; i++ {
		vs, ok := layers[i]
		if !ok {
			if float64(i)/nodeRankFactor != math.Trunc(float64(i)/nodeRankFactor) {
				delta--
			}
			continue
		}
		if delta != 0 {
			for _, v := range vs {
				label := nodeLabelOf(g, v)
				label.Set("rank", label.Float("rank")+float64(delta))
			}
		}
	}
}

// addBorderNode adds a zero sized border dummy node (util.addBorderNode).
func addBorderNode(g *graph.Graph, prefix string) string {
	return addDummyNode(g, "border", Attributes{"width": 0.0, "height": 0.0}, prefix)
}

// addBorderNodeRO adds a zero sized border dummy node with rank and order.
func addBorderNodeRO(g *graph.Graph, prefix string, rank, order int) string {
	return addDummyNode(g, "border", Attributes{
		"width":  0.0,
		"height": 0.0,
		"rank":   float64(rank),
		"order":  float64(order),
	}, prefix)
}

// maxRank returns the largest rank in g (0 when there is none).
func maxRank(g *graph.Graph) int {
	max := 0
	for _, v := range g.Nodes() {
		rank := nodeLabelOf(g, v).Float("rank")
		if rank == math.Trunc(rank) && int(rank) > max {
			max = int(rank)
		}
	}
	return max
}

// partition splits items into (accepted, rejected).
func partition[T any](items []T, fn func(T) bool) (lhs, rhs []T) {
	for _, item := range items {
		if fn(item) {
			lhs = append(lhs, item)
		} else {
			rhs = append(rhs, item)
		}
	}
	return lhs, rhs
}

// time runs fn and prints how long it took, mirroring dagre's util.time.
func timeIt(name string, fn func()) {
	start := time.Now()
	defer func() {
		fmt.Fprintf(os.Stdout, "%s time: %dms\n", name, time.Since(start).Milliseconds())
	}()
	fn()
}

// notime runs fn without timing it.
func notime(name string, fn func()) { fn() }

// truthyNumber mirrors JavaScript truthiness for numbers: 0 and NaN are false.
func truthyNumber(v float64) bool { return v != 0 && !math.IsNaN(v) }

// jsKeyOrder reorders keys like a JavaScript object: canonical array indices
// ascending first, then the rest in insertion order.
func jsKeyOrder(keys []string) []string {
	var idx, rest []string
	for _, k := range keys {
		if isArrayIndexKey(k) {
			idx = append(idx, k)
		} else {
			rest = append(rest, k)
		}
	}
	if len(idx) == 0 {
		return keys
	}
	sort.Slice(idx, func(i, j int) bool {
		a, _ := strconv.ParseUint(idx[i], 10, 64)
		b, _ := strconv.ParseUint(idx[j], 10, 64)
		return a < b
	})
	return append(idx, rest...)
}

func isArrayIndexKey(k string) bool {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < 4294967295
}

// nodeLabelOf returns the node label as Attributes, creating an empty map
// when a layout-internal node was inserted without one (dummy and cluster
// nodes). Without this, a later Set on a nil map panics.
func nodeLabelOf(g *graph.Graph, v string) Attributes {
	attrs, ok := g.Node(v).(Attributes)
	if ok && attrs != nil {
		return attrs
	}
	attrs = Attributes{}
	if g.HasNode(v) {
		g.SetNode(v, attrs)
	}
	return attrs
}

// edgeLabel returns the label of edge (v, w) / name as Attributes, creating an
// empty map when an internal edge was inserted without one.
func edgeLabel(g *graph.Graph, v, w, name string) Attributes {
	attrs, ok := g.Edge(v, w, name).(Attributes)
	if ok && attrs != nil {
		return attrs
	}
	attrs = Attributes{}
	if g.HasEdge(v, w, name) {
		g.SetEdge(v, w, attrs, name)
	}
	return attrs
}

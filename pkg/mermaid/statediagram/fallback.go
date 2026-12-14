package statediagram

import (
	"math"

	"liyp.cc/cofellow/pkg/mermaid/dagre"
	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// layoutRun runs dagre and converts an internal failure into an error,
// recovering from panics so a diagram can never crash the caller.
func layoutRun(g *graph.Graph, opts dagre.Options) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errLayoutFallback
		}
	}()
	return dagre.Layout(g, opts)
}

// errLayoutFallback reports that dagre could not lay the graph out and that
// the simple layered fallback was used instead.
var errLayoutFallback = errorString("dagre layout unavailable")

type errorString string

func (e errorString) Error() string { return string(e) }

// fallbackLayout places nodes on a grid of ranks derived from the graph's
// longest path layering. It is only used when dagre reports an error, so a
// diagram is still drawn instead of failing the whole render.
func fallbackLayout(g *graph.Graph, horizontal bool, nodeSep, rankSep float64) {
	if nodeSep <= 0 {
		nodeSep = 40
	}
	if rankSep <= 0 {
		rankSep = 60
	}
	nodes := g.Nodes()
	rank := make(map[string]int, len(nodes))
	visiting := make(map[string]bool, len(nodes))
	var visit func(v string) int
	visit = func(v string) int {
		if r, ok := rank[v]; ok {
			return r
		}
		if visiting[v] {
			return 0
		}
		visiting[v] = true
		best := 0
		for _, pred := range g.Predecessors(v) {
			if cand := visit(pred) + 1; cand > best {
				best = cand
			}
		}
		visiting[v] = false
		rank[v] = best
		return best
	}
	maxRank := 0
	for _, v := range nodes {
		if r := visit(v); r > maxRank {
			maxRank = r
		}
	}
	byRank := make([][]string, maxRank+1)
	for _, v := range nodes {
		byRank[rank[v]] = append(byRank[rank[v]], v)
	}

	// Clusters are sized after their children, so measure leaves first.
	size := func(v string) (float64, float64) {
		if lbl, ok := g.Node(v).(*dagre.NodeLabel); ok && lbl != nil {
			w, h := lbl.Width, lbl.Height
			if w <= 0 {
				w = 80
			}
			if h <= 0 {
				h = 40
			}
			return w, h
		}
		return 80, 40
	}
	mainOffset := 0.0
	for _, layer := range byRank {
		cross := 0.0
		layerDepth := 0.0
		for _, v := range layer {
			w, h := size(v)
			lbl := g.Node(v).(*dagre.NodeLabel)
			if lbl == nil {
				continue
			}
			if horizontal {
				lbl.X, lbl.Y = mainOffset+h/2, cross+w/2
				cross += w + nodeSep
				layerDepth = math.Max(layerDepth, h)
			} else {
				lbl.X, lbl.Y = cross+w/2, mainOffset+h/2
				cross += w + nodeSep
				layerDepth = math.Max(layerDepth, h)
			}
		}
		mainOffset += layerDepth + rankSep
	}

	// Grow cluster boxes around their children (innermost first).
	for i := len(nodes) - 1; i >= 0; i-- {
		v := nodes[i]
		children := g.Children(v)
		if len(children) == 0 {
			continue
		}
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		for _, c := range children {
			clbl, ok := g.Node(c).(*dagre.NodeLabel)
			if !ok || clbl == nil {
				continue
			}
			minX = math.Min(minX, clbl.X-clbl.Width/2)
			maxX = math.Max(maxX, clbl.X+clbl.Width/2)
			minY = math.Min(minY, clbl.Y-clbl.Height/2)
			maxY = math.Max(maxY, clbl.Y+clbl.Height/2)
		}
		if math.IsInf(minX, 1) {
			continue
		}
		const pad = 24.0
		lbl, ok := g.Node(v).(*dagre.NodeLabel)
		if !ok || lbl == nil {
			continue
		}
		lbl.Width = maxX - minX + 2*pad
		lbl.Height = maxY - minY + 2*pad
		lbl.X = (minX + maxX) / 2
		lbl.Y = (minY + maxY) / 2
	}

	// Straight routes between node centres.
	for _, e := range g.Edges() {
		lbl, ok := g.Edge(e.V, e.W, e.Name).(*dagre.EdgeLabel)
		if !ok || lbl == nil {
			continue
		}
		from, ok1 := g.Node(e.V).(*dagre.NodeLabel)
		to, ok2 := g.Node(e.W).(*dagre.NodeLabel)
		if !ok1 || !ok2 || from == nil || to == nil {
			continue
		}
		if e.V == e.W {
			loop := selfLoopPoints(from)
			pts := make([]dagre.Point, 0, len(loop))
			for _, p := range loop {
				pts = append(pts, dagre.Point{X: p.x, Y: p.y})
			}
			lbl.Points = pts
			continue
		}
		lbl.Points = []dagre.Point{{X: from.X, Y: from.Y}, {X: to.X, Y: to.Y}}
		lbl.X = (from.X + to.X) / 2
		lbl.Y = (from.Y + to.Y) / 2
		lbl.HasXY = true
	}
}

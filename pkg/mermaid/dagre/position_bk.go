package dagre

import (
	"math"
	"sort"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// Ported from src/dagre/position/bk.js (Brandes-Köpf horizontal coordinate
// assignment).

// conflicts is the conflict marker set: conflicts[v][w] means the pair (v, w)
// must not be vertically aligned.
type conflicts map[string]map[string]bool

func addConflict(conflicts conflicts, v, w string) {
	if v > w {
		v, w = w, v
	}
	set, ok := conflicts[v]
	if !ok {
		set = map[string]bool{}
		conflicts[v] = set
	}
	set[w] = true
}

func hasConflict(conflicts conflicts, v, w string) bool {
	if v > w {
		v, w = w, v
	}
	return conflicts[v][w]
}

// findType1Conflicts marks conflicts that come from inner segments in the
// previous layer.
func findType1Conflicts(g *graph.Graph, layering [][]string) conflicts {
	conflicts := conflicts{}
	visitLayer := func(prevLayer, layer []string) {
		k0 := 0
		scanPos := 0
		prevLayerLength := len(prevLayer)
		lastNode := lastLayerNode(layer)
		for i, v := range layer {
			if v == "" {
				continue
			}
			w := findOtherInnerSegmentNode(g, v)
			k1 := prevLayerLength
			if w != "" {
				k1 = nodeLabelOf(g, w).Int("order")
			}
			if w != "" || v == lastNode {
				for _, scanNode := range layer[min(scanPos, len(layer)):min(i+1, len(layer))] {
					if scanNode == "" {
						continue
					}
					for _, u := range g.Predecessors(scanNode) {
						uLabel := nodeLabelOf(g, u)
						uPos := uLabel.Int("order")
						if (uPos < k0 || k1 < uPos) && !(uLabel.Bool("dummy") && nodeLabelOf(g, scanNode).Bool("dummy")) {
							addConflict(conflicts, u, scanNode)
						}
					}
				}
				scanPos = i + 1
				k0 = k1
			}
		}
	}
	for i := 1; i < len(layering); i++ {
		visitLayer(layering[i-1], layering[i])
	}
	return conflicts
}

// findType2Conflicts marks conflicts that come from non-inner segments
// crossing subgraph borders.
func findType2Conflicts(g *graph.Graph, layering [][]string) conflicts {
	conflicts := conflicts{}
	scan := func(south []string, southPos, southEnd int, prevNorthBorder, nextNorthBorder int) {
		for i := southPos; i < southEnd && i < len(south); i++ {
			v := south[i]
			if v == "" || !nodeLabelOf(g, v).Bool("dummy") {
				continue
			}
			for _, u := range g.Predecessors(v) {
				uNode := nodeLabelOf(g, u)
				if uNode.Bool("dummy") && (uNode.Int("order") < prevNorthBorder || uNode.Int("order") > nextNorthBorder) {
					addConflict(conflicts, u, v)
				}
			}
		}
	}
	visitLayer := func(north, south []string) {
		prevNorthPos := -1
		nextNorthPos := 0
		southPos := 0
		for southLookahead, v := range south {
			if v != "" && nodeLabelOf(g, v).Str("dummy") == "border" {
				predecessors := g.Predecessors(v)
				if len(predecessors) > 0 {
					nextNorthPos = nodeLabelOf(g, predecessors[0]).Int("order")
					scan(south, southPos, southLookahead, prevNorthPos, nextNorthPos)
					southPos = southLookahead
					prevNorthPos = nextNorthPos
				}
			}
			scan(south, southPos, len(south), nextNorthPos, len(north))
		}
	}
	for i := 1; i < len(layering); i++ {
		visitLayer(layering[i-1], layering[i])
	}
	return conflicts
}

// findOtherInnerSegmentNode returns a dummy predecessor of v, if any.
func findOtherInnerSegmentNode(g *graph.Graph, v string) string {
	if !nodeLabelOf(g, v).Bool("dummy") {
		return ""
	}
	for _, u := range g.Predecessors(v) {
		if nodeLabelOf(g, u).Bool("dummy") {
			return u
		}
	}
	return ""
}

// verticalAlignment aligns nodes with their median neighbor where possible.
func verticalAlignment(g *graph.Graph, layering [][]string, conflicts conflicts, neighborFn func(v string) []string) (root, align map[string]string) {
	root = map[string]string{}
	align = map[string]string{}
	pos := map[string]int{}
	for _, layer := range layering {
		for order, v := range layer {
			if v == "" {
				continue
			}
			root[v] = v
			align[v] = v
			pos[v] = order
		}
	}
	for _, layer := range layering {
		prevIdx := -1
		for _, v := range layer {
			if v == "" {
				continue
			}
			ws := neighborFn(v)
			if len(ws) == 0 {
				continue
			}
			sort.SliceStable(ws, func(i, j int) bool { return pos[ws[i]] < pos[ws[j]] })
			mp := float64(len(ws)-1) / 2
			for i, il := int(math.Floor(mp)), int(math.Ceil(mp)); i <= il; i++ {
				w := ws[i]
				if align[v] == v && prevIdx < pos[w] && !hasConflict(conflicts, v, w) {
					align[w] = v
					align[v] = root[w]
					root[v] = root[w]
					prevIdx = pos[w]
				}
			}
		}
	}
	return root, align
}

// horizontalCompaction assigns x coordinates to every block.
func horizontalCompaction(g *graph.Graph, layering [][]string, root, align map[string]string, reverseSep bool) map[string]float64 {
	blockGraph := buildBlockGraph(g, layering, root, reverseSep)
	xs := map[string]float64{}
	borderType := "borderRight"
	if reverseSep {
		borderType = "borderLeft"
	}

	iterate := func(setXsFunc func(elem string), nextNodesFunc func(elem string) []string) {
		stack := blockGraph.Nodes()
		visited := map[string]bool{}
		for len(stack) > 0 {
			elem := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if elem == "" {
				continue
			}
			if visited[elem] {
				setXsFunc(elem)
				continue
			}
			visited[elem] = true
			stack = append(stack, elem)
			stack = append(stack, nextNodesFunc(elem)...)
		}
	}

	pass1 := func(elem string) {
		max := 0.0
		for _, e := range blockGraph.InEdges(elem) {
			if candidate := xs[e.V] + number(blockGraph.Edge(e.V, e.W, e.Name)); candidate > max {
				max = candidate
			}
		}
		xs[elem] = max
	}
	pass2 := func(elem string) {
		min := math.Inf(1)
		for _, e := range blockGraph.OutEdges(elem) {
			if candidate := xs[e.W] - number(blockGraph.Edge(e.V, e.W, e.Name)); candidate < min {
				min = candidate
			}
		}
		node := nodeLabelOf(g, elem)
		if !math.IsInf(min, 1) && node.Str("borderType") != borderType {
			if min > xs[elem] {
				xs[elem] = min
			}
		}
	}
	iterate(pass1, blockGraph.Predecessors)
	iterate(pass2, blockGraph.Successors)

	for v := range align {
		xs[v] = xs[root[v]]
	}
	return xs
}

// buildBlockGraph builds the graph of aligned blocks with minimum separation
// constraints between neighbours of a layer.
func buildBlockGraph(g *graph.Graph, layering [][]string, root map[string]string, reverseSep bool) *graph.Graph {
	blockGraph := graph.New()
	graphLabel := graphLabelOf(g)
	sepFn := sep(graphLabel.Float("nodesep"), graphLabel.Float("edgesep"), reverseSep)
	for _, layer := range layering {
		u := ""
		for _, v := range layer {
			if v == "" {
				continue
			}
			vRoot := root[v]
			blockGraph.SetNode(vRoot, nil)
			if u != "" {
				uRoot := root[u]
				prevMax := 0.0
				if prev, ok := blockGraph.Edge(uRoot, vRoot).(float64); ok {
					prevMax = prev
				}
				blockGraph.SetEdge(uRoot, vRoot, math.Max(sepFn(g, v, u), prevMax))
			}
			u = v
		}
	}
	return blockGraph
}

// findSmallestWidthAlignment returns the name of the alignment with the
// smallest overall width.
func findSmallestWidthAlignment(g *graph.Graph, xss map[string]map[string]float64) string {
	best := "ul"
	bestWidth := math.Inf(1)
	first := true
	for _, name := range []string{"ul", "ur", "dl", "dr"} {
		xs, ok := xss[name]
		if !ok {
			continue
		}
		max, min := math.Inf(-1), math.Inf(1)
		for v, x := range xs {
			halfWidth := nodeLabelOf(g, v).Float("width") / 2
			if x+halfWidth > max {
				max = x + halfWidth
			}
			if x-halfWidth < min {
				min = x - halfWidth
			}
		}
		if w := max - min; first || w < bestWidth {
			best = name
			bestWidth = w
			first = false
		}
	}
	return best
}

// alignCoordinates shifts the other alignments so that their extremes match
// the smallest-width alignment.
func alignCoordinates(xss map[string]map[string]float64, alignTo string) {
	alignToMap := xss[alignTo]
	alignToMin, alignToMax := math.Inf(1), math.Inf(-1)
	for _, x := range alignToMap {
		if x < alignToMin {
			alignToMin = x
		}
		if x > alignToMax {
			alignToMax = x
		}
	}
	for _, vert := range []string{"u", "d"} {
		for _, horiz := range []string{"l", "r"} {
			alignment := vert + horiz
			xs, ok := xss[alignment]
			if !ok || alignment == alignTo {
				continue
			}
			xsMin, xsMax := math.Inf(1), math.Inf(-1)
			for _, x := range xs {
				if x < xsMin {
					xsMin = x
				}
				if x > xsMax {
					xsMax = x
				}
			}
			delta := alignToMax - xsMax
			if horiz == "l" {
				delta = alignToMin - xsMin
			}
			if delta != 0 {
				shifted := make(map[string]float64, len(xs))
				for v, x := range xs {
					shifted[v] = x + delta
				}
				xss[alignment] = shifted
			}
		}
	}
}

// balance averages the four alignments (or returns the requested one).
func balance(xss map[string]map[string]float64, align string) map[string]float64 {
	out := make(map[string]float64, len(xss["ul"]))
	for v := range xss["ul"] {
		if align != "" {
			out[v] = xss[strings.ToLower(align)][v]
			continue
		}
		xs := []float64{xss["ul"][v], xss["ur"][v], xss["dl"][v], xss["dr"][v]}
		sort.Float64s(xs)
		out[v] = (xs[1] + xs[2]) / 2
	}
	return out
}

// positionX assigns the final x coordinate of every node.
func positionX(g *graph.Graph) map[string]float64 {
	layering := buildLayerMatrix(g)
	type1 := findType1Conflicts(g, layering)
	type2 := findType2Conflicts(g, layering)
	for v, set := range type2 {
		for w := range set {
			addConflict(type1, v, w)
		}
	}
	conflictSet := type1

	xss := map[string]map[string]float64{}
	for _, vert := range []string{"u", "d"} {
		adjustedLayering := layering
		if vert == "d" {
			adjustedLayering = reverseLayering(layering)
		}
		for _, horiz := range []string{"l", "r"} {
			if horiz == "r" {
				adjustedLayering = reverseInnerLayering(adjustedLayering)
			}
			neighborFn := g.Predecessors
			if vert == "d" {
				neighborFn = g.Successors
			}
			root, align := verticalAlignment(g, adjustedLayering, conflictSet, neighborFn)
			xs := horizontalCompaction(g, adjustedLayering, root, align, horiz == "r")
			if horiz == "r" {
				negated := make(map[string]float64, len(xs))
				for v, x := range xs {
					negated[v] = -x
				}
				xs = negated
			}
			xss[vert+horiz] = xs
		}
	}

	smallestWidth := findSmallestWidthAlignment(g, xss)
	alignCoordinates(xss, smallestWidth)
	return balance(xss, graphLabelOf(g).Str("align"))
}

// sep returns the minimum separation between nodes v and w.
func sep(nodeSep, edgeSep float64, reverseSep bool) func(g *graph.Graph, v, w string) float64 {
	return func(g *graph.Graph, v, w string) float64 {
		vLabel := nodeLabelOf(g, v)
		wLabel := nodeLabelOf(g, w)
		sum := vLabel.Float("width") / 2
		if vLabel.Has("labelpos") {
			delta := 0.0
			switch strings.ToLower(vLabel.Str("labelpos")) {
			case "l":
				delta = -vLabel.Float("width") / 2
			case "r":
				delta = vLabel.Float("width") / 2
			}
			if delta != 0 {
				if reverseSep {
					sum += delta
				} else {
					sum -= delta
				}
			}
		}
		if vLabel.Bool("dummy") {
			sum += edgeSep / 2
		} else {
			sum += nodeSep / 2
		}
		if wLabel.Bool("dummy") {
			sum += edgeSep / 2
		} else {
			sum += nodeSep / 2
		}
		sum += wLabel.Float("width") / 2
		if wLabel.Has("labelpos") {
			delta := 0.0
			switch strings.ToLower(wLabel.Str("labelpos")) {
			case "l":
				delta = wLabel.Float("width") / 2
			case "r":
				delta = -wLabel.Float("width") / 2
			}
			if delta != 0 {
				if reverseSep {
					sum += delta
				} else {
					sum -= delta
				}
			}
		}
		return sum
	}
}

// width returns the width of a node.
func width(g *graph.Graph, v string) float64 { return nodeLabelOf(g, v).Float("width") }

/* === helpers ================ */

// lastLayerNode returns the last non-empty entry of a (sparse) layer.
func lastLayerNode(layer []string) string {
	last := ""
	for _, v := range layer {
		if v != "" {
			last = v
		}
	}
	return last
}

func reverseLayering(layering [][]string) [][]string {
	out := make([][]string, len(layering))
	for i, layer := range layering {
		out[len(layering)-1-i] = layer
	}
	return out
}

// reverseInnerLayering mirrors `_.map(layering, inner => _.values(inner).reverse())`:
// holes are dropped before reversing, so the result is dense.
func reverseInnerLayering(layering [][]string) [][]string {
	out := make([][]string, len(layering))
	for i, layer := range layering {
		dense := make([]string, 0, len(layer))
		for j := len(layer) - 1; j >= 0; j-- {
			if layer[j] == "" {
				continue
			}
			dense = append(dense, layer[j])
		}
		out[i] = dense
	}
	return out
}

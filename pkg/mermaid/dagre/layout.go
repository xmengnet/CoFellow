package dagre

import (
	"errors"
	"math"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/graph"
)

// errNilGraph is returned by Layout/LayoutSize for a nil graph.
var errNilGraph = errors.New("dagre: nil graph")

// Ported from src/dagre/layout.js.

// Layout runs the dagre layout on g and writes the results back into the node
// and edge labels that g holds (see the package comment for which label types
// are supported). The graph label receives the layout size when it is writable;
// LayoutSize returns it in any case.
func Layout(g *graph.Graph, opts Options) error {
	_, _, err := LayoutSize(g, opts)
	return err
}

// LayoutSize is Layout plus the resulting drawing size (dagre's
// graph().width/height, i.e. including the configured margins).
func LayoutSize(g *graph.Graph, opts Options) (width, height float64, err error) {
	if g == nil {
		return 0, 0, errNilGraph
	}
	timing := notime
	if opts.DebugTiming {
		timing = timeIt
	}
	var layoutGraph *graph.Graph
	var buildErr error
	timing("layout", func() {
		timing("  buildLayoutGraph", func() {
			layoutGraph, buildErr = buildLayoutGraph(g, opts)
		})
		if buildErr != nil {
			return
		}
		timing("  runLayout", func() { runLayout(layoutGraph, timing) })
		timing("  updateInputGraph", func() { updateInputGraph(g, layoutGraph) })
	})
	if buildErr != nil {
		return 0, 0, buildErr
	}
	return graphLabelOf(layoutGraph).Float("width"), graphLabelOf(layoutGraph).Float("height"), nil
}

// runLayout runs the layout pipeline in the upstream order.
func runLayout(g *graph.Graph, timing func(string, func())) {
	timing("    makeSpaceForEdgeLabels", func() { makeSpaceForEdgeLabels(g) })
	timing("    removeSelfEdges", func() { removeSelfEdges(g) })
	timing("    acyclic", func() { acyclicRun(g) })
	timing("    nestingGraph.run", func() { nestingGraphRun(g) })
	timing("    rank", func() { rank(asNonCompoundGraph(g)) })
	timing("    injectEdgeLabelProxies", func() { injectEdgeLabelProxies(g) })
	timing("    removeEmptyRanks", func() { removeEmptyRanks(g) })
	timing("    nestingGraph.cleanup", func() { nestingGraphCleanup(g) })
	timing("    normalizeRanks", func() { normalizeRanks(g) })
	timing("    assignRankMinMax", func() { assignRankMinMax(g) })
	timing("    removeEdgeLabelProxies", func() { removeEdgeLabelProxies(g) })
	timing("    normalize.run", func() { normalizeRun(g) })
	timing("    parentDummyChains", func() { parentDummyChains(g) })
	timing("    addBorderSegments", func() { addBorderSegments(g) })
	timing("    order", func() { order(g) })
	timing("    insertSelfEdges", func() { insertSelfEdges(g) })
	timing("    adjustCoordinateSystem", func() { coordinateSystemAdjust(g) })
	timing("    position", func() { position(g) })
	timing("    positionSelfEdges", func() { positionSelfEdges(g) })
	timing("    removeBorderNodes", func() { removeBorderNodes(g) })
	timing("    normalize.undo", func() { normalizeUndo(g) })
	timing("    fixupEdgeLabelCoords", func() { fixupEdgeLabelCoords(g) })
	timing("    undoCoordinateSystem", func() { coordinateSystemUndo(g) })
	timing("    translateGraph", func() { translateGraph(g) })
	timing("    assignNodeIntersects", func() { assignNodeIntersects(g) })
	timing("    reversePoints", func() { reversePointsForReversedEdges(g) })
	timing("    acyclic.undo", func() { acyclicUndo(g) })
}

// updateInputGraph copies the coordinates of the layout graph back into the
// caller's labels, like upstream's updateInputGraph.
func updateInputGraph(inputGraph, layoutGraph *graph.Graph) {
	for _, v := range inputGraph.Nodes() {
		inputLabel := inputGraph.Node(v)
		if inputLabel == nil {
			continue
		}
		layoutLabel := nodeLabelOf(layoutGraph, v)
		applyNodeResult(inputLabel, layoutLabel, len(layoutGraph.Children(v)) > 0)
	}
	for _, e := range inputGraph.Edges() {
		inputLabel := inputGraph.Edge(e.V, e.W, e.Name)
		if inputLabel == nil {
			continue
		}
		layoutEdge, ok := layoutGraph.Edge(e.V, e.W, e.Name).(Attributes)
		if !ok {
			// Reversed edges are stored the other way round until acyclicUndo
			// runs; upstream would crash here, we simply skip.
			continue
		}
		applyEdgeResult(inputLabel, layoutEdge)
	}
	label := graphLabelOf(layoutGraph)
	writeGraphResult(inputGraph.Graph(), label.Float("width"), label.Float("height"))
}

// buildLayoutGraph converts the caller's graph into the multigraph/compound
// graph dagre works on, applying the dagre defaults.
func buildLayoutGraph(inputGraph *graph.Graph, opts Options) (*graph.Graph, error) {
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})

	inputLabel, err := canonicalize(inputGraph.Graph())
	if err != nil {
		return nil, err
	}

	// _.merge({}, graphDefaults, selectNumberAttrs(graph, graphNumAttrs), _.pick(graph, graphAttrs))
	label := Attributes{
		"ranksep": 50.0,
		"edgesep": 20.0,
		"nodesep": 50.0,
		"rankdir": "tb",
	}
	for _, key := range []string{"nodesep", "edgesep", "ranksep", "marginx", "marginy"} {
		if v, ok := inputLabel.Get(key); ok {
			label.Set(key, number(v))
		}
	}
	for _, key := range []string{"acyclicer", "ranker", "rankdir", "align"} {
		if inputLabel.Has(key) {
			label.Set(key, inputLabel.Str(key))
		}
	}
	// Options win over the graph label, which wins over the dagre defaults.
	if opts.Rankdir != "" {
		label.Set("rankdir", opts.Rankdir)
	}
	if opts.Nodesep != 0 {
		label.Set("nodesep", opts.Nodesep)
	}
	if opts.Ranksep != 0 {
		label.Set("ranksep", opts.Ranksep)
	}
	if opts.Edgesep != 0 {
		label.Set("edgesep", opts.Edgesep)
	}
	if opts.MarginX != 0 {
		label.Set("marginx", opts.MarginX)
	}
	if opts.MarginY != 0 {
		label.Set("marginy", opts.MarginY)
	}
	if opts.Ranker != "" {
		label.Set("ranker", opts.Ranker)
	}
	if opts.Acyclicer != "" {
		label.Set("acyclicer", opts.Acyclicer)
	}
	if opts.Align != "" {
		label.Set("align", opts.Align)
	}
	g.SetGraph(label)

	for _, v := range inputGraph.Nodes() {
		node, err := canonicalize(inputGraph.Node(v))
		if err != nil {
			return nil, err
		}
		// _.defaults(selectNumberAttrs(node, nodeNumAttrs), nodeDefaults)
		attrs := Attributes{"width": 0.0, "height": 0.0}
		for key, value := range selectNumberAttrs(node, []string{"width", "height"}) {
			attrs.Set(key, value)
		}
		g.SetNode(v, attrs)
		if parent := inputGraph.Parent(v); parent != "" {
			g.SetParent(v, parent)
		}
	}

	for _, e := range inputGraph.Edges() {
		edge, err := canonicalize(inputGraph.Edge(e.V, e.W, e.Name))
		if err != nil {
			return nil, err
		}
		// _.merge({}, edgeDefaults, selectNumberAttrs(edge, edgeNumAttrs), _.pick(edge, edgeAttrs))
		attrs := Attributes{
			"minlen":      1.0,
			"weight":      1.0,
			"width":       0.0,
			"height":      0.0,
			"labeloffset": 10.0,
			"labelpos":    "r",
		}
		for key, value := range selectNumberAttrs(edge, []string{"minlen", "weight", "width", "height", "labeloffset"}) {
			attrs.Set(key, value)
		}
		if edge.Has("labelpos") {
			attrs.Set("labelpos", edge.Str("labelpos"))
		}
		g.SetEdge(e.V, e.W, attrs, e.Name)
	}
	return g, nil
}

// makeSpaceForEdgeLabels doubles minlen and the rank separation to leave room
// for edge labels.
func makeSpaceForEdgeLabels(g *graph.Graph) {
	graphLabel := graphLabelOf(g)
	graphLabel.Set("ranksep", graphLabel.Float("ranksep")/2)
	for _, e := range g.Edges() {
		edge := edgeLabel(g, e.V, e.W, e.Name)
		edge.Set("minlen", edge.Float("minlen")*2)
		if strings.ToLower(edge.Str("labelpos")) != "c" {
			// Upstream compares the rankdir case sensitively here, which is why
			// 'tb' (the dagre default) and 'TB' behave differently for labelled
			// edges. Kept as-is.
			if graphLabel.Str("rankdir") == "TB" || graphLabel.Str("rankdir") == "BT" {
				edge.Set("width", edge.Float("width")+edge.Float("labeloffset"))
			} else {
				edge.Set("height", edge.Float("height")+edge.Float("labeloffset"))
			}
		}
	}
}

// injectEdgeLabelProxies adds a proxy node on the middle rank of every edge
// that carries a label, so the ranker accounts for the label size.
func injectEdgeLabelProxies(g *graph.Graph) {
	for _, e := range g.Edges() {
		edge := edgeLabel(g, e.V, e.W, e.Name)
		if edge.Float("width") != 0 && edge.Float("height") != 0 {
			v := nodeLabelOf(g, e.V)
			w := nodeLabelOf(g, e.W)
			label := Attributes{
				"rank": (w.Float("rank")-v.Float("rank"))/2 + v.Float("rank"),
				"e":    e,
			}
			addDummyNode(g, "edge-proxy", label, "_ep")
		}
	}
}

// assignRankMinMax records the rank span of every subgraph.
func assignRankMinMax(g *graph.Graph) {
	maxRankValue := 0.0
	for _, v := range g.Nodes() {
		node := nodeLabelOf(g, v)
		if node.Has("borderTop") {
			node.Set("minRank", nodeLabelOf(g, node.Str("borderTop")).Float("rank"))
			node.Set("maxRank", nodeLabelOf(g, node.Str("borderBottom")).Float("rank"))
			if node.Float("maxRank") > maxRankValue {
				maxRankValue = node.Float("maxRank")
			}
		}
	}
	graphLabelOf(g).Set("maxRank", maxRankValue)
}

// removeEdgeLabelProxies moves the proxy rank onto the edge as labelRank.
func removeEdgeLabelProxies(g *graph.Graph) {
	for _, v := range g.Nodes() {
		node := nodeLabelOf(g, v)
		if node.Str("dummy") == "edge-proxy" {
			if e, ok := node.Get("e"); ok {
				if edgeObj, ok := e.(graph.EdgeRef); ok {
					edgeLabel(g, edgeObj.V, edgeObj.W, edgeObj.Name).Set("labelRank", node.Float("rank"))
				}
			}
			g.RemoveNode(v)
		}
	}
}

// translateGraph shifts everything so the drawing starts at the margin.
func translateGraph(g *graph.Graph) {
	minX := math.Inf(1)
	maxX := 0.0
	minY := math.Inf(1)
	maxY := 0.0
	graphLabel := graphLabelOf(g)
	marginX := graphLabel.Float("marginx")
	marginY := graphLabel.Float("marginy")

	getExtremes := func(attrs Attributes) {
		x := attrs.Float("x")
		y := attrs.Float("y")
		w := attrs.Float("width")
		h := attrs.Float("height")
		if x-w/2 < minX {
			minX = x - w/2
		}
		if x+w/2 > maxX {
			maxX = x + w/2
		}
		if y-h/2 < minY {
			minY = y - h/2
		}
		if y+h/2 > maxY {
			maxY = y + h/2
		}
	}
	for _, v := range g.Nodes() {
		getExtremes(nodeLabelOf(g, v))
	}
	for _, e := range g.Edges() {
		edge := edgeLabel(g, e.V, e.W, e.Name)
		if edge.Has("x") {
			getExtremes(edge)
		}
	}

	minX -= marginX
	minY -= marginY

	for _, v := range g.Nodes() {
		node := nodeLabelOf(g, v)
		node.Set("x", node.Float("x")-minX)
		node.Set("y", node.Float("y")-minY)
	}
	for _, e := range g.Edges() {
		edge := edgeLabel(g, e.V, e.W, e.Name)
		points := edge.Points("points")
		for i := range points {
			points[i].X -= minX
			points[i].Y -= minY
		}
		edge.SetPoints("points", points)
		if edge.Has("x") {
			edge.Set("x", edge.Float("x")-minX)
		}
		if edge.Has("y") {
			edge.Set("y", edge.Float("y")-minY)
		}
	}
	graphLabel.Set("width", maxX-minX+marginX)
	graphLabel.Set("height", maxY-minY+marginY)
}

// assignNodeIntersects moves the first and last point of every edge onto the
// border of its end nodes.
func assignNodeIntersects(g *graph.Graph) {
	for _, e := range g.Edges() {
		edge := edgeLabel(g, e.V, e.W, e.Name)
		nodeV := nodeLabelOf(g, e.V)
		nodeW := nodeLabelOf(g, e.W)
		points := edge.Points("points")
		var p1, p2 Point
		if len(points) == 0 {
			points = []Point{}
			p1 = Point{X: nodeW.Float("x"), Y: nodeW.Float("y")}
			p2 = Point{X: nodeV.Float("x"), Y: nodeV.Float("y")}
		} else {
			p1 = points[0]
			p2 = points[len(points)-1]
		}
		points = append([]Point{intersectRect(nodeV, p1)}, points...)
		points = append(points, intersectRect(nodeW, p2))
		edge.SetPoints("points", points)
	}
}

// fixupEdgeLabelCoords applies the label offset to edge labels.
func fixupEdgeLabelCoords(g *graph.Graph) {
	for _, e := range g.Edges() {
		edge := edgeLabel(g, e.V, e.W, e.Name)
		if !edge.Has("x") {
			continue
		}
		labelpos := edge.Str("labelpos")
		if labelpos == "l" || labelpos == "r" {
			edge.Set("width", edge.Float("width")-edge.Float("labeloffset"))
		}
		switch labelpos {
		case "l":
			edge.Set("x", edge.Float("x")-edge.Float("width")/2-edge.Float("labeloffset"))
		case "r":
			edge.Set("x", edge.Float("x")+edge.Float("width")/2+edge.Float("labeloffset"))
		}
	}
}

// reversePointsForReversedEdges restores the point order of edges that
// acyclicRun reversed.
func reversePointsForReversedEdges(g *graph.Graph) {
	for _, e := range g.Edges() {
		edge := edgeLabel(g, e.V, e.W, e.Name)
		if edge.Bool("reversed") {
			points := edge.Points("points")
			for i, j := 0, len(points)-1; i < j; i, j = i+1, j-1 {
				points[i], points[j] = points[j], points[i]
			}
			edge.SetPoints("points", points)
		}
	}
}

// removeBorderNodes shrinks every subgraph to its border nodes and removes the
// border dummies.
func removeBorderNodes(g *graph.Graph) {
	for _, v := range g.Nodes() {
		if len(g.Children(v)) == 0 {
			continue
		}
		node := nodeLabelOf(g, v)
		t := nodeLabelOf(g, node.Str("borderTop"))
		b := nodeLabelOf(g, node.Str("borderBottom"))
		l := nodeLabelOf(g, lastBorderNode(node, "borderLeft"))
		r := nodeLabelOf(g, lastBorderNode(node, "borderRight"))
		node.Set("width", math.Abs(r.Float("x")-l.Float("x")))
		node.Set("height", math.Abs(b.Float("y")-t.Float("y")))
		node.Set("x", l.Float("x")+node.Float("width")/2)
		node.Set("y", t.Float("y")+node.Float("height")/2)
	}
	for _, v := range g.Nodes() {
		if nodeLabelOf(g, v).Str("dummy") == "border" {
			g.RemoveNode(v)
		}
	}
}

// lastBorderNode returns the border node of the highest rank.
func lastBorderNode(node Attributes, prop string) string {
	raw, ok := node.Get(prop)
	if !ok {
		return ""
	}
	byRank, ok := raw.(map[int]string)
	if !ok {
		return ""
	}
	last := ""
	lastRank := 0
	first := true
	for rank, v := range byRank {
		if first || rank > lastRank {
			last = v
			lastRank = rank
			first = false
		}
	}
	return last
}

// selfEdge is the record removeSelfEdges stashes on the node label.
type selfEdge struct {
	e     graph.EdgeRef
	label Attributes
}

// removeSelfEdges takes self loops out of the graph and remembers them on the
// node so that insertSelfEdges can reinsert them as dummy nodes.
func removeSelfEdges(g *graph.Graph) {
	for _, e := range g.Edges() {
		if e.V != e.W {
			continue
		}
		node := nodeLabelOf(g, e.V)
		var edges []selfEdge
		if raw, ok := node.Get("selfEdges"); ok {
			if existing, ok := raw.([]selfEdge); ok {
				edges = existing
			}
		}
		edges = append(edges, selfEdge{e: e, label: edgeLabel(g, e.V, e.W, e.Name)})
		node.Set("selfEdges", edges)
		g.RemoveEdge(e.V, e.W, e.Name)
	}
}

// insertSelfEdges reinserts the self loops as dummy nodes ordered next to their
// node.
func insertSelfEdges(g *graph.Graph) {
	layers := buildLayerMatrix(g)
	for _, layer := range layers {
		orderShift := 0
		forEachLayerNode(layer, func(v string, i int) {
			node := nodeLabelOf(g, v)
			node.Set("order", float64(i+orderShift))
			var edges []selfEdge
			if raw, ok := node.Get("selfEdges"); ok {
				if existing, ok := raw.([]selfEdge); ok {
					edges = existing
				}
			}
			for _, se := range edges {
				orderShift++
				addDummyNode(g, "selfedge", Attributes{
					"width":  se.label.Float("width"),
					"height": se.label.Float("height"),
					"rank":   node.Float("rank"),
					"order":  float64(i + orderShift),
					"e":      se.e,
					"label":  se.label,
				}, "_se")
			}
			node.Delete("selfEdges")
		})
	}
}

// positionSelfEdges routes the self loops around the right side of their node.
func positionSelfEdges(g *graph.Graph) {
	for _, v := range g.Nodes() {
		node := nodeLabelOf(g, v)
		if node.Str("dummy") != "selfedge" {
			continue
		}
		e, _ := node.Get("e")
		edgeObj, ok := e.(graph.EdgeRef)
		if !ok {
			continue
		}
		label, _ := node.Get("label")
		labelAttrs, ok := label.(Attributes)
		if !ok {
			g.RemoveNode(v)
			continue
		}
		selfNode := nodeLabelOf(g, edgeObj.V)
		x := selfNode.Float("x") + selfNode.Float("width")/2
		y := selfNode.Float("y")
		dx := node.Float("x") - x
		dy := selfNode.Float("height") / 2
		g.SetEdge(edgeObj.V, edgeObj.W, labelAttrs, edgeObj.Name)
		g.RemoveNode(v)
		labelAttrs.SetPoints("points", []Point{
			{X: x + (2*dx)/3, Y: y - dy},
			{X: x + (5*dx)/6, Y: y - dy},
			{X: x + dx, Y: y},
			{X: x + (5*dx)/6, Y: y + dy},
			{X: x + (2*dx)/3, Y: y + dy},
		})
		labelAttrs.Set("x", node.Float("x"))
		labelAttrs.Set("y", node.Float("y"))
	}
}

// selectNumberAttrs keeps only the numeric attributes in attrs.
func selectNumberAttrs(attrs Attributes, keys []string) Attributes {
	out := Attributes{}
	for _, key := range keys {
		if v, ok := attrs.Get(key); ok {
			out.Set(key, number(v))
		}
	}
	return out
}

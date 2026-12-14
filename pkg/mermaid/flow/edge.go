package flow

import (
	"math"
	"sort"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// clipEdge trims both ends of a route to the node outlines so the stroke
// does not run under a shape and markers sit on the border. It runs before
// the two drawing passes.
func clipEdge(e *diagram.Edge, byID map[string]*diagram.Node) {
	if len(e.Points) < 2 {
		return
	}
	if from := byID[e.From]; from != nil {
		e.Points[0] = intersectNode(from, e.Points[1])
	}
	if to := byID[e.To]; to != nil {
		e.Points[len(e.Points)-1] = intersectNode(to, e.Points[len(e.Points)-2])
	}
}

// drawEdgePath paints the route and its terminal markers, without the label.
// All routes are painted before any label so a later edge's line can never
// cross an earlier edge's text (Mermaid's two-pass edge rendering).
func drawEdgePath(doc *render.Doc, e *diagram.Edge, th render.Theme) {
	if e.Style == "invisible" {
		return
	}
	pts := e.Points
	if len(pts) < 2 {
		return
	}

	stroke := th.LineStroke
	width := 1.0
	dash := ""
	switch e.Style {
	case "dotted":
		dash = "2 2"
	case "thick":
		width = 3
	}
	if v := e.Styles["stroke"]; v != "" {
		stroke = v
	}
	if v := e.Styles["stroke-width"]; v != "" {
		width = parsePx(v, width)
	}
	if v := e.Styles["stroke-dasharray"]; v != "" {
		dash = v
	}
	if e.Styles["stroke"] == "none" {
		return
	}
	extra := ""
	if dash != "" {
		extra = ` stroke-dasharray="` + dash + `"`
	}
	doc.Path(edgePath(pts, e.Curve), "none", stroke, width, extra)

	lineTheme := th
	lineTheme.LineStroke = stroke
	if e.StartMarker != "" {
		drawStartMarker(doc, pts[0], startDirection(pts), e.StartMarker, lineTheme)
	}
	if e.EndMarker != "" {
		drawEndMarker(doc, pts[len(pts)-1], endDirection(pts), e.EndMarker, lineTheme)
	}
}

func drawEdgeLabel(doc *render.Doc, e *diagram.Edge, pts []diagram.Point, th render.Theme) {
	measure := text.Style{Family: th.FontFamily, Size: th.FontSize}
	if v := e.Styles["font-size"]; v != "" {
		measure.Size = parsePx(v, measure.Size)
	}
	lines := text.Wrap(e.Label, measure, 200)
	tw, thgt := text.MeasureLines(lines, measure)
	x, y := labelPoint(e, pts)
	padX, padY := 4.0, 2.0
	doc.Rect(x-tw/2-padX, y-thgt/2-padY, tw+padX*2, thgt+padY*2, 2, th.LineLabelBg, "", 0, "")
	color := th.LineText
	if v := e.Styles["color"]; v != "" {
		color = v
	}
	doc.TextLines(x, y, lines, render.TextStyle{
		Family: th.FontFamily, Size: measure.Size, Color: color, Anchor: "middle",
	}, "")
}

// labelPoint puts the label on the longest segment of the route, the way
// Mermaid places an edge label on the straight run between two ranks.
func labelPoint(e *diagram.Edge, pts []diagram.Point) (float64, float64) {
	if e.LabelX != 0 || e.LabelY != 0 {
		return e.LabelX, e.LabelY
	}
	best := 0.0
	var at diagram.Point
	for i := 1; i < len(pts); i++ {
		d := dist(pts[i-1], pts[i])
		if d > best {
			best = d
			at = diagram.Point{X: (pts[i-1].X + pts[i].X) / 2, Y: (pts[i-1].Y + pts[i].Y) / 2}
		}
	}
	if best == 0 {
		at = pts[0]
	}
	return at.X, at.Y
}

// clusterBounds computes subgraph rectangles bottom-up from their members.
// It returns the outer bounds including the title band.
func clusterBounds(d *diagram.Diagram) map[string]*diagram.Subgraph {
	// Compound dagre layouts already placed every cluster; use its geometry so
	// the box is exactly what the layout reserved.
	if len(d.Subgraphs) > 0 {
		complete := true
		for _, sg := range d.Subgraphs {
			if sg.Width <= 0 || sg.Height <= 0 {
				complete = false
				break
			}
		}
		if complete {
			out := make(map[string]*diagram.Subgraph, len(d.Subgraphs))
			for _, sg := range d.Subgraphs {
				cp := *sg
				out[sg.ID] = &cp
			}
			return out
		}
	}
	byID := map[string]*diagram.Node{}
	for _, n := range d.Nodes {
		byID[n.ID] = n
	}
	byCluster := map[string][]*diagram.Subgraph{}
	children := map[string][]string{}
	for _, sg := range d.Subgraphs {
		byCluster[sg.Parent] = append(byCluster[sg.Parent], sg)
		if sg.Parent != "" {
			children[sg.Parent] = append(children[sg.Parent], sg.ID)
		}
	}
	out := map[string]*diagram.Subgraph{}
	var visit func(sg *diagram.Subgraph) diagram.Subgraph
	visit = func(sg *diagram.Subgraph) diagram.Subgraph {
		res := *sg
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		seen := false
		for _, n := range d.Nodes {
			if n.Parent == sg.ID {
				seen = true
				minX = math.Min(minX, n.X-n.Width/2)
				maxX = math.Max(maxX, n.X+n.Width/2)
				minY = math.Min(minY, n.Y-n.Height/2)
				maxY = math.Max(maxY, n.Y+n.Height/2)
			}
		}
		for _, child := range byCluster[sg.ID] {
			cb := visit(child)
			out[cb.ID] = &cb
			seen = true
			minX = math.Min(minX, cb.X)
			maxX = math.Max(maxX, cb.X+cb.Width)
			minY = math.Min(minY, cb.Y)
			maxY = math.Max(maxY, cb.Y+cb.Height)
		}
		if !seen {
			res.X, res.Y, res.Width, res.Height = sg.X, sg.Y, sg.Width, sg.Height
		} else {
			const pad = 18.0
			const title = 26.0
			res.X = minX - pad
			res.Y = minY - pad - title
			res.Width = maxX - minX + pad*2
			res.Height = maxY - minY + pad*2 + title
		}
		return res
	}
	for _, sg := range d.Subgraphs {
		if sg.Parent == "" {
			cb := visit(sg)
			out[sg.ID] = &cb
		}
	}
	// Also expose nested clusters computed on the way.
	for _, sg := range d.Subgraphs {
		if _, ok := out[sg.ID]; !ok {
			cb := visit(sg)
			out[sg.ID] = &cb
		}
	}
	return out
}

func drawClusterBox(doc *render.Doc, sg *diagram.Subgraph, th render.Theme) {
	if sg.Width <= 0 || sg.Height <= 0 {
		return
	}
	fill, stroke := th.ClusterFill, th.ClusterStroke
	if v := sg.Styles["fill"]; v != "" {
		fill = v
	}
	if v := sg.Styles["stroke"]; v != "" {
		stroke = v
	}
	doc.Rect(sg.X, sg.Y, sg.Width, sg.Height, 6, fill, stroke, 1, `stroke-dasharray="4 3"`)
}

// drawClusterTitle paints the title plate and text after every route, so no
// edge line can run through a subgraph title.
func drawClusterTitle(doc *render.Doc, sg *diagram.Subgraph, th render.Theme) {
	if sg.Width <= 0 || sg.Height <= 0 || sg.Label == "" {
		return
	}
	st := text.Style{Family: th.FontFamily, Size: th.FontSize}
	tw := text.Measure(sg.Label, st)
	cx := sg.X + sg.Width/2
	cy := sg.Y + 15
	doc.Rect(cx-tw/2-6, cy-9, tw+12, 18, 3, th.ClusterFill, "", 0, "")
	doc.Text(cx, cy+4, sg.Label, render.TextStyle{
		Family: th.FontFamily, Size: th.FontSize, Color: th.ClusterText, Anchor: "middle",
	}, "")
}

func sortedNodes(d *diagram.Diagram) []*diagram.Node {
	nodes := append([]*diagram.Node(nil), d.Nodes...)
	sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Y < nodes[j].Y })
	return nodes
}

package flow

import (
	"math"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/dagre"
	"liyp.cc/cofellow/pkg/mermaid/diagram"
	"liyp.cc/cofellow/pkg/mermaid/graph"
	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Options tunes a flowchart render beyond the palette.
type Options struct {
	// Padding around the drawing, in pixels. 0 uses 8, Mermaid's default.
	Padding float64
	// NodeSpacing and RankSpacing default to 50, Mermaid's dagre defaults.
	NodeSpacing float64
	RankSpacing float64
}

// Render lays out a flowchart-like diagram with dagre and paints it as SVG.
//
// The pipeline mirrors Mermaid 12's flowchart renderer with htmlLabels off:
// measure labels, hand every node and edge to dagre, then draw clusters,
// edges and nodes in that order. Edge routes are dagre's orthogonal points
// with Mermaid's curve styles.
func Render(d *diagram.Diagram, th render.Theme) (string, error) {
	return RenderWithOptions(d, th, Options{})
}

// RenderWithOptions is Render with explicit layout spacing.
func RenderWithOptions(d *diagram.Diagram, th render.Theme, opts Options) (string, error) {
	if d == nil || len(d.Nodes) == 0 {
		return empty("flowchart"), nil
	}
	measureNodes(d, th)

	compound := canUseCompound(d)
	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: compound})
	for _, n := range d.Nodes {
		g.SetNode(n.ID, &dagre.NodeLabel{Width: n.Width, Height: n.Height})
	}
	// Subgraphs are real compound nodes in dagre, so the layout reserves room
	// for their borders and titles. Without this, two sibling clusters could
	// be pushed into each other (their boxes were computed only after layout).
	if compound {
		for _, sg := range d.Subgraphs {
			st := text.Style{Family: th.FontFamily, Size: th.FontSize}
			w := text.Measure(sg.Label, st) + 24
			if w < 60 {
				w = 60
			}
			g.SetNode(sg.ID, &dagre.NodeLabel{Width: w, Height: 24})
		}
		for _, sg := range d.Subgraphs {
			if sg.Parent != "" {
				g.SetParent(sg.ID, sg.Parent)
			}
		}
		for _, n := range d.Nodes {
			if n.Parent != "" {
				g.SetParent(n.ID, n.Parent)
			}
		}
	}
	byID := d.NodeMap()
	for _, e := range d.Edges {
		if _, ok := byID[e.From]; !ok {
			continue
		}
		if _, ok := byID[e.To]; !ok {
			continue
		}
		el := &dagre.EdgeLabel{}
		if e.Label != "" {
			st := text.Style{Family: th.FontFamily, Size: th.FontSize}
			w, h := text.MeasureLines(text.Wrap(e.Label, st, 200), st)
			el.Width, el.Height = w+8, h+4
		}
		name := e.ID
		if name == "" {
			name = e.From + "->" + e.To
		}
		g.SetEdge(e.From, e.To, el, name)
	}

	nodeSpacing := opts.NodeSpacing
	if nodeSpacing <= 0 {
		nodeSpacing = 50
	}
	rankSpacing := opts.RankSpacing
	if rankSpacing <= 0 {
		rankSpacing = 50
	}
	layoutErr := dagre.Layout(g, dagre.Options{
		Rankdir: rankdir(d.Direction),
		Nodesep: nodeSpacing,
		Ranksep: rankSpacing,
		Edgesep: 10,
		MarginX: 8,
		MarginY: 8,
	})
	if layoutErr != nil {
		return "", layoutErr
	}

	// Read the laid-out geometry back into the diagram model.
	for _, n := range d.Nodes {
		if lbl, ok := g.Node(n.ID).(*dagre.NodeLabel); ok && lbl != nil {
			n.X, n.Y = lbl.X, lbl.Y
			if lbl.Width > 0 {
				n.Width = lbl.Width
			}
			if lbl.Height > 0 {
				n.Height = lbl.Height
			}
		}
	}
	if compound {
		for _, sg := range d.Subgraphs {
			if lbl, ok := g.Node(sg.ID).(*dagre.NodeLabel); ok && lbl != nil && lbl.Width > 0 && lbl.Height > 0 {
				sg.X = lbl.X - lbl.Width/2
				sg.Y = lbl.Y - lbl.Height/2
				sg.Width = lbl.Width
				sg.Height = lbl.Height
			}
		}
	}
	for _, e := range d.Edges {
		if _, ok := byID[e.From]; !ok {
			continue
		}
		if _, ok := byID[e.To]; !ok {
			continue
		}
		name := e.ID
		if name == "" {
			name = e.From + "->" + e.To
		}
		// Named edges may collide when the parser did not assign IDs; fall
		// back to the unnamed edge so the route is still read.
		lbl, _ := g.Edge(e.From, e.To, name).(*dagre.EdgeLabel)
		if lbl == nil {
			if v, ok := g.Edge(e.From, e.To).(*dagre.EdgeLabel); ok {
				lbl = v
			}
		}
		if lbl == nil {
			continue
		}
		e.Points = make([]diagram.Point, 0, len(lbl.Points))
		for _, p := range lbl.Points {
			e.Points = append(e.Points, diagram.Point{X: p.X, Y: p.Y})
		}
		if len(e.Points) < 2 {
			// A conservative fallback when dagre returned no route (for
			// example an edge hidden by a parser edge ID mismatch).
			from, to := byID[e.From], byID[e.To]
			if from != nil && to != nil {
				e.Points = []diagram.Point{{X: from.X, Y: from.Y}, {X: to.X, Y: to.Y}}
			}
		}
		if e.Label != "" {
			if lbl.HasXY {
				e.LabelX, e.LabelY = lbl.X, lbl.Y
			} else {
				e.LabelX, e.LabelY = labelPoint(e, e.Points)
			}
		}
	}

	clusters := clusterBounds(d)

	// Everything is laid out around the origin; shift by the bounding box so
	// the SVG starts at 0,0 with Mermaid's diagram padding.
	minX, minY, maxX, maxY := diagramBounds(d, clusters)
	pad := opts.Padding
	if pad <= 0 {
		pad = 8
	}
	shiftX := -minX + pad
	shiftY := -minY + pad
	titleH := 0.0
	if strings.TrimSpace(d.Title) != "" {
		titleH = th.FontSize * 1.8
		shiftY += titleH
	}
	for _, n := range d.Nodes {
		n.X += shiftX
		n.Y += shiftY
	}
	for _, sg := range clusters {
		sg.X += shiftX
		sg.Y += shiftY
	}
	for _, e := range d.Edges {
		for i := range e.Points {
			e.Points[i].X += shiftX
			e.Points[i].Y += shiftY
		}
		e.LabelX += shiftX
		e.LabelY += shiftY
	}

	doc := render.NewDoc()
	doc.SetSize(maxX-minX+pad*2, maxY-minY+pad*2+titleH)
	doc.MinX, doc.MinY = 0, 0

	if d.Title != "" {
		doc.Text(doc.Width/2, titleH*0.8, d.Title, render.TextStyle{
			Family: th.FontFamily, Size: th.FontSize * 1.1, Bold: true,
			Color: th.NodeText, Anchor: "middle",
		}, "")
	}

	// Painting order is deliberate: subgraph boxes (backgrounds), then every
	// route and marker, then every route label, then subgraph titles, then the
	// nodes. Nothing drawn later can cut through text drawn earlier.
	for _, sg := range d.Subgraphs {
		if cb, ok := clusters[sg.ID]; ok {
			drawClusterBox(doc, cb, th)
		}
	}
	for _, e := range d.Edges {
		clipEdge(e, byID)
	}
	for _, e := range d.Edges {
		drawEdgePath(doc, e, th)
	}
	for _, e := range d.Edges {
		if e.Style != "invisible" && e.Label != "" && len(e.Points) >= 2 {
			drawEdgeLabel(doc, e, e.Points, th)
		}
	}
	for _, sg := range d.Subgraphs {
		if cb, ok := clusters[sg.ID]; ok {
			drawClusterTitle(doc, cb, th)
		}
	}
	for _, n := range sortedNodes(d) {
		drawNode(doc, n, th)
	}
	return doc.String(), nil
}

func rankdir(d diagram.Direction) string {
	switch d {
	case diagram.LR:
		return "LR"
	case diagram.RL:
		return "RL"
	case diagram.BT:
		return "BT"
	default:
		return "TB"
	}
}

func diagramBounds(d *diagram.Diagram, clusters map[string]*diagram.Subgraph) (minX, minY, maxX, maxY float64) {
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	for _, n := range d.Nodes {
		minX = math.Min(minX, n.X-n.Width/2)
		maxX = math.Max(maxX, n.X+n.Width/2)
		minY = math.Min(minY, n.Y-n.Height/2)
		maxY = math.Max(maxY, n.Y+n.Height/2)
	}
	for _, e := range d.Edges {
		for _, p := range e.Points {
			minX = math.Min(minX, p.X)
			maxX = math.Max(maxX, p.X)
			minY = math.Min(minY, p.Y)
			maxY = math.Max(maxY, p.Y)
		}
	}
	for _, sg := range clusters {
		minX = math.Min(minX, sg.X)
		maxX = math.Max(maxX, sg.X+sg.Width)
		minY = math.Min(minY, sg.Y)
		maxY = math.Max(maxY, sg.Y+sg.Height)
	}
	if math.IsInf(minX, 1) {
		return 0, 0, 0, 0
	}
	return
}

func empty(kind string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 40" width="100" height="40"></svg>` + "\n"
}

// canUseCompound reports whether every subgraph can be a dagre compound node:
// its id must not collide with a real node, and its parent chain must be
// acyclic. Mermaid tolerates a subgraph that reuses a node id; for those
// diagrams we fall back to computing cluster boxes after layout.
func canUseCompound(d *diagram.Diagram) bool {
	if len(d.Subgraphs) == 0 {
		return false
	}
	nodes := d.NodeMap()
	subs := make(map[string]bool, len(d.Subgraphs))
	parents := make(map[string]string, len(d.Subgraphs))
	for _, sg := range d.Subgraphs {
		if sg.ID == "" || nodes[sg.ID] != nil || subs[sg.ID] {
			return false
		}
		subs[sg.ID] = true
		parents[sg.ID] = sg.Parent
	}
	for _, sg := range d.Subgraphs {
		seen := map[string]bool{}
		for p := sg.Parent; p != ""; p = parents[p] {
			if !subs[p] || seen[p] {
				return false
			}
			seen[p] = true
		}
	}
	return true
}

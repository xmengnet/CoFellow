package erdiagram

import (
	"fmt"
	"math"

	"liyp.cc/cofellow/pkg/mermaid/dagre"
	"liyp.cc/cofellow/pkg/mermaid/graph"
	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Render draws d as an SVG document.
//
// The pipeline is the one erRenderer-unified.ts uses: measure every entity
// table (erBox.ts), put one node per entity and one edge per relationship into
// a dagre graph, run the layout with the diagram direction as rankdir and
// Mermaid's ER spacing (nodeSpacing 140, rankSpacing 80, 8px margins), then
// paint the routes, then the entity tables, then the relationship labels.
// Routes paint below nodes so the entity boxes cover the marker tips exactly as
// Mermaid's paint order (clusters, edges, nodes) does; the labels are the last
// pass, each on its own opaque background, so nothing can cut through the role
// text.
//
// Relationship labels are centred on the middle of the drawn route with a
// background box behind them, so they always sit midway between the two entity
// boxes (Mermaid anchors them on dagre's label dummy, which is the same place
// for the single rank gap ER diagrams normally use).
func Render(d *Diagram, th render.Theme) (string, error) {
	if d == nil {
		return "", fmt.Errorf("erdiagram: nil diagram")
	}
	if th.NodeFill == "" && th.LineStroke == "" && th.NodeText == "" {
		th = render.DefaultTheme(th.Dark)
	}
	if th.FontFamily == "" {
		th.FontFamily = text.DefaultFamily
	}
	if th.FontSize <= 0 {
		th.FontSize = 13
	}

	boxes := make(map[string]*box, len(d.Entities))
	for _, e := range d.Entities {
		boxes[e.ID] = measureBox(e, th)
	}

	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true})
	for _, e := range d.Entities {
		b := boxes[e.ID]
		g.SetNode(e.ID, &dagre.NodeLabel{Width: b.width, Height: b.height})
	}
	names := make([]string, len(d.Relations))
	for i, r := range d.Relations {
		if d.EntityByID(r.EntityA) == nil || d.EntityByID(r.EntityB) == nil {
			return "", fmt.Errorf("erdiagram: relationship %q - %q references an unknown entity",
				r.EntityA, r.EntityB)
		}
		names[i] = fmt.Sprintf("rel%d", i)
		// Mermaid sets labelpos 'c' on ER edges and gives dagre the measured
		// size of the role text, so the label gets its own dummy position
		// between the ranks instead of sitting on top of an entity box.
		label := &dagre.EdgeLabel{Minlen: 1, Weight: 1, Labelpos: "c"}
		if r.RoleA != "" {
			label.Width, label.Height = labelSize(r.RoleA, th)
		}
		g.SetEdge(r.EntityA, r.EntityB, label, names[i])
	}

	rankdir := string(d.Direction)
	if rankdir == "" {
		rankdir = string(TB)
	}
	opts := dagre.Options{
		Rankdir: rankdir,
		Nodesep: cfgNodeSpacing,
		Ranksep: cfgRankSpacing,
		MarginX: cfgViewportPad,
		MarginY: cfgViewportPad,
	}
	if err := dagre.Layout(g, opts); err != nil {
		return "", fmt.Errorf("erdiagram: layout: %w", err)
	}

	placed := make(map[string]*placedEntity, len(d.Entities))
	for _, e := range d.Entities {
		nl, ok := g.Node(e.ID).(*dagre.NodeLabel)
		if !ok || nl == nil {
			return "", fmt.Errorf("erdiagram: entity %q was not laid out", e.ID)
		}
		placed[e.ID] = &placedEntity{box: boxes[e.ID], x: nl.X, y: nl.Y}
	}

	routes := make([]route, 0, len(d.Relations))
	for i, r := range d.Relations {
		el, ok := g.Edge(r.EntityA, r.EntityB, names[i]).(*dagre.EdgeLabel)
		if !ok || el == nil || len(el.Points) < 2 {
			// Degrade instead of failing: a relationship without a route
			// (a self loop in a layout that collapsed it) simply is not
			// drawn, and its label is dropped with it.
			continue
		}
		routes = append(routes, route{r: r, pts: el.Points})
	}

	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	add := func(x, y float64) {
		minX = math.Min(minX, x)
		minY = math.Min(minY, y)
		maxX = math.Max(maxX, x)
		maxY = math.Max(maxY, y)
	}
	for _, pe := range placed {
		add(pe.x-pe.box.width/2, pe.y-pe.box.height/2)
		add(pe.x+pe.box.width/2, pe.y+pe.box.height/2)
	}
	for _, rt := range routes {
		for _, p := range rt.pts {
			add(p.X, p.Y)
		}
		if rt.r.RoleA != "" {
			if w, h := labelSize(rt.r.RoleA, th); w > 0 {
				x, y := rt.labelPoint(placed)
				add(x-w/2, y-h/2)
				add(x+w/2, y+h/2)
			}
		}
	}

	doc := render.NewDoc()
	if math.IsInf(minX, 1) {
		// Nothing to draw: an empty but valid document.
		doc.SetSize(1, 1)
		return doc.String(), nil
	}
	// Three passes so no stroke ever lands on a glyph: relationship routes and
	// their cardinality markers first (the half of a marker that reaches into
	// an entity box is covered by the box, which is how Mermaid's crow's foot
	// looks), then the entity tables, then the relationship labels on their own
	// opaque background so a route or a neighbouring box can never cut through
	// the role text.
	for _, rt := range routes {
		drawRelationshipRoute(doc, rt, placed, th)
	}
	for _, e := range d.Entities {
		pe := placed[e.ID]
		pe.box.draw(doc, pe.x, pe.y, th)
	}
	for _, rt := range routes {
		drawRelationshipLabel(doc, rt, placed, th)
	}
	if d.Title != "" {
		const titleSize = 18.0
		baseline := minY - cfgTitleTopMargin
		doc.Text((minX+maxX)/2, baseline, d.Title, render.TextStyle{
			Family: th.FontFamily, Size: titleSize,
			Color:  orDefault(th.NodeText, "#333333"),
			Anchor: "middle",
		}, "")
		minY -= cfgTitleTopMargin + titleSize*text.LineHeightFactor
	}

	doc.MinX = minX - cfgViewportPad
	doc.MinY = minY - cfgViewportPad
	doc.SetSize(maxX-minX+2*cfgViewportPad, maxY-minY+2*cfgViewportPad)
	return doc.String(), nil
}

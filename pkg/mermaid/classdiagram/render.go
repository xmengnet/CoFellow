package classdiagram

import (
	"fmt"
	"math"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/dagre"
	"liyp.cc/cofellow/pkg/mermaid/diagram"
	"liyp.cc/cofellow/pkg/mermaid/graph"
	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Mermaid's class diagram configuration (defaultConfig: dividerMargin 10,
// padding 5, textHeight 10) with the 10px font of class/styles.js.
const (
	classFontSize    = 10.0
	classTextHeight  = 14.0
	classPadding     = 8.0
	classDividerMarg = 10.0
	classMinWidth    = 70.0
	classDiagramPad  = 20.0
)

// Options tunes the layout spacing.
type Options struct {
	// NodeSpacing and RankSpacing default to dagre's 50.
	NodeSpacing float64
	RankSpacing float64
	// Padding is the margin around the drawing; 0 uses Mermaid's 20.
	Padding float64
}

// Render lays out a parsed class diagram with dagre and paints it as SVG.
func Render(d *Diagram, th render.Theme) (string, error) {
	return RenderWithOptions(d, th, Options{})
}

// RenderWithOptions is Render with explicit layout spacing.
func RenderWithOptions(d *Diagram, th render.Theme, opts Options) (string, error) {
	if d == nil {
		return "", fmt.Errorf("classdiagram: nil diagram")
	}
	if len(d.Classes) == 0 && len(d.Relations) == 0 && len(d.Notes) == 0 {
		return render.EmptySVG(), nil
	}
	boxes := measureClasses(d, th)
	notes := measureNotes(d, th)

	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})
	nodeLabels := map[string]*dagre.NodeLabel{}
	for _, b := range boxes {
		lbl := &dagre.NodeLabel{Width: b.w, Height: b.h}
		nodeLabels[b.class.ID] = lbl
		g.SetNode(b.class.ID, lbl)
	}
	// Namespaces become nested dagre clusters.
	for _, ns := range d.Namespaces {
		lbl := &dagre.NodeLabel{}
		nodeLabels[ns.ID] = lbl
		g.SetNode(ns.ID, lbl)
	}
	for _, ns := range d.Namespaces {
		if ns.Parent != "" && g.HasNode(ns.Parent) {
			g.SetParent(ns.ID, ns.Parent)
		}
	}
	for _, b := range boxes {
		if b.class.Namespace != "" && g.HasNode(b.class.Namespace) {
			g.SetParent(b.class.ID, b.class.Namespace)
		}
	}
	for _, nb := range notes {
		lbl := &dagre.NodeLabel{Width: nb.w, Height: nb.h}
		nodeLabels[nb.id] = lbl
		g.SetNode(nb.id, lbl)
		if nb.note.Class != "" && g.HasNode(nb.note.Class) {
			g.SetEdge(nb.id, nb.note.Class, &dagre.EdgeLabel{}, "note-link-"+nb.id)
		}
	}

	// Relations. Every relation gets its own edge name so parallel relations
	// between the same two classes keep their own route.
	edgeNames := make([]string, len(d.Relations))
	for i, rel := range d.Relations {
		if !g.HasNode(rel.ID1) || !g.HasNode(rel.ID2) {
			continue
		}
		lbl := &dagre.EdgeLabel{}
		if rel.Title != "" {
			st := text.Style{Family: th.FontFamily, Size: classFontSize}
			w, h := text.MeasureLines([]string{rel.Title}, st)
			lbl.Width, lbl.Height = w+8, h+4
		}
		name := fmt.Sprintf("rel-%d", i)
		edgeNames[i] = name
		g.SetEdge(rel.ID1, rel.ID2, lbl, name)
	}

	nodeSpacing, rankSpacing := opts.NodeSpacing, opts.RankSpacing
	if nodeSpacing <= 0 {
		nodeSpacing = 50
	}
	if rankSpacing <= 0 {
		rankSpacing = 50
	}
	pad := opts.Padding
	if pad <= 0 {
		pad = classDiagramPad
	}
	horizontal := d.Direction == diagram.LR || d.Direction == diagram.RL

	readGeometry := func() (clusters []nsCluster, routes [][]diagramPoint, labels []*routeLabel) {
		for _, b := range boxes {
			if lbl := nodeLabels[b.class.ID]; lbl != nil {
				b.x, b.y = lbl.X, lbl.Y
				if lbl.Width > 0 {
					b.w = lbl.Width
				}
				if lbl.Height > 0 {
					b.h = lbl.Height
				}
			}
		}
		for _, nb := range notes {
			if lbl := nodeLabels[nb.id]; lbl != nil {
				nb.x, nb.y = lbl.X, lbl.Y
				if lbl.Width > 0 {
					nb.w = lbl.Width
				}
				if lbl.Height > 0 {
					nb.h = lbl.Height
				}
			}
		}
		for _, ns := range d.Namespaces {
			lbl := nodeLabels[ns.ID]
			if lbl == nil || lbl.Width <= 0 || lbl.Height <= 0 {
				continue // the namespace holds no class
			}
			clusters = append(clusters, nsCluster{
				ns: ns, x: lbl.X, y: lbl.Y, w: lbl.Width, h: lbl.Height, label: ns.Label,
			})
		}
		routes = make([][]diagramPoint, len(d.Relations))
		labels = make([]*routeLabel, len(d.Relations))
		for i, rel := range d.Relations {
			if edgeNames[i] == "" {
				continue
			}
			lbl, _ := g.Edge(rel.ID1, rel.ID2, edgeNames[i]).(*dagre.EdgeLabel)
			if lbl == nil {
				continue
			}
			pts := make([]diagramPoint, 0, len(lbl.Points))
			for _, p := range lbl.Points {
				pts = append(pts, diagramPoint{p.X, p.Y})
			}
			if len(pts) < 2 {
				a, b := nodeLabels[rel.ID1], nodeLabels[rel.ID2]
				switch {
				case rel.ID1 == rel.ID2 && a != nil:
					pts = selfLoop(a)
				case a != nil && b != nil:
					pts = []diagramPoint{{a.X, a.Y}, {b.X, b.Y}}
				}
			}
			if len(pts) >= 2 {
				// Stop the relation at the box borders, so a marker always
				// sits on the border instead of inside the box.
				if a := nodeLabels[rel.ID1]; a != nil {
					pts[0] = clipToBox(pts[0], pts[1], a)
				}
				last := len(pts) - 1
				if b := nodeLabels[rel.ID2]; b != nil {
					pts[last] = clipToBox(pts[last], pts[last-1], b)
				}
			}
			routes[i] = pts
			if rel.Title != "" {
				// Mermaid puts the label at the middle of the routed edge
				// (utils.calcLabelPosition), not at dagre's label anchor.
				lx, ly := midpoint(pts)
				st := text.Style{Family: th.FontFamily, Size: classFontSize}
				w := text.Measure(rel.Title, st)
				labels[i] = &routeLabel{text: rel.Title, x: lx, y: ly, w: w + 8, h: classTextHeight}
			}
		}
		return clusters, routes, labels
	}

	if err := layoutRun(g, dagre.Options{
		Rankdir: rankdir(d.Direction),
		Nodesep: nodeSpacing,
		Ranksep: rankSpacing,
		Edgesep: 10,
	}); err != nil {
		fallbackLayout(g, horizontal, nodeSpacing, rankSpacing)
	}
	clusters, routes, labels := readGeometry()
	if boxesOverlap(boxes) {
		// A degenerate layout (overlapping boxes) is worse than a plain grid.
		fallbackLayout(g, horizontal, nodeSpacing, rankSpacing)
		clusters, routes, labels = readGeometry()
	}

	minX, minY, maxX, maxY := classBounds(boxes, notes, clusterRects(clusters), routes, labels)
	shiftX, shiftY := -minX+pad, -minY+pad

	doc := render.NewDoc()
	doc.SetSize(maxX-minX+pad*2, maxY-minY+pad*2)
	shiftBoxes(boxes, shiftX, shiftY)
	shiftNotes(notes, shiftX, shiftY)
	for i := range clusters {
		clusters[i].x += shiftX
		clusters[i].y += shiftY
	}
	for i := range routes {
		for j := range routes[i] {
			routes[i][j].x += shiftX
			routes[i][j].y += shiftY
		}
	}
	for _, l := range labels {
		if l != nil {
			l.x += shiftX
			l.y += shiftY
		}
	}

	// Four layers, so no line can ever land on a label: namespace frames,
	// then every relation, then the opaque class and note boxes, then every
	// string on its own plate. Splitting the passes is what keeps the
	// cardinality ("0..*") and relation labels readable where they sit on the
	// relation they describe.
	for _, c := range clusters {
		drawClusterShape(doc, c, nsStyle(d, c.ns), th)
	}
	for i, rel := range d.Relations {
		if len(routes[i]) < 2 {
			continue
		}
		drawRelationLine(doc, rel, routes[i], th)
	}
	for i, rel := range d.Relations {
		if len(routes[i]) < 2 {
			continue
		}
		drawRelationMarkers(doc, rel, routes[i], th)
	}
	cardStyle := render.TextStyle{
		Family: th.FontFamily, Size: classFontSize, Color: th.LineText, Anchor: "middle",
	}
	for i, rel := range d.Relations {
		if len(routes[i]) < 2 {
			continue
		}
		drawCardinalityPlates(doc, rel, routes[i], cardStyle, th)
	}
	for _, b := range boxes {
		drawClassShape(doc, b, th)
	}
	for _, nb := range notes {
		drawNoteShape(doc, nb, th)
	}
	for _, c := range clusters {
		drawClusterLabel(doc, c, th)
	}
	for _, b := range boxes {
		drawClassText(doc, b, th)
	}
	for _, nb := range notes {
		drawNoteText(doc, nb, th)
	}
	for i, rel := range d.Relations {
		if len(routes[i]) < 2 {
			continue
		}
		drawCardinalities(doc, rel, routes[i], cardStyle, th)
		if labels[i] != nil {
			drawLabel(doc, labels[i], th)
		}
	}
	return doc.String(), nil
}

type diagramPoint struct{ x, y float64 }

type routeLabel struct {
	text string
	x, y float64
	w, h float64
}

type nsCluster struct {
	ns    *Namespace
	x, y  float64
	w, h  float64
	label string
}

type boxRect struct{ x, y, w, h float64 }

func clusterRects(cs []nsCluster) []boxRect {
	out := make([]boxRect, 0, len(cs))
	for _, c := range cs {
		out = append(out, boxRect{c.x - c.w/2, c.y - c.h/2, c.w, c.h})
	}
	return out
}

// boxesOverlap reports whether two class boxes sit on top of each other,
// which no correct dagre layout ever does.
func boxesOverlap(boxes []*classBox) bool {
	for i := 0; i < len(boxes); i++ {
		for j := i + 1; j < len(boxes); j++ {
			a, b := boxes[i], boxes[j]
			if math.Abs(a.x-b.x) < (a.w+b.w)/2-1 && math.Abs(a.y-b.y) < (a.h+b.h)/2-1 {
				return true
			}
		}
	}
	return false
}

func shiftBoxes(boxes []*classBox, dx, dy float64) {
	for _, b := range boxes {
		b.x += dx
		b.y += dy
	}
}

func shiftNotes(notes []*noteBox, dx, dy float64) {
	for _, n := range notes {
		n.x += dx
		n.y += dy
	}
}

// classBox is a measured class box.
type classBox struct {
	class       *Class
	titleLines  []string
	memberLines []string
	methodLines []string
	w, h        float64
	x, y        float64
	style       map[string]string

	dividerYs  []float64
	membersTop float64
	methodsTop float64
}

// noteBox is a measured note box.
type noteBox struct {
	id   string
	note *Note
	text []string
	w, h float64
	x, y float64
}

func measureClasses(d *Diagram, th render.Theme) []*classBox {
	out := make([]*classBox, 0, len(d.Classes))
	for _, c := range d.Classes {
		b := &classBox{class: c, titleLines: c.TitleLines(), style: d.StyleOf(c)}
		for _, m := range c.Members {
			b.memberLines = append(b.memberLines, m.Display())
		}
		for _, m := range c.Methods {
			b.methodLines = append(b.methodLines, m.Display())
		}
		titleStyle := text.Style{Family: th.FontFamily, Size: classFontSize, Bold: true}
		width := 0.0
		for _, line := range b.titleLines {
			if w := text.Measure(line, titleStyle); w > width {
				width = w
			}
		}
		plain := text.Style{Family: th.FontFamily, Size: classFontSize}
		for _, line := range append(append([]string{}, b.memberLines...), b.methodLines...) {
			if w := text.Measure(line, plain); w > width {
				width = w
			}
		}
		// The measured font and the font MyGo paints with can differ slightly;
		// keep a percentage safety margin so a member line never touches the
		// border (the previous 5px padding clipped "+double radius").
		b.w = math.Max(width*1.08+2*classPadding+6, classMinWidth)

		y := classPadding
		y += float64(len(b.titleLines)) * classTextHeight
		if len(b.memberLines) > 0 {
			b.dividerYs = append(b.dividerYs, y+classDividerMarg/2)
			y += classDividerMarg
			b.membersTop = y
			y += float64(len(b.memberLines)) * classTextHeight
		}
		if len(b.methodLines) > 0 {
			b.dividerYs = append(b.dividerYs, y+classDividerMarg/2)
			y += classDividerMarg
			b.methodsTop = y
			y += float64(len(b.methodLines)) * classTextHeight
		}
		b.h = y + classPadding
		out = append(out, b)
	}
	return out
}

func measureNotes(d *Diagram, th render.Theme) []*noteBox {
	out := make([]*noteBox, 0, len(d.Notes))
	st := text.Style{Family: th.FontFamily, Size: classFontSize}
	for _, n := range d.Notes {
		lines := strings.Split(strings.ReplaceAll(n.Text, `\n`, "\n"), "\n")
		width := 0.0
		for _, line := range lines {
			if w := text.Measure(line, st); w > width {
				width = w
			}
		}
		nb := &noteBox{
			id:   n.ID,
			note: n,
			text: lines,
			w:    math.Max(width+2*classPadding+10, classMinWidth),
			h:    float64(len(lines))*classTextHeight + 2*classPadding,
		}
		out = append(out, nb)
	}
	return out
}

func classBounds(boxes []*classBox, notes []*noteBox, clusters []boxRect, routes [][]diagramPoint, labels []*routeLabel) (minX, minY, maxX, maxY float64) {
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	expand := func(x0, y0, x1, y1 float64) {
		minX = math.Min(minX, x0)
		minY = math.Min(minY, y0)
		maxX = math.Max(maxX, x1)
		maxY = math.Max(maxY, y1)
	}
	for _, b := range boxes {
		expand(b.x-b.w/2, b.y-b.h/2, b.x+b.w/2, b.y+b.h/2)
	}
	for _, n := range notes {
		expand(n.x-n.w/2, n.y-n.h/2, n.x+n.w/2, n.y+n.h/2)
	}
	for _, c := range clusters {
		expand(c.x, c.y, c.x+c.w, c.y+c.h)
	}
	for _, pts := range routes {
		for _, p := range pts {
			expand(p.x, p.y, p.x, p.y)
		}
	}
	for _, l := range labels {
		if l == nil {
			continue
		}
		expand(l.x-l.w/2, l.y-l.h/2, l.x+l.w/2, l.y+l.h/2)
	}
	if math.IsInf(minX, 1) {
		return 0, 0, 0, 0
	}
	return
}

func rankdir(dir diagram.Direction) string {
	switch dir {
	case diagram.LR:
		return "LR"
	case diagram.RL:
		return "RL"
	case diagram.BT:
		return "BT"
	}
	return "TB"
}

// drawClassShape paints one class box: the rounded rectangle and the
// dividers between title, members and methods. The strings come later, in
// drawClassText, so a divider can never cross a member line.
func drawClassShape(doc *render.Doc, b *classBox, th render.Theme) {
	fill, stroke, strokeWidth := boxColors(b.style, th)
	x0 := b.x - b.w/2
	y0 := b.y - b.h/2
	doc.Rect(x0, y0, b.w, b.h, 0, fill, stroke, strokeWidth, "")
	for _, dy := range b.dividerYs {
		doc.Path(fmt.Sprintf("M%.2f,%.2f L%.2f,%.2f", x0, y0+dy, x0+b.w, y0+dy), "none", th.LineStroke, 1, "")
	}
}

// drawClassText paints the title, member and method rows of a class box,
// mirroring svgDraw.drawClass. The box body is already opaque, so the text
// needs no plate of its own.
func drawClassText(doc *render.Doc, b *classBox, th render.Theme) {
	x0 := b.x - b.w/2
	y0 := b.y - b.h/2
	titleStyle := render.TextStyle{Family: th.FontFamily, Size: classFontSize, Bold: true, Color: textColor(b.style, th)}
	for i, line := range b.titleLines {
		baseline := y0 + classPadding + float64(i)*classTextHeight + classTextHeight/2 + classFontSize*0.35
		doc.Text(b.x, baseline, line, titleStyle, "")
	}
	bodyColor := textColor(b.style, th)
	for i, line := range b.memberLines {
		baseline := y0 + b.membersTop + float64(i)*classTextHeight + classTextHeight/2 + classFontSize*0.35
		doc.Text(x0+classPadding+2, baseline, line, render.TextStyle{
			Family: th.FontFamily, Size: classFontSize, Color: bodyColor, Anchor: "start",
			Italic: memberItalic(b.class.Members, i),
		}, "")
	}
	for i, line := range b.methodLines {
		baseline := y0 + b.methodsTop + float64(i)*classTextHeight + classTextHeight/2 + classFontSize*0.35
		doc.Text(x0+classPadding+2, baseline, line, render.TextStyle{
			Family: th.FontFamily, Size: classFontSize, Color: bodyColor, Anchor: "start",
			Italic: memberItalic(b.class.Methods, i),
		}, "")
	}
}

func memberItalic(members []Member, i int) bool {
	return i >= 0 && i < len(members) && members[i].Classifier == "*"
}

// drawNoteShape paints the folded-corner body of a note.
func drawNoteShape(doc *render.Doc, n *noteBox, th render.Theme) {
	x0 := n.x - n.w/2
	y0 := n.y - n.h/2
	fold := 8.0
	path := fmt.Sprintf("M%.2f,%.2f L%.2f,%.2f L%.2f,%.2f L%.2f,%.2f L%.2f,%.2f Z",
		x0, y0,
		x0+n.w-fold, y0,
		x0+n.w, y0+fold,
		x0+n.w, y0+n.h,
		x0, y0+n.h)
	doc.Path(path, noteFill(th), noteStroke(th), 1, "")
	doc.Path(fmt.Sprintf("M%.2f,%.2f L%.2f,%.2f L%.2f,%.2f",
		x0+n.w-fold, y0, x0+n.w-fold, y0+fold, x0+n.w, y0+fold), "none", noteStroke(th), 1, "")
}

// drawNoteText paints a note's text on the body drawn by drawNoteShape.
func drawNoteText(doc *render.Doc, n *noteBox, th render.Theme) {
	x0 := n.x - n.w/2
	y0 := n.y - n.h/2
	for i, line := range n.text {
		baseline := y0 + classPadding + float64(i)*classTextHeight + classTextHeight/2 + classFontSize*0.35
		doc.Text(x0+classPadding+2, baseline, line, render.TextStyle{
			Family: th.FontFamily, Size: classFontSize, Color: th.LineText, Anchor: "start",
		}, "")
	}
}

// drawClusterShape paints a namespace frame, which is a background for the
// classes inside it.
func drawClusterShape(doc *render.Doc, c nsCluster, style map[string]string, th render.Theme) {
	x0 := c.x - c.w/2
	y0 := c.y - c.h/2
	fill := th.ClusterFill
	stroke := th.ClusterStroke
	if v := style["fill"]; v != "" {
		fill = v
	}
	if v := style["stroke"]; v != "" {
		stroke = v
	}
	doc.Rect(x0, y0, c.w, c.h, 4, fill, stroke, 1, "")
}

// drawClusterLabel paints the namespace name into its frame.
func drawClusterLabel(doc *render.Doc, c nsCluster, th render.Theme) {
	if c.label == "" {
		return
	}
	x0 := c.x - c.w/2
	y0 := c.y - c.h/2
	doc.Text(x0+8, y0+classTextHeight, c.label, render.TextStyle{
		Family: th.FontFamily, Size: classFontSize, Color: th.ClusterText, Anchor: "start",
	}, "")
}

func nsStyle(d *Diagram, ns *Namespace) map[string]string {
	if ns == nil {
		return nil
	}
	if sc, ok := d.StyleClasses[ns.ID]; ok {
		out := map[string]string{}
		applyStyles(out, sc.Styles)
		return out
	}
	return nil
}

func boxColors(style map[string]string, th render.Theme) (fill, stroke string, strokeWidth float64) {
	fill = th.NodeFill
	stroke = th.NodeStroke
	strokeWidth = 1
	if v := style["fill"]; v != "" {
		fill = v
	}
	if v := style["stroke"]; v != "" {
		stroke = v
	}
	if v := style["stroke-width"]; v != "" {
		if f, err := parseFloat(v); err == nil && f > 0 {
			strokeWidth = f
		}
	}
	return fill, stroke, strokeWidth
}

func textColor(style map[string]string, th render.Theme) string {
	if v := style["color"]; v != "" {
		return v
	}
	return th.NodeText
}

func noteFill(th render.Theme) string {
	if th.Dark {
		return "#2d333b"
	}
	return "#fff5ad"
}

func noteStroke(th render.Theme) string {
	if th.Dark {
		return "#6b7280"
	}
	return "#aaaa33"
}

func parseFloat(s string) (float64, error) {
	var f float64
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%g", &f); err != nil {
		return 0, err
	}
	return f, nil
}

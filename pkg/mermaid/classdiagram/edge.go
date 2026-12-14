package classdiagram

import (
	"fmt"
	"math"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/dagre"
	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Marker geometry, taken from classRenderer.js insertMarkers: every marker
// path is 18 units long and 12 units high in a 20x28 viewBox, which the SVG
// draws 1:1. The tip sits on the class box border and the rest of the shape
// runs along the relation, like `orient="auto"` with `refX=0`.
const (
	markerLength = 17.0
	markerHalf   = 6.0
)

// drawRelation paints the polyline plus the markers at both ends, like
// svgDraw.drawEdge.
func drawRelation(doc *render.Doc, rel *Relation, pts []diagramPoint, th render.Theme) {
	drawRelationLine(doc, rel, pts, th)
	drawRelationMarkers(doc, rel, pts, th)
}

// drawRelationLine paints only the relation path, the bottom-most layer of the
// diagram.
func drawRelationLine(doc *render.Doc, rel *Relation, pts []diagramPoint, th render.Theme) {
	extra := ""
	if rel.Line == LineDotted {
		extra = "stroke-dasharray=\"3 3\""
	}
	doc.Path(smoothPath(pts), "none", th.LineStroke, 1, extra)
}

// drawRelationMarkers paints the inheritance / composition / aggregation /
// dependency glyph at both ends. They are drawn after the cardinality plates
// so a "0..*" background never takes a bite out of a hollow triangle, and
// still before the class boxes, which clip the tip on the border.
func drawRelationMarkers(doc *render.Doc, rel *Relation, pts []diagramPoint, th render.Theme) {
	if rel.Type1 != RelNone {
		drawMarker(doc, rel.Type1, pts[0], direction(pts[0], pts[1]), th)
	}
	if rel.Type2 != RelNone {
		last := len(pts) - 1
		drawMarker(doc, rel.Type2, pts[last], direction(pts[last], pts[last-1]), th)
	}
}

// drawMarker paints one relation end. dir points from the tip into the
// relation, away from the class the marker decorates.
func drawMarker(doc *render.Doc, t RelationType, tip diagramPoint, dir diagramPoint, th render.Theme) {
	perp := diagramPoint{-dir.y, dir.x}
	at := func(dist, side float64) diagramPoint {
		return diagramPoint{
			x: tip.x + dir.x*dist + perp.x*side,
			y: tip.y + dir.y*dist + perp.y*side,
		}
	}
	poly := func(points ...diagramPoint) string {
		var b strings.Builder
		for i, p := range points {
			if i == 0 {
				fmt.Fprintf(&b, "M%.2f,%.2f", p.x, p.y)
			} else {
				fmt.Fprintf(&b, " L%.2f,%.2f", p.x, p.y)
			}
		}
		b.WriteString(" Z")
		return b.String()
	}
	switch t {
	case RelExtension:
		// Hollow triangle: `M 1,7 L18,13 V 1 Z`.
		doc.Path(poly(tip, at(markerLength, markerHalf), at(markerLength, -markerHalf)),
			"none", th.LineStroke, 1, "")
	case RelComposition:
		// Filled diamond: `M 18,7 L9,13 L1,7 L9,1 Z`.
		doc.Path(poly(tip, at(markerLength/2, markerHalf), at(markerLength, 0), at(markerLength/2, -markerHalf)),
			th.LineStroke, th.LineStroke, 1, "")
	case RelAggregation:
		// Hollow diamond.
		doc.Path(poly(tip, at(markerLength/2, markerHalf), at(markerLength, 0), at(markerLength/2, -markerHalf)),
			th.NodeFill, th.LineStroke, 1, "")
	case RelDependency:
		// Filled open arrow: `M 18,7 L9,13 L14,7 L9,1 Z`.
		doc.Path(poly(tip, at(12, markerHalf), at(9, 0), at(12, -markerHalf)),
			th.LineStroke, th.LineStroke, 1, "")
	case RelLollipop:
		doc.Circle(tip.x+dir.x*6, tip.y+dir.y*6, 5, th.NodeFill, th.LineStroke, 1, "")
	}
}

// direction returns the unit vector from a to b.
func direction(from, to diagramPoint) diagramPoint {
	dx, dy := to.x-from.x, to.y-from.y
	n := math.Hypot(dx, dy)
	if n == 0 {
		return diagramPoint{0, -1}
	}
	return diagramPoint{dx / n, dy / n}
}

// clipToBox moves p onto the border of the labelled box along the direction
// of next, so a relation always stops at the class box instead of running
// into it (dagre's assignNodeIntersects equivalent).
func clipToBox(p, next diagramPoint, lbl *dagre.NodeLabel) diagramPoint {
	if lbl == nil || lbl.Width <= 0 || lbl.Height <= 0 {
		return p
	}
	dx, dy := next.x-lbl.X, next.y-lbl.Y
	if dx == 0 && dy == 0 {
		return p
	}
	hw, hh := lbl.Width/2, lbl.Height/2
	t := math.Inf(1)
	if dx != 0 {
		t = math.Min(t, hw/math.Abs(dx))
	}
	if dy != 0 {
		t = math.Min(t, hh/math.Abs(dy))
	}
	if math.IsInf(t, 1) {
		return p
	}
	return diagramPoint{x: lbl.X + dx*t, y: lbl.Y + dy*t}
}

// smoothPath builds a Catmull-Rom spline through the points. dagre returns a
// few bend points per relation; a spline through them reproduces Mermaid's
// curveBasis look without overshooting the class boxes.
func smoothPath(pts []diagramPoint) string {
	pts = dedupePoints(pts)
	if len(pts) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "M%.2f,%.2f", pts[0].x, pts[0].y)
	if len(pts) == 2 {
		fmt.Fprintf(&b, " L%.2f,%.2f", pts[1].x, pts[1].y)
		return b.String()
	}
	for i := 0; i+1 < len(pts); i++ {
		p0 := pts[i]
		if i > 0 {
			p0 = pts[i-1]
		}
		p1, p2 := pts[i], pts[i+1]
		p3 := p2
		if i+2 < len(pts) {
			p3 = pts[i+2]
		}
		c1 := diagramPoint{p1.x + (p2.x-p0.x)/6, p1.y + (p2.y-p0.y)/6}
		c2 := diagramPoint{p2.x - (p3.x-p1.x)/6, p2.y - (p3.y-p1.y)/6}
		fmt.Fprintf(&b, " C%.2f,%.2f %.2f,%.2f %.2f,%.2f", c1.x, c1.y, c2.x, c2.y, p2.x, p2.y)
	}
	return b.String()
}

// selfLoop returns a small loop for a relation from a class to itself, which
// dagre removes before layout.
func selfLoop(lbl *dagre.NodeLabel) []diagramPoint {
	right := lbl.X + lbl.Width/2
	return []diagramPoint{
		{x: right, y: lbl.Y - 8},
		{x: right + 24, y: lbl.Y - 16},
		{x: right + 24, y: lbl.Y + 16},
		{x: right, y: lbl.Y + 8},
	}
}

// midpoint returns the point half way along the polyline, like
// utils.calcLabelPosition.
func midpoint(pts []diagramPoint) (float64, float64) {
	if len(pts) == 0 {
		return 0, 0
	}
	if len(pts) == 1 {
		return pts[0].x, pts[0].y
	}
	total := 0.0
	for i := 0; i+1 < len(pts); i++ {
		total += math.Hypot(pts[i+1].x-pts[i].x, pts[i+1].y-pts[i].y)
	}
	if total == 0 {
		return pts[0].x, pts[0].y
	}
	remaining := total / 2
	for i := 0; i+1 < len(pts); i++ {
		seg := math.Hypot(pts[i+1].x-pts[i].x, pts[i+1].y-pts[i].y)
		if remaining <= seg && seg > 0 {
			t := remaining / seg
			return pts[i].x + (pts[i+1].x-pts[i].x)*t, pts[i].y + (pts[i+1].y-pts[i].y)*t
		}
		remaining -= seg
	}
	last := pts[len(pts)-1]
	return last.x, last.y
}

// drawLabel paints an edge label with the background box Mermaid draws, so
// the relation stays readable underneath.
func drawLabel(doc *render.Doc, l *routeLabel, th render.Theme) {
	x0 := l.x - l.w/2
	y0 := l.y - l.h/2
	doc.Rect(x0, y0, l.w, l.h, 2, th.LineLabelBg, "", 0, "")
	doc.Text(l.x, l.y+classFontSize*0.36, l.text, render.TextStyle{
		Family: th.FontFamily, Size: classFontSize, Color: th.LineText, Anchor: "middle",
	}, "")
}

// drawCardinalities places the "1" / "0..*" texts the way
// utils.calcCardinalityPosition does, but clamped to the segment length so a
// short relation never pushes the text onto a class box.
func drawCardinalities(doc *render.Doc, rel *Relation, pts []diagramPoint, st render.TextStyle, th render.Theme) {
	if rel.Cardinality1 != "" {
		x, y := cardinalityPosition(rel.Type1 != RelNone, pts, true)
		drawCardinality(doc, x, y, rel.Cardinality1, st, th)
	}
	if rel.Cardinality2 != "" {
		x, y := cardinalityPosition(rel.Type2 != RelNone, pts, false)
		drawCardinality(doc, x, y, rel.Cardinality2, st, th)
	}
}

// drawCardinality paints one "1" / "0..*" marker. It is centred on the
// relation, so it needs an opaque plate: without one the relation line runs
// straight through the digits.
func drawCardinality(doc *render.Doc, x, y float64, s string, st render.TextStyle, th render.Theme) {
	doc.Text(x, y, s, st, "")
}

// drawCardinalityPlates paints the opaque plate behind every multiplicity
// label, before the relation markers and the class boxes.
func drawCardinalityPlates(doc *render.Doc, rel *Relation, pts []diagramPoint, st render.TextStyle, th render.Theme) {
	if rel.Cardinality1 != "" {
		x, y := cardinalityPosition(rel.Type1 != RelNone, pts, true)
		drawTextPlate(doc, x, y, rel.Cardinality1, st, th)
	}
	if rel.Cardinality2 != "" {
		x, y := cardinalityPosition(rel.Type2 != RelNone, pts, false)
		drawTextPlate(doc, x, y, rel.Cardinality2, st, th)
	}
}

// drawTextPlate paints the opaque plate under a label whose baseline is y.
func drawTextPlate(doc *render.Doc, cx, baseline float64, s string, st render.TextStyle, th render.Theme) {
	size := st.Size
	if size <= 0 {
		size = classFontSize
	}
	w := text.Measure(s, text.Style{Family: st.Family, Size: size, Bold: st.Bold})
	doc.Rect(cx-w/2-labelPlatePadX, baseline-size*0.80-labelPlatePadY,
		w+2*labelPlatePadX, size*1.02+2*labelPlatePadY, 2, th.LineLabelBg, "", 0, "")
}

// label plate padding: enough clearance for a 1px relation line.
const (
	labelPlatePadX = 3.0
	labelPlatePadY = 1.5
)

func cardinalityPosition(hasMarker bool, pts []diagramPoint, first bool) (float64, float64) {
	if len(pts) < 2 {
		if len(pts) == 1 {
			return pts[0].x, pts[0].y
		}
		return 0, 0
	}
	ordered := make([]diagramPoint, len(pts))
	copy(ordered, pts)
	if !first {
		for i, j := 0, len(ordered)-1; i < j; i, j = i+1, j-1 {
			ordered[i], ordered[j] = ordered[j], ordered[i]
		}
	}
	seg := math.Hypot(ordered[1].x-ordered[0].x, ordered[1].y-ordered[0].y)
	if seg <= 0 {
		return ordered[0].x, ordered[0].y
	}
	distance := math.Min(25, seg*0.45)
	if hasMarker && distance < markerLength+8 {
		// Keep the label clear of the marker glyph: a hollow triangle is 17
		// units long, and a multiplicity label sitting on it is unreadable
		// once it has its own background.
		distance = math.Min(markerLength+8, seg*0.9)
	}
	center := pointAlong(ordered, distance)
	angle := math.Atan2(ordered[0].y-center.y, ordered[0].x-center.x)
	d := 5.0
	if hasMarker {
		d = 10
	}
	return math.Sin(angle)*d + center.x,
		-math.Cos(angle)*d + center.y
}

// pointAlong walks distance units along the polyline, mirroring
// utils.calculatePoint.
func pointAlong(pts []diagramPoint, distance float64) diagramPoint {
	if len(pts) == 0 {
		return diagramPoint{}
	}
	remaining := distance
	prev := pts[0]
	for _, p := range pts[1:] {
		seg := math.Hypot(p.x-prev.x, p.y-prev.y)
		if seg == 0 {
			return prev
		}
		if seg < remaining {
			remaining -= seg
			prev = p
			continue
		}
		t := remaining / seg
		return diagramPoint{prev.x + (p.x-prev.x)*t, prev.y + (p.y-prev.y)*t}
	}
	return pts[len(pts)-1]
}

// dedupePoints drops points that repeat the previous one, which happens when
// a route is clipped to a box border that a bend point already touches. A
// spline through duplicate points kinks.
func dedupePoints(pts []diagramPoint) []diagramPoint {
	if len(pts) < 2 {
		return pts
	}
	out := make([]diagramPoint, 0, len(pts))
	out = append(out, pts[0])
	for _, p := range pts[1:] {
		prev := out[len(out)-1]
		if math.Hypot(p.x-prev.x, p.y-prev.y) < 0.5 {
			continue
		}
		out = append(out, p)
	}
	if len(out) == 1 && len(pts) > 1 {
		out = append(out, pts[len(pts)-1])
	}
	return out
}

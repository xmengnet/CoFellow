package erdiagram

import (
	"fmt"
	"math"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/dagre"
	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// edgeCornerRadius is Mermaid's DEFAULT_EDGE_CORNER_RADIUS
// (rendering-util/edgeCornerRadius.ts). Mermaid draws ER relationships with
// d3's curveBasis; this port uses Mermaid's rounded polyline generator
// instead, which keeps the same dagre route with crisp, reviewable corners.
const edgeCornerRadius = 5.0

// placedEntity is one entity after layout.
type placedEntity struct {
	box *box
	x   float64
	y   float64
}

// route is one relationship after layout.
type route struct {
	r   *Relationship
	pts []dagre.Point
}

// trimmed returns the route with its ends pushed out to the entity borders.
func (rt route) trimmed(placed map[string]*placedEntity) []dagre.Point {
	return trimToBoxes(rt.pts, rt.r, placed)
}

// labelPoint returns the centre of the relationship label: the middle of the
// drawn route, so the label always sits midway between the two entity boxes
// instead of hugging one of them. Mermaid anchors the label on dagre's label
// dummy, which is that same middle point for the routes ER diagrams produce.
func (rt route) labelPoint(placed map[string]*placedEntity) (float64, float64) {
	return routeCenter(rt.trimmed(placed))
}

// Label background padding: Mermaid draws the ER label's background rect 4px
// wider and 2px taller than the text on every side.
const (
	labelPadX = 4.0
	labelPadY = 2.0
)

// labelSize returns the size of the label's background box.
func labelSize(label string, th render.Theme) (float64, float64) {
	st := text.Style{Family: th.FontFamily, Size: th.FontSize}
	w, h := text.MeasureLines([]string{label}, st)
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	return w + 2*labelPadX, h + 2*labelPadY
}

// drawRelationshipRoute paints one relationship line and its cardinality
// markers. The label is a separate pass (drawRelationshipLabel) so that it is
// painted after the entity tables and can never be buried under one.
func drawRelationshipRoute(doc *render.Doc, rt route, placed map[string]*placedEntity, th render.Theme) {
	r := rt.r
	pts := rt.trimmed(placed)
	if len(pts) < 2 {
		return
	}
	extra := ""
	if r.Dashed() {
		// Mermaid's `.edge-pattern-dashed { stroke-dasharray: 8,8; }`.
		extra = `stroke-dasharray="8,8"`
	}
	doc.Path(roundedPath(pts, edgeCornerRadius), "none", th.LineStroke, 1, extra)

	bg := orDefault(th.LineLabelBg, "#ffffff")
	if r.Spec.CardB != "" && r.Spec.CardB != MDParent {
		drawCardinality(doc, pts[0], sub(pts[1], pts[0]), r.Spec.CardB, true, th.LineStroke, bg)
	}
	if r.Spec.CardA != "" && r.Spec.CardA != MDParent {
		n := len(pts)
		drawCardinality(doc, pts[n-1], sub(pts[n-1], pts[n-2]), r.Spec.CardA, false, th.LineStroke, bg)
	}
}

// drawRelationshipLabel draws the role text on an opaque background box
// centred on the middle of the route, the way Mermaid places an ER edge label
// (`labelpos: 'c'`). It is the last pass of the renderer, so neither a route,
// a marker nor an entity table can cover the text.
func drawRelationshipLabel(doc *render.Doc, rt route, placed map[string]*placedEntity, th render.Theme) {
	label := rt.r.RoleA
	if label == "" {
		return
	}
	bgW, bgH := labelSize(label, th)
	if bgW <= 0 || bgH <= 0 {
		return
	}
	x, y := rt.labelPoint(placed)
	// A solid background instead of Mermaid's 0.8 alpha: the box has to hide
	// the route underneath for the role text to stay readable.
	doc.Rect(x-bgW/2, y-bgH/2, bgW, bgH, 2,
		orDefault(th.LineLabelBg, "#ffffff"), "", 0, "")
	doc.Text(x, y+th.FontSize*0.36, label, render.TextStyle{
		Family: th.FontFamily, Size: th.FontSize, Color: orDefault(th.LineText, "#333333"), Anchor: "middle",
	}, "")
}

// trimToBoxes pushes the first and last route points out to the entity table
// borders, in case dagre handed back a point inside a box.
func trimToBoxes(points []dagre.Point, r *Relationship, placed map[string]*placedEntity) []dagre.Point {
	pts := make([]dagre.Point, len(points))
	copy(pts, points)
	if len(pts) < 2 {
		return pts
	}
	if a := placed[r.EntityA]; a != nil && len(pts) > 1 {
		pts[0] = pushOutside(pts[0], a, pts[1])
	}
	if b := placed[r.EntityB]; b != nil && len(pts) > 1 {
		n := len(pts)
		pts[n-1] = pushOutside(pts[n-1], b, pts[n-2])
	}
	return pts
}

// pushOutside moves p to the border of pe's box when it lies inside it, along
// the direction from the box centre to p.
func pushOutside(p dagre.Point, pe *placedEntity, away dagre.Point) dagre.Point {
	hw := pe.box.width / 2
	hh := pe.box.height / 2
	dx := p.X - pe.x
	dy := p.Y - pe.y
	if math.Abs(dx) >= hw || math.Abs(dy) >= hh {
		return p
	}
	if dx == 0 && dy == 0 {
		// Degenerate: walk towards the next route point.
		dx = away.X - pe.x
		dy = away.Y - pe.y
		if dx == 0 && dy == 0 {
			return p
		}
	}
	tx, ty := math.Inf(1), math.Inf(1)
	if dx != 0 {
		tx = hw / math.Abs(dx)
	}
	if dy != 0 {
		ty = hh / math.Abs(dy)
	}
	t := math.Min(tx, ty)
	return dagre.Point{X: pe.x + dx*t, Y: pe.y + dy*t}
}

// roundedPath renders the route as straight segments with quadratic corners,
// a direct port of Mermaid's generateRoundedPath (edges.js).
func roundedPath(points []dagre.Point, radius float64) string {
	if len(points) < 2 {
		return ""
	}
	const epsilon = 1e-5
	var b strings.Builder
	size := len(points)
	for i := 0; i < size; i++ {
		curr := points[i]
		switch {
		case i == 0:
			fmt.Fprintf(&b, "M%.2f,%.2f", curr.X, curr.Y)
		case i == size-1:
			fmt.Fprintf(&b, "L%.2f,%.2f", curr.X, curr.Y)
		default:
			prev := points[i-1]
			next := points[i+1]
			dx1, dy1 := curr.X-prev.X, curr.Y-prev.Y
			dx2, dy2 := next.X-curr.X, next.Y-curr.Y
			len1 := math.Hypot(dx1, dy1)
			len2 := math.Hypot(dx2, dy2)
			if len1 < epsilon || len2 < epsilon {
				fmt.Fprintf(&b, "L%.2f,%.2f", curr.X, curr.Y)
				continue
			}
			nx1, ny1 := dx1/len1, dy1/len1
			nx2, ny2 := dx2/len2, dy2/len2
			dot := nx1*nx2 + ny1*ny2
			if dot > 1 {
				dot = 1
			}
			if dot < -1 {
				dot = -1
			}
			angle := math.Acos(dot)
			if angle < epsilon || math.Abs(math.Pi-angle) < epsilon {
				fmt.Fprintf(&b, "L%.2f,%.2f", curr.X, curr.Y)
				continue
			}
			cut := math.Min(radius/math.Sin(angle/2), math.Min(len1/2, len2/2))
			startX := curr.X - nx1*cut
			startY := curr.Y - ny1*cut
			endX := curr.X + nx2*cut
			endY := curr.Y + ny2*cut
			fmt.Fprintf(&b, "L%.2f,%.2f Q%.2f,%.2f %.2f,%.2f",
				startX, startY, curr.X, curr.Y, endX, endY)
		}
	}
	return b.String()
}

// routeCenter returns the middle of the route: the middle point of the point
// list, averaged when the list has an even length. dagre routes an ER edge
// through the dummy nodes of the ranks it skips (plus the label dummy when the
// edge carries a label), so this is the point between the two entity boxes.
func routeCenter(points []dagre.Point) (float64, float64) {
	n := len(points)
	if n == 0 {
		return 0, 0
	}
	if n%2 == 1 {
		return points[n/2].X, points[n/2].Y
	}
	a, b := points[n/2-1], points[n/2]
	return (a.X + b.X) / 2, (a.Y + b.Y) / 2
}

func sub(a, b dagre.Point) dagre.Point {
	return dagre.Point{X: a.X - b.X, Y: a.Y - b.Y}
}

package flow

import (
	"math"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
	"liyp.cc/cofellow/pkg/mermaid/render"
)

// drawStartMarker draws the marker at the source end, pointing out of the
// source node (i.e. backwards along the first segment).
func drawStartMarker(doc *render.Doc, p diagram.Point, dir diagram.Point, kind string, th render.Theme) {
	drawMarker(doc, p, diagram.Point{X: -dir.X, Y: -dir.Y}, kind, th)
}

// drawEndMarker draws the marker at the target end, pointing into the target
// node (forwards along the last segment).
func drawEndMarker(doc *render.Doc, p diagram.Point, dir diagram.Point, kind string, th render.Theme) {
	drawMarker(doc, p, dir, kind, th)
}

func drawMarker(doc *render.Doc, p, dir diagram.Point, kind string, th render.Theme) {
	switch kind {
	case "arrow":
		tip := p
		base := diagram.Point{X: tip.X - dir.X*11, Y: tip.Y - dir.Y*11}
		perp := diagram.Point{X: -dir.Y, Y: dir.X}
		a := diagram.Point{X: base.X + perp.X*5, Y: base.Y + perp.Y*5}
		b := diagram.Point{X: base.X - perp.X*5, Y: base.Y - perp.Y*5}
		doc.Polygon([]render.Point{
			{X: tip.X, Y: tip.Y}, {X: a.X, Y: a.Y}, {X: b.X, Y: b.Y},
		}, th.LineStroke, "", 0, "")
	case "circle":
		c := diagram.Point{X: p.X - dir.X*4, Y: p.Y - dir.Y*4}
		doc.Circle(c.X, c.Y, 4, th.LineLabelBg, th.LineStroke, 1.5, "")
	case "cross":
		c := diagram.Point{X: p.X - dir.X*4, Y: p.Y - dir.Y*4}
		r := 4.0
		doc.Path("M "+num(c.X-r)+" "+num(c.Y-r)+" L "+num(c.X+r)+" "+num(c.Y+r), "none", th.LineStroke, 1.6, "")
		doc.Path("M "+num(c.X-r)+" "+num(c.Y+r)+" L "+num(c.X+r)+" "+num(c.Y-r), "none", th.LineStroke, 1.6, "")
	}
}

// intersectNode returns the point where a ray from the node's centre towards
// target leaves the node's outline.
func intersectNode(n *diagram.Node, target diagram.Point) diagram.Point {
	dx := target.X - n.X
	dy := target.Y - n.Y
	if math.Abs(dx) < 1e-6 && math.Abs(dy) < 1e-6 {
		return diagram.Point{X: n.X, Y: n.Y}
	}
	hw, hh := n.Width/2, n.Height/2
	switch n.Shape {
	case diagram.ShapeCircle, diagram.ShapeDoubleCircle:
		r := math.Min(hw, hh)
		d := math.Hypot(dx, dy)
		return diagram.Point{X: n.X + dx/d*r, Y: n.Y + dy/d*r}
	case diagram.ShapeDiamond:
		d := math.Abs(dx)/hw + math.Abs(dy)/hh
		return diagram.Point{X: n.X + dx/d, Y: n.Y + dy/d}
	case diagram.ShapeStart:
		r := math.Min(hw, hh)
		d := math.Hypot(dx, dy)
		return diagram.Point{X: n.X + dx/d*r, Y: n.Y + dy/d*r}
	default:
		// Rectangle intersection: scale the direction until one axis hits the
		// border. Polygons are close enough to their bounding box that the
		// difference is hidden by the marker.
		tx, ty := math.Inf(1), math.Inf(1)
		if dx != 0 {
			tx = hw / math.Abs(dx)
		}
		if dy != 0 {
			ty = hh / math.Abs(dy)
		}
		t := math.Min(tx, ty)
		return diagram.Point{X: n.X + dx*t, Y: n.Y + dy*t}
	}
}

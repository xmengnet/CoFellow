package flow

import (
	"math"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
)

// edgePath turns a routed polyline into SVG path data.
//
// Mermaid's classic flowchart defaults to a basis curve through dagre's
// orthogonal points; we offer the same three shapes it exposes:
// "linear" (straight segments), "basis" (a smooth B-spline) and "rounded"
// (straight segments with rounded corners). The default is "rounded" because
// it matches Mermaid's rendered look most closely on orthogonal routes while
// staying robust for hand-written point lists.
func edgePath(points []diagram.Point, curve string) string {
	if len(points) < 2 {
		return ""
	}
	switch curve {
	case "linear":
		return linearPath(points)
	case "basis":
		return basisPath(points)
	case "step":
		return stepPath(points)
	default:
		return roundedPath(points, 8)
	}
}

func linearPath(pts []diagram.Point) string {
	var b []byte
	b = append(b, 'M')
	for i, p := range pts {
		if i == 0 {
			b = append(b, ' ')
		} else {
			b = append(b, 'L', ' ')
		}
		b = appendNum(b, p.X)
		b = append(b, ' ')
		b = appendNum(b, p.Y)
		b = append(b, ' ')
	}
	return string(b[:len(b)-1])
}

func stepPath(pts []diagram.Point) string {
	if len(pts) < 2 {
		return ""
	}
	var b []byte
	b = append(b, 'M')
	for i, p := range pts {
		if i == 0 {
			b = append(b, ' ')
			b = appendNum(b, p.X)
			b = append(b, ' ')
			b = appendNum(b, p.Y)
			continue
		}
		prev := pts[i-1]
		midY := (prev.Y + p.Y) / 2
		b = append(b, 'L', ' ')
		b = appendNum(b, prev.X)
		b = append(b, ' ')
		b = appendNum(b, midY)
		b = append(b, 'L', ' ')
		b = appendNum(b, p.X)
		b = append(b, ' ')
		b = appendNum(b, midY)
		b = append(b, 'L', ' ')
		b = appendNum(b, p.X)
		b = append(b, ' ')
		b = appendNum(b, p.Y)
	}
	return string(b)
}

// roundedPath is a polyline whose corners are quadratic arcs of radius r.
func roundedPath(pts []diagram.Point, r float64) string {
	pts = dedupe(pts)
	if len(pts) < 2 {
		return ""
	}
	var b []byte
	b = append(b, 'M', ' ')
	b = appendNum(b, pts[0].X)
	b = append(b, ' ')
	b = appendNum(b, pts[0].Y)
	for i := 1; i < len(pts)-1; i++ {
		prev, cur, next := pts[i-1], pts[i], pts[i+1]
		r1 := dist(prev, cur)
		r2 := dist(cur, next)
		radius := math.Min(r, math.Min(r1/2, r2/2))
		if radius < 0.5 {
			b = append(b, 'L', ' ')
			b = appendNum(b, cur.X)
			b = append(b, ' ')
			b = appendNum(b, cur.Y)
			continue
		}
		p1 := lerp(cur, prev, radius/r1)
		p2 := lerp(cur, next, radius/r2)
		b = append(b, 'L', ' ')
		b = appendNum(b, p1.X)
		b = append(b, ' ')
		b = appendNum(b, p1.Y)
		b = append(b, 'Q', ' ')
		b = appendNum(b, cur.X)
		b = append(b, ' ')
		b = appendNum(b, cur.Y)
		b = append(b, ' ')
		b = appendNum(b, p2.X)
		b = append(b, ' ')
		b = appendNum(b, p2.Y)
	}
	last := pts[len(pts)-1]
	b = append(b, 'L', ' ')
	b = appendNum(b, last.X)
	b = append(b, ' ')
	b = appendNum(b, last.Y)
	return string(b)
}

// basisPath is a cubic B-spline through the points, the curve d3's
// curveBasis draws and Mermaid uses by default.
func basisPath(pts []diagram.Point) string {
	pts = dedupe(pts)
	if len(pts) < 2 {
		return ""
	}
	if len(pts) == 2 {
		return linearPath(pts)
	}
	var b []byte
	b = append(b, 'M', ' ')
	b = appendNum(b, pts[0].X)
	b = append(b, ' ')
	b = appendNum(b, pts[0].Y)
	for i := 0; i < len(pts)-1; i++ {
		p0 := pts[max(i-1, 0)]
		p1 := pts[i]
		p2 := pts[i+1]
		p3 := pts[min(i+2, len(pts)-1)]
		c1 := diagram.Point{
			X: p1.X + (p2.X-p0.X)/6,
			Y: p1.Y + (p2.Y-p0.Y)/6,
		}
		c2 := diagram.Point{
			X: p2.X - (p3.X-p1.X)/6,
			Y: p2.Y - (p3.Y-p1.Y)/6,
		}
		b = append(b, 'C', ' ')
		b = appendNum(b, c1.X)
		b = append(b, ' ')
		b = appendNum(b, c1.Y)
		b = append(b, ' ')
		b = appendNum(b, c2.X)
		b = append(b, ' ')
		b = appendNum(b, c2.Y)
		b = append(b, ' ')
		b = appendNum(b, p2.X)
		b = append(b, ' ')
		b = appendNum(b, p2.Y)
	}
	return string(b)
}

func dedupe(pts []diagram.Point) []diagram.Point {
	out := pts[:0]
	for _, p := range pts {
		if len(out) == 0 || math.Hypot(p.X-out[len(out)-1].X, p.Y-out[len(out)-1].Y) > 0.01 {
			out = append(out, p)
		}
	}
	return out
}

func dist(a, b diagram.Point) float64 {
	return math.Hypot(b.X-a.X, b.Y-a.Y)
}

func lerp(from, to diagram.Point, t float64) diagram.Point {
	return diagram.Point{X: from.X + (to.X-from.X)*t, Y: from.Y + (to.Y-from.Y)*t}
}

func appendNum(b []byte, f float64) []byte {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		f = 0
	}
	return append(b, renderNumber(f)...)
}

func renderNumber(f float64) string {
	return num(f)
}

// pathPoints returns the polyline a marker should use: the first or last
// segment, whichever points into the node.
func startDirection(points []diagram.Point) diagram.Point {
	for i := 1; i < len(points); i++ {
		if dist(points[0], points[i]) > 0.2 {
			return unit(points[1], points[0])
		}
	}
	return diagram.Point{X: 0, Y: -1}
}

func endDirection(points []diagram.Point) diagram.Point {
	for i := len(points) - 2; i >= 0; i-- {
		if dist(points[len(points)-1], points[i]) > 0.2 {
			return unit(points[i], points[len(points)-1])
		}
	}
	return diagram.Point{X: 0, Y: 1}
}

func unit(from, to diagram.Point) diagram.Point {
	d := dist(from, to)
	if d < 0.001 {
		return diagram.Point{X: 0, Y: 1}
	}
	return diagram.Point{X: (to.X - from.X) / d, Y: (to.Y - from.Y) / d}
}

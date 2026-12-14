package statediagram

import (
	"fmt"
	"math"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/dagre"
	"liyp.cc/cofellow/pkg/mermaid/render"
)

// drawStateShape paints the body of one state: the box, the special start /
// end / fork / join / choice glyphs, and the divider under a description. The
// strings come later, in drawStateText, so a border or a divider can never be
// painted across a state name.
func drawStateShape(doc *render.Doc, b *stateBox, th render.Theme, fontSize float64, d *Diagram) {
	fill, _ := stateColors(b.style, th)
	switch b.state.Type {
	case StateStart:
		r := stateStartRadius
		doc.Circle(b.x, b.y, r, specialStateColor(th), specialStateColor(th), 0, "")
		return
	case StateEnd:
		r := stateSizeUnit + stateMiniPadding
		doc.Circle(b.x, b.y, r, th.NodeFill, stateBorderColor(b.style, th), 1.5, "")
		doc.Circle(b.x, b.y, stateSizeUnit, specialStateColor(th), specialStateColor(th), 0, "")
		return
	case StateFork, StateJoin:
		doc.Rect(b.x-b.w/2, b.y-b.h/2, b.w, b.h, 0, specialStateColor(th), specialStateColor(th), 1, "")
		return
	case StateChoice:
		hw, hh := b.w/2, b.h/2
		pts := []render.Point{
			{X: b.x, Y: b.y - hh},
			{X: b.x + hw, Y: b.y},
			{X: b.x, Y: b.y + hh},
			{X: b.x - hw, Y: b.y},
		}
		doc.Polygon(pts, fill, stateBorderColor(b.style, th), 1, "")
		return
	case StateDivider:
		doc.Path(fmt.Sprintf("M%.2f,%.2f L%.2f,%.2f", b.x-b.w/2, b.y, b.x+b.w/2, b.y),
			"none", th.LineStroke, 1, "stroke-dasharray=\"3 3\"")
		return
	case StateGroup:
		// A composite's frame and title are painted by drawFrame.
		return
	}
	x0 := b.x - b.w/2
	y0 := b.y - b.h/2
	doc.Rect(x0, y0, b.w, b.h, stateRadius, fill, stateBorderColor(b.style, th), 1, "")
	if len(b.descr) == 0 {
		return
	}
	titleH := fontSize * 1.35
	dividerY := y0 + statePadding + titleH + stateDividerMarg/2
	doc.Path(fmt.Sprintf("M%.2f,%.2f L%.2f,%.2f", x0, dividerY, x0+b.w, dividerY), "none", th.LineStroke, 1, "")
}

// drawStateText paints a state name (and its description lines). It runs in
// the label pass, after every border, divider and transition.
func drawStateText(doc *render.Doc, b *stateBox, th render.Theme, fontSize float64, d *Diagram) {
	if len(b.lines) == 0 || b.lines[0] == "" {
		return
	}
	if b.state.Type == StateGroup {
		// A composite state's name belongs to its frame.
		return
	}
	y0 := b.y - b.h/2
	style := render.TextStyle{Family: th.FontFamily, Size: fontSize, Color: stateTextColor(b.style, th)}
	if len(b.descr) == 0 {
		doc.Text(b.x, b.y+fontSize*0.36, b.lines[0], style, "")
		return
	}
	titleH := fontSize * 1.35
	doc.Text(b.x, y0+statePadding+titleH*0.8, b.lines[0], render.TextStyle{
		Family: th.FontFamily, Size: fontSize, Bold: true, Color: style.Color, Anchor: "middle",
	}, "")
	dividerY := y0 + statePadding + titleH + stateDividerMarg/2
	for i, line := range b.descr {
		baseline := dividerY + stateDividerMarg/2 + titleH*0.8 + float64(i)*titleH
		doc.Text(b.x, baseline, line, style, "")
	}
}

// drawFrameShape paints the rounded rectangle of a composite state. Its name
// is painted later, in drawFrameLabel.
func drawFrameShape(doc *render.Doc, f frame, th render.Theme, d *Diagram) {
	x0 := f.x - f.w/2
	y0 := f.y - f.h/2
	fill := th.ClusterFill
	stroke := th.NodeStroke
	if f.state != nil {
		if st := d.StyleOf(f.state); st != nil {
			if v := st["fill"]; v != "" {
				fill = v
			}
			if v := st["stroke"]; v != "" {
				stroke = v
			}
		}
	}
	doc.Rect(x0, y0, f.w, f.h, stateRadius, fill, stroke, 1, "")
}

// drawFrameLabel paints a composite state's name into its frame.
func drawFrameLabel(doc *render.Doc, f frame, th render.Theme, fontSize float64, d *Diagram) {
	if f.state == nil || d.HideEmptyDescription || f.state.Label() == "" {
		return
	}
	x0 := f.x - f.w/2
	y0 := f.y - f.h/2
	doc.Text(x0+10, y0+fontSize+4, f.state.Label(), render.TextStyle{
		Family: th.FontFamily, Size: fontSize, Bold: true, Color: th.NodeText, Anchor: "start",
	}, "")
}

// drawNoteShape paints a note with the folded corner of Mermaid's note shape.
func drawNoteShape(doc *render.Doc, n *noteBox, th render.Theme) {
	x0 := n.x - n.w/2
	y0 := n.y - n.h/2
	fold := 8.0
	doc.Path(fmt.Sprintf("M%.2f,%.2f L%.2f,%.2f L%.2f,%.2f L%.2f,%.2f L%.2f,%.2f Z",
		x0, y0, x0+n.w-fold, y0, x0+n.w, y0+fold, x0+n.w, y0+n.h, x0, y0+n.h),
		noteFill(th), noteStrokeColor(th), 1, "")
	doc.Path(fmt.Sprintf("M%.2f,%.2f L%.2f,%.2f L%.2f,%.2f",
		x0+n.w-fold, y0, x0+n.w-fold, y0+fold, x0+n.w, y0+fold), "none", noteStrokeColor(th), 1, "")
}

// drawNoteText paints a note's text on the body drawn by drawNoteShape.
func drawNoteText(doc *render.Doc, n *noteBox, th render.Theme, fontSize float64) {
	x0 := n.x - n.w/2
	y0 := n.y - n.h/2
	for i, line := range n.text {
		baseline := y0 + statePadding + fontSize*0.9 + float64(i)*fontSize*1.35
		doc.Text(x0+statePadding, baseline, line, render.TextStyle{
			Family: th.FontFamily, Size: fontSize, Color: th.LineText, Anchor: "start",
		}, "")
	}
}

// drawNoteLink draws the dotted connector between a positioned note and its
// state.
func drawNoteLink(doc *render.Doc, n *noteBox, boxes []*stateBox, th render.Theme) {
	target := boxByID(boxes, n.note.Target)
	if target == nil {
		return
	}
	var x1, x2 float64
	if n.x < target.x {
		x1, x2 = n.x+n.w/2, target.x-target.w/2
	} else {
		x1, x2 = n.x-n.w/2, target.x+target.w/2
	}
	doc.Path(fmt.Sprintf("M%.2f,%.2f L%.2f,%.2f", x1, n.y, x2, target.y),
		"none", th.LineStroke, 1, "stroke-dasharray=\"3 3\"")
}

// drawTransition paints a transition as a smooth curve with Mermaid's filled
// arrow head.
func drawTransition(doc *render.Doc, pts []point, th render.Theme) {
	doc.Path(smoothPath(pts), "none", th.LineStroke, 1, "")
	tip := pts[len(pts)-1]
	dir := direction(tip, pts[len(pts)-2])
	perp := point{-dir.y, dir.x}
	at := func(d, side float64) render.Point {
		return render.Point{
			X: tip.x + dir.x*d + perp.x*side,
			Y: tip.y + dir.y*d + perp.y*side,
		}
	}
	// `M 19,7 L9,11 L9,3 Z` scaled to a 12 unit long head.
	doc.Polygon([]render.Point{at(0, 0), at(11, 4), at(11, -4)}, th.LineStroke, th.LineStroke, 1, "")
}

func drawEdgeLabel(doc *render.Doc, l *edgeLabel, th render.Theme, fontSize float64) {
	x0 := l.x - l.w/2
	y0 := l.y - l.h/2
	doc.Rect(x0, y0, l.w, l.h, 2, th.LineLabelBg, "", 0, "")
	doc.Text(l.x, l.y+fontSize*0.36, l.text, render.TextStyle{
		Family: th.FontFamily, Size: fontSize, Color: th.LineText, Anchor: "middle",
	}, "")
}

func stateColors(style map[string]string, th render.Theme) (fill, stroke string) {
	fill = th.NodeFill
	stroke = th.NodeStroke
	if v := style["fill"]; v != "" {
		fill = v
	}
	if v := style["stroke"]; v != "" {
		stroke = v
	}
	return fill, stroke
}

func stateBorderColor(style map[string]string, th render.Theme) string {
	if v := style["stroke"]; v != "" {
		return v
	}
	return th.NodeStroke
}

func stateTextColor(style map[string]string, th render.Theme) string {
	if v := style["color"]; v != "" {
		return v
	}
	return th.NodeText
}

func specialStateColor(th render.Theme) string {
	if th.Dark {
		return "#e6edf3"
	}
	return "#333333"
}

func noteFill(th render.Theme) string {
	if th.Dark {
		return "#2d333b"
	}
	return "#fff5ad"
}

func noteStrokeColor(th render.Theme) string {
	if th.Dark {
		return "#6b7280"
	}
	return "#aaaa33"
}

func direction(from, to point) point {
	dx, dy := to.x-from.x, to.y-from.y
	n := math.Hypot(dx, dy)
	if n == 0 {
		return point{0, -1}
	}
	return point{dx / n, dy / n}
}

// smoothPath builds a Catmull-Rom spline through dagre's route points.
func smoothPath(pts []point) string {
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
		c1 := point{p1.x + (p2.x-p0.x)/6, p1.y + (p2.y-p0.y)/6}
		c2 := point{p2.x - (p3.x-p1.x)/6, p2.y - (p3.y-p1.y)/6}
		fmt.Fprintf(&b, " C%.2f,%.2f %.2f,%.2f %.2f,%.2f", c1.x, c1.y, c2.x, c2.y, p2.x, p2.y)
	}
	return b.String()
}

func selfLoopPoints(lbl *dagre.NodeLabel) []point {
	top := lbl.Y - lbl.Height/2
	bottom := lbl.Y + lbl.Height/2
	right := lbl.X + lbl.Width/2
	return []point{
		{x: right, y: top + 10},
		{x: right + 26, y: top + 4},
		{x: right + 26, y: bottom - 4},
		{x: right, y: bottom - 10},
	}
}

func midpoint(pts []point) (float64, float64) {
	if len(pts) == 0 {
		return 0, 0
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

// clipPoint moves p onto the border of a node shape along the direction of
// next. Circles (start and end pseudo states) are clipped radially, every
// other shape by its bounding box, like dagre-d3's intersect.
func clipPoint(p, next point, lbl *dagre.NodeLabel, st *State) point {
	if lbl == nil || lbl.Width <= 0 || lbl.Height <= 0 {
		return p
	}
	dx, dy := next.x-lbl.X, next.y-lbl.Y
	if dx == 0 && dy == 0 {
		return p
	}
	if st != nil && (st.Type == StateStart || st.Type == StateEnd || st.Type == StateChoice) {
		r := math.Min(lbl.Width, lbl.Height) / 2
		if r > 0 {
			// A diamond's inscribed circle is half its width; using the
			// bounding box for the choice state is close enough.
			n := math.Hypot(dx, dy)
			return point{x: lbl.X + dx/n*r, y: lbl.Y + dy/n*r}
		}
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
	return point{x: lbl.X + dx*t, y: lbl.Y + dy*t}
}

// edgeInfo remembers the visual endpoints of a transition and, for a
// composite state, which frame the route has to be clipped to.
type edgeInfo struct {
	name       string
	from, to   string
	fromGroup  string
	toGroup    string
	layoutFrom string
	layoutTo   string
}

// representativeState returns an inner state of a composite that can stand in
// for it during layout. Start/end pseudo states are preferred because they
// always sit at the boundary of the composite.
func representativeState(d *Diagram, composite, other string) string {
	children := d.Children(composite)
	var fallback string
	for _, c := range children {
		if c.ID == other {
			continue
		}
		if c.Type == StateStart {
			return c.ID
		}
		if fallback == "" && c.Type != StateEnd && c.Type != StateGroup {
			fallback = c.ID
		}
	}
	if fallback != "" {
		return fallback
	}
	for _, c := range children {
		if c.ID != other {
			return c.ID
		}
	}
	return ""
}

func frameByID(frames []frame, id string) *frame {
	for i := range frames {
		if frames[i].state != nil && frames[i].state.ID == id {
			return &frames[i]
		}
	}
	return nil
}

// trimInside drops route points that fall inside the given box, which happens
// when a route is anchored on a representative inside a cluster frame.
func trimInside(pts []point, lbl *dagre.NodeLabel, atStart bool) []point {
	if lbl == nil || lbl.Width <= 0 || lbl.Height <= 0 || len(pts) < 3 {
		return pts
	}
	inner := func(p point) bool {
		return math.Abs(p.x-lbl.X) < lbl.Width/2-1 && math.Abs(p.y-lbl.Y) < lbl.Height/2-1
	}
	if atStart {
		for len(pts) > 2 && inner(pts[1]) {
			pts = append(pts[:1], pts[2:]...)
		}
		return pts
	}
	for len(pts) > 2 && inner(pts[len(pts)-2]) {
		pts = append(pts[:len(pts)-2], pts[len(pts)-1])
	}
	return pts
}

// pathLength returns the total length of a polyline.
func pathLength(pts []point) float64 {
	total := 0.0
	for i := 0; i+1 < len(pts); i++ {
		total += math.Hypot(pts[i+1].x-pts[i].x, pts[i+1].y-pts[i].y)
	}
	return total
}

// dedupePoints drops points that repeat the previous one, which happens when
// a route is clipped to a box border that a bend point already touches. A
// spline through duplicate points kinks.
func dedupePoints(pts []point) []point {
	if len(pts) < 2 {
		return pts
	}
	out := make([]point, 0, len(pts))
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

// divider is one dashed line that separates two concurrent regions of a
// composite state, like the `--` statement in the source.
type divider struct{ x1, y1, x2, y2 float64 }

// regionDividers computes the separation lines between the regions of every
// composite state that declares a `--` divider.
func regionDividers(d *Diagram, boxes []*stateBox, frames []frame) []divider {
	var out []divider
	for _, s := range d.States {
		if s.Type != StateGroup {
			continue
		}
		count := regionCount(d, s.ID)
		if count < 2 {
			continue
		}
		fr := frameByID(frames, s.ID)
		if fr == nil {
			continue
		}
		bounds := make([]*boxRect, count)
		for _, b := range boxes {
			if b.state.Parent != s.ID {
				continue
			}
			idx := b.state.Region
			if idx < 0 || idx >= count {
				continue
			}
			r := bounds[idx]
			if r == nil {
				bounds[idx] = &boxRect{x0: b.x - b.w/2, y0: b.y - b.h/2, x1: b.x + b.w/2, y1: b.y + b.h/2}
				continue
			}
			r.x0 = math.Min(r.x0, b.x-b.w/2)
			r.y0 = math.Min(r.y0, b.y-b.h/2)
			r.x1 = math.Max(r.x1, b.x+b.w/2)
			r.y1 = math.Max(r.y1, b.y+b.h/2)
		}
		left := fr.x - fr.w/2
		right := fr.x + fr.w/2
		top := fr.y - fr.h/2
		bottom := fr.y + fr.h/2
		for i := 0; i+1 < count; i++ {
			a, b := bounds[i], bounds[i+1]
			if a == nil || b == nil {
				continue
			}
			acx, acy := (a.x0+a.x1)/2, (a.y0+a.y1)/2
			bcx, bcy := (b.x0+b.x1)/2, (b.y0+b.y1)/2
			if math.Abs(bcx-acx) >= math.Abs(bcy-acy) {
				x := math.Max(left+6, math.Min(right-6, (acx+bcx)/2))
				out = append(out, divider{x1: x, y1: top + 6, x2: x, y2: bottom - 6})
				continue
			}
			y := math.Max(top+6, math.Min(bottom-6, (acy+bcy)/2))
			out = append(out, divider{x1: left + 6, y1: y, x2: right - 6, y2: y})
		}
	}
	return out
}

// boxRect is an axis aligned rectangle used while measuring regions.
type boxRect struct{ x0, y0, x1, y1 float64 }

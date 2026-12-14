package flow

import (
	"math"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/diagram"
	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Node padding follows Mermaid's classic flowchart sizing: a label gets
// padding on both axes, and rectangles add twice that on each side.
const nodePadding float64 = 15

// wrapWidth is Mermaid's default flowchart wrapping width.
const wrapWidth = 200

// measureNodes wraps every label and computes the box it needs.
func measureNodes(d *diagram.Diagram, th render.Theme) {
	for _, n := range d.Nodes {
		st := labelStyle(th, n.Styles)
		n.Lines = wrapLabel(n.Label, st)
		n.Width, n.Height = nodeSize(n.Shape, n.Lines, st)
	}
}

func wrapLabel(label string, st text.Style) []string {
	if label == "" {
		return nil
	}
	return text.Wrap(label, st, wrapWidth)
}

func labelStyle(th render.Theme, styles map[string]string) text.Style {
	size := th.FontSize
	if v := styles["font-size"]; v != "" {
		size = parsePx(v, size)
	}
	return text.Style{Family: th.FontFamily, Size: size}
}

// nodeSize returns the box a shape needs for its label.
func nodeSize(shape diagram.Shape, lines []string, st text.Style) (w, h float64) {
	lw, lh := text.MeasureLines(lines, st)
	pad := nodePadding
	switch shape {
	case diagram.ShapeRect, diagram.ShapeRounded, diagram.ShapeData, diagram.ShapeNote, diagram.ShapeState:
		return lw + pad*4, lh + pad*2
	case diagram.ShapeStadium:
		return lw + pad*4, lh + pad*2
	case diagram.ShapeSubroutine:
		return lw + pad*4 + 12, lh + pad*2
	case diagram.ShapeCylinder:
		return lw + pad*4, lh + pad*3.4
	case diagram.ShapeDiamond:
		// A diamond needs more room: the text sits on the diagonal.
		return math.Max(lw+pad*4, 80), math.Max(lh+pad*3, 60)
	case diagram.ShapeHexagon:
		return lw + pad*5, lh + pad*2
	case diagram.ShapeParallelogram, diagram.ShapeParallelogramAlt:
		return lw + pad*5, lh + pad*2
	case diagram.ShapeTrapezoid, diagram.ShapeTrapezoidAlt:
		return lw + pad*5, lh + pad*2
	case diagram.ShapeAsymmetric:
		return lw + pad*5, lh + pad*2
	case diagram.ShapeCircle:
		d := math.Max(lw+pad*4, lh+pad*4)
		return d, d
	case diagram.ShapeDoubleCircle:
		d := math.Max(lw+pad*5, lh+pad*5)
		return d, d
	case diagram.ShapeStart:
		return 20, 20
	case diagram.ShapeEnd:
		return 24, 24
	case diagram.ShapeFork:
		return 80, 10
	default:
		return lw + pad*4, lh + pad*2
	}
}

// drawNode paints one node at its laid-out centre.
func drawNode(doc *render.Doc, n *diagram.Node, th render.Theme) {
	x, y, w, h := n.X, n.Y, n.Width, n.Height
	fill, stroke, strokeWidth, dash, textColor := nodeColors(n, th)
	extra := styleExtra("", dash)
	switch n.Shape {
	case diagram.ShapeRounded:
		doc.Rect(x-w/2, y-h/2, w, h, 5, fill, stroke, strokeWidth, extra)
	case diagram.ShapeStadium:
		doc.Rect(x-w/2, y-h/2, w, h, h/2, fill, stroke, strokeWidth, extra)
	case diagram.ShapeSubroutine:
		doc.Rect(x-w/2, y-h/2, w, h, 0, fill, stroke, strokeWidth, extra)
		doc.Path(linePath(x-w/2+5, y-h/2, x-w/2+5, y+h/2), "none", stroke, strokeWidth, "")
		doc.Path(linePath(x+w/2-5, y-h/2, x+w/2-5, y+h/2), "none", stroke, strokeWidth, "")
	case diagram.ShapeCylinder:
		drawCylinder(doc, x, y, w, h, fill, stroke, strokeWidth)
	case diagram.ShapeCircle:
		doc.Circle(x, y, math.Min(w, h)/2, fill, stroke, strokeWidth, extra)
	case diagram.ShapeDoubleCircle:
		r := math.Min(w, h) / 2
		doc.Circle(x, y, r, fill, stroke, strokeWidth, extra)
		doc.Circle(x, y, r-4, "none", stroke, strokeWidth, "")
	case diagram.ShapeDiamond:
		doc.Polygon([]render.Point{
			{X: x, Y: y - h/2}, {X: x + w/2, Y: y},
			{X: x, Y: y + h/2}, {X: x - w/2, Y: y},
		}, fill, stroke, strokeWidth, extra)
	case diagram.ShapeHexagon:
		inset := math.Min(w/4, h/2)
		doc.Polygon([]render.Point{
			{X: x - w/2, Y: y}, {X: x - w/2 + inset, Y: y - h/2},
			{X: x + w/2 - inset, Y: y - h/2}, {X: x + w/2, Y: y},
			{X: x + w/2 - inset, Y: y + h/2}, {X: x - w/2 + inset, Y: y + h/2},
		}, fill, stroke, strokeWidth, extra)
	case diagram.ShapeParallelogram:
		skew := math.Min(w/4, h)
		doc.Polygon([]render.Point{
			{X: x - w/2 + skew, Y: y - h/2}, {X: x + w/2, Y: y - h/2},
			{X: x + w/2 - skew, Y: y + h/2}, {X: x - w/2, Y: y + h/2},
		}, fill, stroke, strokeWidth, extra)
	case diagram.ShapeParallelogramAlt:
		skew := math.Min(w/4, h)
		doc.Polygon([]render.Point{
			{X: x - w/2, Y: y - h/2}, {X: x + w/2 - skew, Y: y - h/2},
			{X: x + w/2, Y: y + h/2}, {X: x - w/2 + skew, Y: y + h/2},
		}, fill, stroke, strokeWidth, extra)
	case diagram.ShapeTrapezoid:
		inset := math.Min(w/6, h)
		doc.Polygon([]render.Point{
			{X: x - w/2 + inset, Y: y - h/2}, {X: x + w/2 - inset, Y: y - h/2},
			{X: x + w/2, Y: y + h/2}, {X: x - w/2, Y: y + h/2},
		}, fill, stroke, strokeWidth, extra)
	case diagram.ShapeTrapezoidAlt:
		inset := math.Min(w/6, h)
		doc.Polygon([]render.Point{
			{X: x - w/2, Y: y - h/2}, {X: x + w/2, Y: y - h/2},
			{X: x + w/2 - inset, Y: y + h/2}, {X: x - w/2 + inset, Y: y + h/2},
		}, fill, stroke, strokeWidth, extra)
	case diagram.ShapeAsymmetric:
		doc.Polygon([]render.Point{
			{X: x - w/2, Y: y - h/2}, {X: x + w/2 - 10, Y: y - h/2},
			{X: x + w/2, Y: y}, {X: x + w/2 - 10, Y: y + h/2},
			{X: x - w/2, Y: y + h/2},
		}, fill, stroke, strokeWidth, extra)
	case diagram.ShapeStart:
		doc.Circle(x, y, math.Min(w, h)/2, textColor, textColor, 0, "")
	case diagram.ShapeEnd:
		doc.Circle(x, y, math.Min(w, h)/2, "none", textColor, 2, "")
	case diagram.ShapeFork:
		doc.Rect(x-w/2, y-h/2, w, h, 2, textColor, textColor, 0, "")
	default:
		doc.Rect(x-w/2, y-h/2, w, h, 0, fill, stroke, strokeWidth, extra)
	}
	if n.Shape == diagram.ShapeStart || n.Shape == diagram.ShapeEnd || n.Shape == diagram.ShapeFork {
		return
	}
	measure := labelStyle(th, n.Styles)
	doc.TextLines(x, y, n.Lines, render.TextStyle{
		Family: measure.Family, Size: measure.Size, Color: textColor, Anchor: "middle",
	}, "")
}

func drawCylinder(doc *render.Doc, x, y, w, h float64, fill, stroke string, sw float64) {
	rx, ry := w/2, math.Min(h*0.18, 12)
	top := y - h/2 + ry
	bottom := y + h/2 - ry
	var d string
	d = "M " + num(x-rx) + " " + num(top) +
		" C " + num(x-rx) + " " + num(top-ry) + ", " + num(x+rx) + " " + num(top-ry) + ", " + num(x+rx) + " " + num(top) +
		" L " + num(x+rx) + " " + num(bottom) +
		" C " + num(x+rx) + " " + num(bottom+ry) + ", " + num(x-rx) + " " + num(bottom+ry) + ", " + num(x-rx) + " " + num(bottom) +
		" Z"
	doc.Path(d, fill, stroke, sw, "")
	// The lid's front half, so the cylinder reads as a database.
	doc.Path("M "+num(x-rx)+" "+num(top)+" C "+num(x-rx)+" "+num(top+ry)+", "+num(x+rx)+" "+num(top+ry)+", "+num(x+rx)+" "+num(top), "none", stroke, sw, "")
}

func nodeColors(n *diagram.Node, th render.Theme) (fill, stroke string, sw float64, dash, textColor string) {
	fill, stroke = th.NodeFill, th.NodeStroke
	textColor = th.NodeText
	sw = 1
	if v := n.Styles["fill"]; v != "" {
		fill = v
	}
	if v := n.Styles["stroke"]; v != "" {
		stroke = v
	}
	if v := n.Styles["color"]; v != "" {
		textColor = v
	}
	if v := n.Styles["stroke-width"]; v != "" {
		sw = parsePx(v, sw)
	}
	dash = n.Styles["stroke-dasharray"]
	return
}

func styleExtra(extra, dash string) string {
	if dash != "" {
		return extra + ` stroke-dasharray="` + dash + `"`
	}
	return extra
}

func linePath(x1, y1, x2, y2 float64) string {
	return "M " + num(x1) + " " + num(y1) + " L " + num(x2) + " " + num(y2)
}

func num(f float64) string {
	return render.Number(f)
}

func parsePx(s string, def float64) float64 {
	var f float64
	var seen bool
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			f = f*10 + float64(c-'0')
			seen = true
		} else if c == '.' {
			frac := 0.1
			for i++; i < len(s); i++ {
				if s[i] < '0' || s[i] > '9' {
					break
				}
				f += float64(s[i]-'0') * frac
				frac /= 10
			}
			seen = true
			break
		} else if seen {
			break
		}
	}
	if !seen {
		return def
	}
	if neg {
		return -f
	}
	return f
}

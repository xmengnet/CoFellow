package mermaid

import (
	"encoding/xml"
	"math"
	"regexp"
	"strconv"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/text"
)

// TextSpan is one text run of a rendered diagram, in drawing coordinates
// (origin at the top-left of the SVG viewBox).
type TextSpan struct {
	X, Y, W, H float64
	Text       string
}

// TextLayout is the selectable text of a diagram plus the drawing size those
// coordinates refer to.
type TextLayout struct {
	Width  float64
	Height float64
	Spans  []TextSpan
}

type affine struct{ a, b, c, d, e, f float64 }

func identity() affine { return affine{a: 1, d: 1} }

func (m affine) mul(n affine) affine {
	return affine{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

func (m affine) point(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

var transformRe = regexp.MustCompile(`(translate|scale|matrix)\s*\(([^)]*)\)`)

// TextSpans extracts every <text> run from a rendered SVG, following group
// translations. The desktop client overlays a selection layer with these
// boxes; the picture itself cannot be selected.
func TextSpans(svg string) TextLayout {
	dec := xml.NewDecoder(strings.NewReader(svg))
	var out TextLayout
	var stack []affine
	cur := identity()
	rootMinX, rootMinY := 0.0, 0.0
	inText := 0
	var buf strings.Builder
	var tx, ty, fontSize, anchor float64
	var fontFamily string

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			attrs := map[string]string{}
			for _, a := range t.Attr {
				attrs[a.Name.Local] = a.Value
			}
			switch t.Name.Local {
			case "svg":
				if vb := strings.Fields(attrs["viewBox"]); len(vb) == 4 {
					rootMinX, _ = strconv.ParseFloat(vb[0], 64)
					rootMinY, _ = strconv.ParseFloat(vb[1], 64)
					out.Width, _ = strconv.ParseFloat(vb[2], 64)
					out.Height, _ = strconv.ParseFloat(vb[3], 64)
				} else {
					out.Width, _ = strconv.ParseFloat(attrs["width"], 64)
					out.Height, _ = strconv.ParseFloat(attrs["height"], 64)
				}
				stack = append(stack, cur)
			case "g":
				stack = append(stack, cur)
				if tr := attrs["transform"]; tr != "" {
					cur = cur.mul(parseTransform(tr))
				}
			case "text":
				inText++
				buf.Reset()
				tx, _ = strconv.ParseFloat(attrs["x"], 64)
				ty, _ = strconv.ParseFloat(attrs["y"], 64)
				fontSize, _ = strconv.ParseFloat(attrs["font-size"], 64)
				if fontSize <= 0 {
					fontSize = 16
				}
				fontFamily = attrs["font-family"]
				switch attrs["text-anchor"] {
				case "middle":
					anchor = -0.5
				case "end":
					anchor = -1
				default:
					anchor = 0
				}
			}
		case xml.CharData:
			if inText > 0 {
				buf.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "text":
				if inText > 0 {
					inText--
					content := strings.TrimSpace(buf.String())
					if content != "" {
						w := text.Measure(content, text.Style{Family: fontFamily, Size: fontSize})
						x0 := tx + anchor*w
						y0 := ty - fontSize*0.95
						x1 := x0 + w
						y1 := ty + fontSize*0.3
						ax, ay := cur.point(x0, y0)
						bx, by := cur.point(x1, y1)
						out.Spans = append(out.Spans, TextSpan{
							X:    math.Min(ax, bx),
							Y:    math.Min(ay, by),
							W:    math.Abs(bx - ax),
							H:    math.Abs(by - ay),
							Text: content,
						})
					}
				}
			case "g", "svg":
				if len(stack) > 0 {
					cur = stack[len(stack)-1]
					stack = stack[:len(stack)-1]
				}
			}
		}
	}
	for i := range out.Spans {
		out.Spans[i].X -= rootMinX
		out.Spans[i].Y -= rootMinY
	}
	return out
}

func parseTransform(s string) affine {
	m := identity()
	for _, part := range transformRe.FindAllStringSubmatch(s, -1) {
		nums := strings.Fields(strings.ReplaceAll(part[2], ",", " "))
		vals := make([]float64, 0, len(nums))
		for _, n := range nums {
			v, _ := strconv.ParseFloat(n, 64)
			vals = append(vals, v)
		}
		var t affine
		switch part[1] {
		case "translate":
			t = identity()
			if len(vals) > 0 {
				t.e = vals[0]
			}
			if len(vals) > 1 {
				t.f = vals[1]
			}
		case "scale":
			t = identity()
			if len(vals) > 0 {
				t.a, t.d = vals[0], vals[0]
			}
			if len(vals) > 1 {
				t.d = vals[1]
			}
		case "matrix":
			if len(vals) >= 6 {
				t = affine{a: vals[0], b: vals[1], c: vals[2], d: vals[3], e: vals[4], f: vals[5]}
			}
		}
		m = m.mul(t)
	}
	return m
}

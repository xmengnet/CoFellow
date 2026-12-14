package pie

import (
	"fmt"
	"math"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Layout constants, straight out of pieRenderer.ts.
const (
	chartMargin    = 40.0
	legendRectSize = 18.0
	legendSpacing  = 4.0
	chartHeight    = 450.0
	chartWidth     = chartHeight

	titleFontSize   = 25.0
	sectionFontSize = 17.0
	legendFontSize  = 17.0
	outerStroke     = 2.0
	sliceStroke     = 2.0
	sliceOpacity    = 0.7
)

// slice is one drawn wedge.
type slice struct {
	label   string
	percent float64 // percentage of the whole pie, unrounded
	a0, a1  float64 // radians, clockwise from twelve o'clock
}

// Render draws the pie chart as SVG. The output only uses elements MyGo's SVG
// renderer understands, so it can go straight into ui.ParseSVG.
func Render(d *Diagram, th render.Theme) (string, error) {
	if d == nil {
		return "", fmt.Errorf("pie: nil diagram")
	}
	if th.Palette == nil {
		th.Palette = render.DefaultTheme(th.Dark).Palette
	}
	if th.FontFamily == "" {
		th.FontFamily = text.DefaultFamily
	}

	textPosition := d.Config.TextPosition
	if textPosition <= 0 || textPosition > 1 {
		textPosition = 0.75 // pie config default
	}
	innerHole := d.Config.DonutHole
	if innerHole < 0 || innerHole > 0.9 {
		innerHole = 0
	}
	legendPosition := d.Config.LegendPosition
	if legendPosition == "" {
		legendPosition = "right"
	}

	radius := math.Min(chartWidth, chartHeight)/2 - chartMargin
	total := d.sum()
	slices := computeSlices(d, total)

	// Colour is assigned over *all* sections in input order, so hiding a
	// slice never shifts the colours of the slices after it (pieRenderer.spec).
	colorOf := func(label string) string {
		i := d.index(label)
		if i < 0 {
			i = 0
		}
		return th.Palette[i%len(th.Palette)]
	}

	labelColor := orDefault(th.NodeText, "#333333")
	titleColor := labelColor
	legendColor := labelColor
	// mermaid's pieStrokeColor/pieOuterStrokeColor are black in every theme.
	const sliceStrokeColor = "#000000"

	// Measure the legend so the viewBox can hold it.
	legendStyle := text.Style{Family: th.FontFamily, Size: legendFontSize}
	legendLabels := make([]string, len(d.Sections))
	longestTextWidth := 0.0
	for i, s := range d.Sections {
		label := s.Label
		if d.ShowData {
			label = fmt.Sprintf("%s [%s]", s.Label, formatNumber(s.Value))
		}
		legendLabels[i] = label
		if w := text.Measure(label, legendStyle); w > longestTextWidth {
			longestTextWidth = w
		}
	}

	legendHeight := legendRectSize + legendSpacing
	totalLegendHeight := float64(len(d.Sections)) * legendHeight

	chartAndLegendWidth := chartWidth + chartMargin
	chartAndLegendHeight := chartHeight
	pieOffsetX, pieOffsetY := 0.0, 0.0
	var legendX, legendY func(i int) float64

	switch legendPosition {
	case "center":
		offset := legendHeight * float64(len(d.Sections)) / 2
		legendX = func(int) float64 { return -longestTextWidth/2 - (legendRectSize + legendSpacing) }
		legendY = func(i int) float64 { return float64(i)*legendHeight - offset }
	case "top":
		chartAndLegendHeight += totalLegendHeight
		pieOffsetY = totalLegendHeight + legendHeight
		legendX = func(int) float64 { return -longestTextWidth/2 - (legendRectSize + legendSpacing) }
		legendY = func(i int) float64 { return float64(i)*legendHeight - radius }
	case "bottom":
		chartAndLegendHeight += totalLegendHeight
		legendX = func(int) float64 { return -longestTextWidth/2 - (legendRectSize + legendSpacing) }
		legendY = func(i int) float64 { return float64(i)*legendHeight + radius + legendHeight }
	case "left":
		chartAndLegendWidth += legendRectSize + legendSpacing + longestTextWidth
		pieOffsetX = longestTextWidth + legendRectSize + legendSpacing
		offset := legendHeight * float64(len(d.Sections)) / 2
		legendX = func(int) float64 { return -radius - (legendRectSize + legendSpacing) }
		legendY = func(i int) float64 { return float64(i)*legendHeight - offset }
	default: // "right"
		chartAndLegendWidth += legendRectSize + legendSpacing + longestTextWidth
		offset := legendHeight * float64(len(d.Sections)) / 2
		legendX = func(int) float64 { return 12 * legendRectSize }
		legendY = func(i int) float64 { return float64(i)*legendHeight - offset }
	}

	// The title is centred over the chart square and can stick out of it, so
	// widen the viewBox the way pieRenderer.ts does.
	titleWidth := text.Measure(d.Title, text.Style{Family: th.FontFamily, Size: titleFontSize})
	titleLeft := chartWidth/2 - titleWidth/2
	titleRight := chartWidth/2 + titleWidth/2
	viewBoxX := math.Min(0, titleLeft)
	viewBoxRight := math.Max(chartAndLegendWidth, titleRight)
	totalWidth := viewBoxRight - viewBoxX

	doc := render.NewDoc()
	doc.MinX = viewBoxX
	doc.MinY = 0
	doc.SetSize(totalWidth, chartAndLegendHeight)

	if th.Background != "" {
		doc.Rect(viewBoxX, 0, totalWidth, chartAndLegendHeight, 0, th.Background, "", 0, "")
	}

	doc.Group(`class="pie"`, func() {
		doc.Translate(chartWidth/2, chartHeight/2, func() {
			// Outer ring: radius + outerStrokeWidth/2, unfilled.
			doc.Circle(0, 0, radius+outerStroke/2, "none", sliceStrokeColor, outerStroke, `class="pieOuterCircle"`)

			doc.Translate(pieOffsetX, pieOffsetY, func() {
				// Paint order: every wedge first, then every percentage label.
				// Painting them wedge by wedge would let the black border of a
				// later slice cut through the label of an earlier one, which is
				// what a thin slice next to a labelled one always does.
				for _, s := range slices {
					doc.Path(arcPath(s.a0, s.a1, innerHole*radius, radius),
						colorOf(s.label), sliceStrokeColor, sliceStroke,
						fmt.Sprintf(`opacity="%s" class="pieCircle"`, render.Number(sliceOpacity)))
				}
				for _, s := range slices {
					// Percentage label at textPosition along the radius. For a
					// narrow wedge the text is wider than the arc at the default
					// radius, so push it outward until the arc fits (capped
					// before the outer ring) instead of letting it straddle the
					// slice border.
					label := fmt.Sprintf("%d%%", int(math.Round(s.percent)))
					lx, ly := labelPoint(s, radius, textPosition, innerHole, label, sectionFontSize, th)
					doc.Text(lx, ly+sectionFontSize*0.35, label,
						render.TextStyle{
							Family: th.FontFamily, Size: sectionFontSize,
							Color: sliceLabelColor(colorOf(s.label), th),
						},
						`class="slice"`)
				}
			})

			// Title: (0, -(height-50)/2) in the translated group.
			if d.Title != "" {
				doc.Text(0, -(chartHeight-50)/2, d.Title,
					render.TextStyle{Family: th.FontFamily, Size: titleFontSize, Color: titleColor},
					`class="pieTitleText"`)
			}

			// Legend last, every swatch before the text it belongs to.
			for i, s := range d.Sections {
				lx, ly := legendX(i), legendY(i)
				fill := colorOf(s.Label)
				doc.Translate(lx, ly, func() {
					doc.Rect(0, 0, legendRectSize, legendRectSize, 0, fill, fill, 1, `class="legend"`)
					doc.Text(legendRectSize+legendSpacing, legendRectSize-legendSpacing, legendLabels[i],
						render.TextStyle{Family: th.FontFamily, Size: legendFontSize, Color: legendColor, Anchor: "start"},
						`class="legendText"`)
				})
			}
		})
	})

	return doc.String(), nil
}

// computeSlices ports createPieArcs + the second filter of pieRenderer.ts:
// sections under 1% of the total are dropped before d3's pie() runs, so the
// remaining wedges still fill the circle.
func computeSlices(d *Diagram, total float64) []slice {
	if total <= 0 {
		return nil
	}
	var kept []Section
	keptSum := 0.0
	for _, s := range d.Sections {
		if s.Value/total*100 >= 1 {
			kept = append(kept, s)
			keptSum += s.Value
		}
	}
	if keptSum <= 0 {
		return nil
	}
	out := make([]slice, 0, len(kept))
	angle := 0.0
	for _, s := range kept {
		span := s.Value / keptSum * 2 * math.Pi
		out = append(out, slice{
			label:   s.Label,
			percent: s.Value / total * 100,
			a0:      angle,
			a1:      angle + span,
		})
		angle += span
	}
	return out
}

// pointAt returns the d3 arc coordinate at angle a (clockwise from twelve
// o'clock) and radius r.
func pointAt(a, r float64) (float64, float64) {
	return r * math.Sin(a), -r * math.Cos(a)
}

// arcPath builds the same path data d3's arc generator produces for a pie
// wedge with an optional donut hole.
func arcPath(a0, a1, inner, outer float64) string {
	if a1-a0 >= 2*math.Pi-1e-9 {
		// Full circle: two half arcs.
		return fmt.Sprintf("M0,%.2fA%.2f,%.2f 0 1 1 0,%.2fA%.2f,%.2f 0 1 1 0,%.2fZ",
			-outer, outer, outer, outer, outer, outer, -outer)
	}
	x0, y0 := pointAt(a0, outer)
	x1, y1 := pointAt(a1, outer)
	large := 0
	if a1-a0 > math.Pi {
		large = 1
	}
	var b strings.Builder
	fmt.Fprintf(&b, "M%.2f,%.2fA%.2f,%.2f 0 %d 1 %.2f,%.2f", x0, y0, outer, outer, large, x1, y1)
	if inner > 0 {
		ix1, iy1 := pointAt(a1, inner)
		ix0, iy0 := pointAt(a0, inner)
		fmt.Fprintf(&b, "L%.2f,%.2fA%.2f,%.2f 0 %d 0 %.2f,%.2fZ", ix1, iy1, inner, inner, large, ix0, iy0)
	} else {
		b.WriteString("L0,0Z")
	}
	return b.String()
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// sliceLabelColor picks the percentage label colour for a wedge fill: dark text
// on light wedges, light text on dark ones. The wedges are painted with
// sliceOpacity, so an unreadable pairing (white on Mermaid's yellow, near-white
// on the dark theme's orange) is what a theme-blind colour produces; deriving
// the label colour from the fill keeps both themes legible.
func sliceLabelColor(fill string, th render.Theme) string {
	r, g, b, ok := parseHexColor(fill)
	if !ok {
		return orDefault(th.NodeText, "#333333")
	}
	// sRGB relative luminance, Rec. 709 weights.
	lum := (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)) / 255
	if lum > 0.55 {
		return "#1f2328"
	}
	return "#ffffff"
}

// parseHexColor reads "#rgb" and "#rrggbb"; named colours and rgb() fall back to
// the theme text colour.
func parseHexColor(s string) (r, g, b int, ok bool) {
	if len(s) < 4 || s[0] != '#' {
		return 0, 0, 0, false
	}
	hex := s[1:]
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	if len(hex) != 6 {
		return 0, 0, 0, false
	}
	v := 0
	for i := 0; i < 6; i++ {
		c := hex[i]
		var d int
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'f':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = int(c-'A') + 10
		default:
			return 0, 0, 0, false
		}
		v = v*16 + d
	}
	return (v >> 16) & 0xff, (v >> 8) & 0xff, v & 0xff, true
}

// labelPoint chooses the radius for a percentage label: the configured
// textPosition, moved outward when a narrow wedge's arc would be narrower than
// the label. The last 8% of the radius is left free for the outer stroke.
func labelPoint(s slice, radius, textPosition, innerHole float64, label string, fontSize float64, th render.Theme) (float64, float64) {
	angle := s.a1 - s.a0
	r := radius * textPosition
	if angle > 0.001 {
		tw := text.Measure(label, text.Style{Family: th.FontFamily, Size: fontSize})
		need := (tw + 6) / angle
		if need > r {
			r = math.Min(need, radius*0.92)
		}
	}
	if innerHole > 0 {
		minR := radius*innerHole + fontSize
		if r < minR {
			r = math.Min(minR, radius*0.92)
		}
	}
	return pointAt((s.a0+s.a1)/2, r)
}

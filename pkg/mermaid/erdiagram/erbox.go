package erdiagram

import (
	"math"
	"strconv"
	"strings"

	"liyp.cc/cofellow/pkg/mermaid/render"
	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Layout constants from Mermaid's ErDiagramConfig
// (packages/mermaid/src/schemas/config.schema.yaml).
const (
	cfgDiagramPadding = 20.0
	cfgEntityPadding  = 15.0
	cfgMinEntityWidth = 100.0
	cfgNodeSpacing    = 140.0
	cfgRankSpacing    = 80.0
	cfgTitleTopMargin = 25.0
	cfgViewportPad    = 8.0

	// erBox.ts multiplies both paddings by 1.25 when htmlLabels is false,
	// because the classic look draws SVG text instead of HTML.
	noHTMLLabelScale = 1.25
)

// box is one measured entity table.
type box struct {
	entity *Entity

	width  float64
	height float64

	nameWidth  float64
	nameHeight float64

	rowHeights []float64

	colType    float64
	colName    float64
	colKeys    float64
	colComment float64
	hasKeys    bool
	hasComment bool

	pad     float64
	textPad float64
}

// measureBox computes an entity's size the way erBox.ts does: four columns of
// text (type, name, keys, comment) plus the header band, each padded by
// diagramPadding, with the leftover width of the header distributed over the
// present columns.
func measureBox(e *Entity, th render.Theme) *box {
	st := text.Style{Family: th.FontFamily, Size: th.FontSize}
	b := &box{
		entity:     e,
		nameWidth:  text.Measure(e.Label(), st),
		nameHeight: text.LineHeight(st),
	}
	if len(e.Attributes) == 0 {
		// erBox.ts returns early for entities without attributes and draws a
		// plain rect with labelPaddingX = diagramPadding and
		// labelPaddingY = diagramPadding * 1.5, clamped to minEntityWidth.
		b.pad = cfgDiagramPadding
		b.width = math.Max(b.nameWidth+2*cfgDiagramPadding, cfgMinEntityWidth)
		b.height = b.nameHeight + 2*(cfgDiagramPadding*1.5)
		return b
	}

	b.pad = cfgDiagramPadding * noHTMLLabelScale
	b.textPad = cfgEntityPadding * noHTMLLabelScale
	b.nameHeight += b.textPad

	lineH := text.LineHeight(st)
	heightOf := func(width float64) float64 {
		if width <= 0 {
			return 0
		}
		return lineH
	}

	b.rowHeights = make([]float64, len(e.Attributes))
	shapeWidth := b.nameWidth
	for i, a := range e.Attributes {
		tw := text.Measure(a.Type, st)
		nw := text.Measure(a.Name, st)
		kw := text.Measure(strings.Join(a.Keys, ","), st)
		cw := text.Measure(a.Comment, st)

		b.colType = math.Max(b.colType, tw+b.pad)
		b.colName = math.Max(b.colName, nw+b.pad)
		b.colKeys = math.Max(b.colKeys, kw+b.pad)
		b.colComment = math.Max(b.colComment, cw+b.pad)
		shapeWidth = math.Max(shapeWidth, math.Max(math.Max(tw, nw), math.Max(kw, cw)))

		rowH := math.Max(math.Max(heightOf(tw), heightOf(nw)), math.Max(heightOf(kw), heightOf(cw)))
		b.rowHeights[i] = rowH + b.textPad
	}

	// erBox.ts: an empty keys/comment column is dropped, and its width no
	// longer counts towards the header distribution.
	b.hasKeys = b.colKeys > b.pad
	b.hasComment = b.colComment > b.pad
	if !b.hasKeys {
		b.colKeys = 0
	}
	if !b.hasComment {
		b.colComment = 0
	}

	sections := 4.0
	if !b.hasKeys {
		sections--
	}
	if !b.hasComment {
		sections--
	}

	sum := b.colType + b.colName + b.colKeys + b.colComment
	if diff := b.nameWidth + 2*b.pad - sum; diff > 0 {
		share := diff / sections
		b.colType += share
		b.colName += share
		if b.hasKeys {
			b.colKeys += share
		}
		if b.hasComment {
			b.colComment += share
		}
		sum = b.colType + b.colName + b.colKeys + b.colComment
	}

	b.width = math.Max(shapeWidth+2*b.pad, sum)
	rowsTotal := 0.0
	for _, h := range b.rowHeights {
		rowsTotal += h
	}
	b.height = rowsTotal + b.nameHeight
	return b
}

// fillColors returns the style values an entity's box is painted with,
// honouring `style`/`classDef` declarations.
func (b *box) fillColors(th render.Theme) (fill, stroke, textColor string, strokeWidth float64, dash string) {
	fill = orDefault(th.NodeFill, "#eeeeee")
	stroke = orDefault(th.NodeStroke, "#999999")
	textColor = orDefault(th.NodeText, "#333333")
	strokeWidth = 1
	styles := b.entity.Styles
	if v := styles["fill"]; v != "" {
		fill = v
	}
	if v := styles["stroke"]; v != "" {
		stroke = v
	}
	if v := styles["color"]; v != "" {
		textColor = v
	}
	if v := styles["stroke-width"]; v != "" {
		strokeWidth = parsePx(v, strokeWidth)
	}
	dash = styles["stroke-dasharray"]
	return fill, stroke, textColor, strokeWidth, dash
}

// draw paints the entity table with its centre at (cx, cy).
func (b *box) draw(doc *render.Doc, cx, cy float64, th render.Theme) {
	fill, stroke, textColor, strokeWidth, dash := b.fillColors(th)
	extra := ""
	if dash != "" {
		extra = `stroke-dasharray="` + dash + `"`
	}
	rowOdd, rowEven := rowColors(th)

	doc.Translate(cx, cy, func() {
		left := -b.width / 2
		top := -b.height / 2
		right := left + b.width
		bottom := top + b.height

		doc.Rect(left, top, b.width, b.height, 0, fill, stroke, strokeWidth, extra)

		if len(b.entity.Attributes) == 0 {
			// Plain entity: one vertically and horizontally centered label.
			doc.Text(0, th.FontSize*0.36, b.entity.Label(), render.TextStyle{
				Family: th.FontFamily, Size: th.FontSize, Color: textColor, Anchor: "middle",
			}, "")
			return
		}

		// Row backgrounds, alternating from the first row on, exactly like
		// erBox.ts (`contentRowIndex = i + 1`).
		headerBottom := top + b.nameHeight
		y := headerBottom
		for i, rowH := range b.rowHeights {
			rowFill := rowOdd
			if (i+1)%2 == 0 {
				rowFill = rowEven
			}
			doc.Rect(left, y, b.width, rowH, 0, rowFill, stroke, 1, "")
			y += rowH
		}

		// Header band background is the entity fill, so redraw its bottom
		// border and the column dividers on top of the row rects.
		line := func(x1, y1, x2, y2 float64) {
			doc.Path("M"+render.Number(x1)+","+render.Number(y1)+
				"L"+render.Number(x2)+","+render.Number(y2),
				"none", stroke, 1, "")
		}
		line(left, headerBottom, right, headerBottom)

		// erBox.ts draws the type|name divider first, then the keys divider
		// only when a keys column exists, then the comment divider.
		colEdges := []float64{left + b.colType}
		if b.hasKeys {
			colEdges = append(colEdges, left+b.colType+b.colName)
		}
		if b.hasComment {
			colEdges = append(colEdges, left+b.colType+b.colName+b.colKeys)
		}
		for _, x := range colEdges {
			line(x, headerBottom, x, bottom)
		}

		// Header label, centered.
		baseline := top + b.nameHeight/2 + th.FontSize*0.36
		doc.Text(0, baseline, b.entity.Label(), render.TextStyle{
			Family: th.FontFamily, Size: th.FontSize, Color: textColor, Anchor: "middle",
		}, "")

		// Attribute text, one row at a time.
		baseX := left + b.pad/2
		xType := baseX
		xName := baseX + b.colType
		xKeys := xName + b.colName
		xComment := xKeys + b.colKeys
		style := render.TextStyle{
			Family: th.FontFamily, Size: th.FontSize, Color: textColor, Anchor: "start",
		}
		y = headerBottom
		for i, a := range b.entity.Attributes {
			rowH := b.rowHeights[i]
			rowBaseline := y + rowH/2 + th.FontSize*0.36
			doc.Text(xType, rowBaseline, a.Type, style, "")
			doc.Text(xName, rowBaseline, a.Name, style, "")
			if len(a.Keys) > 0 {
				doc.Text(xKeys, rowBaseline, strings.Join(a.Keys, ","), style, "")
			}
			if a.Comment != "" {
				doc.Text(xComment, rowBaseline, a.Comment, style, "")
			}
			y += rowH
		}
	})
}

// rowColors returns Mermaid's rowOdd/rowEven fills, derived from the node fill
// so that every theme stays readable.
func rowColors(th render.Theme) (odd, even string) {
	base := orDefault(th.NodeFill, "#eeeeee")
	if th.Dark {
		return mixHex(base, "#ffffff", 0.05), mixHex(base, "#000000", 0.25)
	}
	return mixHex(base, "#ffffff", 0.55), mixHex(base, "#ffffff", 0.38)
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// parsePx reads a CSS length such as "4px" or "2".
func parsePx(v string, fallback float64) float64 {
	v = strings.TrimSpace(v)
	v = strings.TrimSpace(strings.TrimSuffix(v, "px"))
	if v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return fallback
	}
	return f
}

// mixHex blends two "#rrggbb" colors; a value of t=0 keeps a and t=1 keeps b.
// Colors that are not plain hex are returned unchanged, so named colors and
// rgba() survive a round trip.
func mixHex(a, b string, t float64) string {
	ar, ag, ab, ok := parseHex(a)
	if !ok {
		return a
	}
	br, bg, bb, ok := parseHex(b)
	if !ok {
		return a
	}
	mix := func(x, y int) int {
		v := float64(x) + (float64(y)-float64(x))*t
		if v < 0 {
			v = 0
		}
		if v > 255 {
			v = 255
		}
		return int(math.Round(v))
	}
	return "#" + hex2(mix(ar, br)) + hex2(mix(ag, bg)) + hex2(mix(ab, bb))
}

func parseHex(s string) (r, g, b int, ok bool) {
	if len(s) != 7 || s[0] != '#' {
		return 0, 0, 0, false
	}
	v := 0
	for i := 1; i < 7; i++ {
		c := s[i]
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

func hex2(v int) string {
	const digits = "0123456789abcdef"
	if v < 0 {
		v = 0
	}
	if v > 255 {
		v = 255
	}
	return string([]byte{digits[(v>>4)&0xf], digits[v&0xf]})
}

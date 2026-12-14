// Package render draws laid-out diagrams to SVG. It only uses elements MyGo's
// SVG renderer understands: paths, rects, circles, ellipses, polygons, text,
// groups, transforms and basic attributes. No filters, foreignObject or
// embedded images, so the same SVG paints identically on every platform.
package render

import (
	"fmt"
	"html"
	"math"
	"strings"
	"unicode"

	"liyp.cc/cofellow/pkg/mermaid/text"
)

// Theme is the palette and typography a diagram is drawn with.
type Theme struct {
	Dark bool

	FontFamily string
	FontSize   float64

	NodeFill      string
	NodeStroke    string
	NodeText      string
	LineStroke    string
	LineText      string
	LineLabelBg   string
	ClusterFill   string
	ClusterStroke string
	ClusterText   string

	// Accent and palette are for charts (pie/gantt/sequence notes).
	Accent  string
	Palette []string

	// Background is the page colour; empty means transparent.
	Background string
}

// DefaultTheme returns a Mermaid-neutral palette, light or dark.
func DefaultTheme(dark bool) Theme {
	if dark {
		return Theme{
			Dark:          true,
			FontFamily:    text.DefaultFamily,
			FontSize:      13,
			NodeFill:      "#1f242c",
			NodeStroke:    "#4b5563",
			NodeText:      "#e6edf3",
			LineStroke:    "#9ba3af",
			LineText:      "#cbd5e1",
			LineLabelBg:   "#161b22",
			ClusterFill:   "#11161d",
			ClusterStroke: "#30363d",
			ClusterText:   "#8b949e",
			Accent:        "#58a6ff",
			Palette:       []string{"#4e79a7", "#f28e2b", "#e15759", "#76b7b2", "#59a14f", "#edc948", "#b07aa1", "#ff9da7", "#9c755f", "#bab0ac"},
		}
	}
	return Theme{
		Dark:          false,
		FontFamily:    text.DefaultFamily,
		FontSize:      13,
		NodeFill:      "#eeeeee",
		NodeStroke:    "#999999",
		NodeText:      "#333333",
		LineStroke:    "#666666",
		LineText:      "#333333",
		LineLabelBg:   "#ffffff",
		ClusterFill:   "#f8f8f8",
		ClusterStroke: "#d0d0d0",
		ClusterText:   "#666666",
		Accent:        "#0969da",
		Palette:       []string{"#4e79a7", "#f28e2b", "#e15759", "#76b7b2", "#59a14f", "#edc948", "#b07aa1", "#ff9da7", "#9c755f", "#bab0ac"},
	}
}

// TextStyle is the subset of text properties a label uses.
type TextStyle struct {
	Family string
	Size   float64
	Bold   bool
	Italic bool
	Color  string
	Anchor string // "start", "middle", "end"
}

// Doc accumulates SVG markup. The zero value is ready to use.
type Doc struct {
	Width  float64
	Height float64
	MinX   float64
	MinY   float64

	defs strings.Builder
	body strings.Builder
}

// NewDoc returns a document with a transparent background.
func NewDoc() *Doc { return &Doc{} }

// SetSize sets the viewport, in diagram units.
func (d *Doc) SetSize(w, h float64) {
	d.Width, d.Height = finite(w), finite(h)
}

// Def appends markup to <defs>.
func (d *Doc) Def(s string) {
	d.defs.WriteString(s)
	d.defs.WriteByte('\n')
}

// Raw appends already-escaped markup to the body.
func (d *Doc) Raw(s string) {
	d.body.WriteString(s)
	d.body.WriteByte('\n')
}

// Group opens a <g> with attrs, runs fn, and closes it.
func (d *Doc) Group(attrs string, fn func()) {
	if attrs != "" {
		d.body.WriteString("<g " + attrs + ">")
	} else {
		d.body.WriteString("<g>")
	}
	fn()
	d.body.WriteString("</g>\n")
}

// Translate opens a group translated to (x,y).
func (d *Doc) Translate(x, y float64, fn func()) {
	d.Group(fmt.Sprintf(`transform="translate(%.2f %.2f)"`, finite(x), finite(y)), fn)
}

// Transform opens a group with a raw transform.
func (d *Doc) Transform(t string, fn func()) {
	d.Group(`transform="`+t+`"`, fn)
}

// Rect draws a rectangle.
func (d *Doc) Rect(x, y, w, h, rx float64, fill, stroke string, strokeWidth float64, extra string) {
	x, y, w, h, rx = finite(x), finite(y), finite(w), finite(h), finite(rx)
	d.body.WriteString(fmt.Sprintf(
		`<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f"%s fill="%s"%s%s/>`+"\n",
		x, y, w, h, rxAttr(rx), color(fill), strokeAttrs(stroke, strokeWidth), attr(safeExtra(extra))))
}

// Circle draws a circle.
func (d *Doc) Circle(cx, cy, r float64, fill, stroke string, strokeWidth float64, extra string) {
	cx, cy, r = finite(cx), finite(cy), finite(r)
	d.body.WriteString(fmt.Sprintf(
		`<circle cx="%.2f" cy="%.2f" r="%.2f" fill="%s"%s%s/>`+"\n",
		cx, cy, r, color(fill), strokeAttrs(stroke, strokeWidth), attr(safeExtra(extra))))
}

// Ellipse draws an ellipse.
func (d *Doc) Ellipse(cx, cy, rx, ry float64, fill, stroke string, strokeWidth float64, extra string) {
	cx, cy, rx, ry = finite(cx), finite(cy), finite(rx), finite(ry)
	d.body.WriteString(fmt.Sprintf(
		`<ellipse cx="%.2f" cy="%.2f" rx="%.2f" ry="%.2f" fill="%s"%s%s/>`+"\n",
		cx, cy, rx, ry, color(fill), strokeAttrs(stroke, strokeWidth), attr(safeExtra(extra))))
}

// Path draws a path.
func (d *Doc) Path(data, fill, stroke string, strokeWidth float64, extra string) {
	if data == "" {
		return
	}
	d.body.WriteString(fmt.Sprintf(
		`<path d="%s" fill="%s"%s%s%s/>`+"\n",
		data, color(fill), strokeAttrs(stroke, strokeWidth), dashAttr(extra), attr(safeExtra(stripDash(extra)))))
}

// Polygon draws a closed polygon.
func (d *Doc) Polygon(points []Point, fill, stroke string, strokeWidth float64, extra string) {
	var b strings.Builder
	for i, p := range points {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%.2f,%.2f", finite(p.X), finite(p.Y))
	}
	d.body.WriteString(fmt.Sprintf(
		`<polygon points="%s" fill="%s"%s%s/>`+"\n",
		b.String(), color(fill), strokeAttrs(stroke, strokeWidth), attr(safeExtra(extra))))
}

// Polyline draws an open polyline.
func (d *Doc) Polyline(points []Point, stroke string, strokeWidth float64, extra string) {
	var b strings.Builder
	for i, p := range points {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%.2f,%.2f", finite(p.X), finite(p.Y))
	}
	d.body.WriteString(fmt.Sprintf(
		`<polyline points="%s" fill="none"%s%s/>`+"\n",
		b.String(), strokeAttrs(stroke, strokeWidth), attr(safeExtra(extra))))
}

// Point is a shorthand for diagram.Point.
type Point struct{ X, Y float64 }

// Text draws one line of text at its baseline start.
func (d *Doc) Text(x, y float64, s string, st TextStyle, extra string) {
	if s == "" {
		return
	}
	x, y = finite(x), finite(y)
	family := st.Family
	if family == "" {
		family = text.DefaultFamily
	}
	size := finite(st.Size)
	if size <= 0 {
		size = 16
	}
	anchor := st.Anchor
	if anchor == "" {
		anchor = "middle"
	}
	var style strings.Builder
	fmt.Fprintf(&style, `font-family="%s" font-size="%.2f"`, html.EscapeString(family), size)
	if st.Bold {
		style.WriteString(` font-weight="600"`)
	}
	if st.Italic {
		style.WriteString(` font-style="italic"`)
	}
	d.body.WriteString(fmt.Sprintf(
		`<text x="%.2f" y="%.2f" fill="%s" text-anchor="%s" %s%s>%s</text>`+"\n",
		x, y, color(st.Color), anchor, style.String(), attr(safeExtra(extra)), html.EscapeString(s)))
}

// TextLines draws centered lines around (x, y), where y is the centre of the
// whole block.
func (d *Doc) TextLines(x, y float64, lines []string, st TextStyle, extra string) {
	if len(lines) == 0 {
		return
	}
	x, y = finite(x), finite(y)
	size := st.Size
	if size <= 0 {
		size = 16
	}
	lh := size * text.LineHeightFactor
	start := y - float64(len(lines)-1)*lh/2
	base := start + size*0.36
	for i, line := range lines {
		d.Text(x, base+float64(i)*lh, line, st, extra)
	}
}

// String returns the finished SVG document.
func (d *Doc) String() string {
	w, h := finite(d.Width), finite(d.Height)
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}
	minX, minY := d.MinX, d.MinY
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="%.2f %.2f %.2f %.2f" width="%.2f" height="%.2f" style="max-width:100%%;font-family:%s;">`+"\n",
		minX, minY, w, h, w, h, html.EscapeString(text.DefaultFamily))
	if d.defs.Len() > 0 {
		b.WriteString("<defs>\n")
		b.WriteString(d.defs.String())
		b.WriteString("</defs>\n")
	}
	b.WriteString(d.body.String())
	b.WriteString("</svg>\n")
	return b.String()
}

func rxAttr(rx float64) string {
	if rx <= 0 {
		return ""
	}
	return fmt.Sprintf(` rx="%.2f"`, rx)
}

func colorAttr(name, c string) string {
	if c == "" || c == "none" {
		return ` ` + name + `="none"`
	}
	return ` ` + name + `="` + color(c) + `"`
}

func strokeAttrs(stroke string, width float64) string {
	if stroke == "" || stroke == "none" {
		return ""
	}
	width = finite(width)
	if width <= 0 {
		width = 1
	}
	return fmt.Sprintf(` stroke="%s" stroke-width="%.2f"`, color(stroke), width)
}

func dashAttr(extra string) string {
	if extra == "" {
		return ""
	}
	for _, part := range strings.Fields(extra) {
		if strings.HasPrefix(part, "stroke-dasharray=") {
			value := strings.TrimPrefix(part, "stroke-dasharray=")
			value = strings.Trim(value, `"'`)
			return ` stroke-dasharray="` + safeAttrValue(value) + `"`
		}
	}
	return ""
}

func stripDash(extra string) string {
	if extra == "" {
		return ""
	}
	var keep []string
	for _, part := range strings.Fields(extra) {
		if !strings.HasPrefix(part, "stroke-dasharray=") {
			keep = append(keep, part)
		}
	}
	return strings.Join(keep, " ")
}

func attr(extra string) string {
	if extra == "" {
		return ""
	}
	return " " + extra
}

func color(c string) string {
	if c == "" || c == "none" || c == "transparent" {
		return "none"
	}
	// Only allow colour syntax. This is the security boundary for style values
	// that come from diagram source: a quote or angle bracket here would let a
	// crafted style inject extra SVG tags.
	for _, r := range c {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		switch r {
		case '#', ',', '.', '%', '(', ')', '-', '/', ' ':
			continue
		}
		return "none"
	}
	return c
}

// safeExtra rewrites attribute fragments (dash arrays, class names) with
// validated names and double-quoted values, so a crafted style value cannot
// break out of the element it is written into.
func safeExtra(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		start := i
		for i < len(s) && (isAttrChar(s[i]) || s[i] == '-' || s[i] == '_') {
			i++
		}
		if start == i {
			i++
			continue
		}
		name := s[start:i]
		if !allowedAttrName(name) {
			// Skip this attribute and its value.
			if i < len(s) && s[i] == '=' {
				i++
				quote := byte(0)
				if i < len(s) && (s[i] == '"' || s[i] == '\'') {
					quote = s[i]
					i++
				}
				for i < len(s) && (quote == 0 && s[i] != ' ' || quote != 0 && s[i] != quote) {
					i++
				}
				if quote != 0 && i < len(s) {
					i++
				}
			}
			continue
		}
		if i >= len(s) || s[i] != '=' {
			continue
		}
		i++
		quote := byte(0)
		if i < len(s) && (s[i] == '"' || s[i] == '\'') {
			quote = s[i]
			i++
		}
		start = i
		for i < len(s) {
			if quote != 0 {
				if s[i] == quote {
					break
				}
			} else if s[i] == ' ' {
				break
			}
			i++
		}
		value := safeAttrValue(s[start:i])
		if quote != 0 && i < len(s) {
			i++
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(name)
		b.WriteString(`="`)
		b.WriteString(value)
		b.WriteByte('"')
	}
	return b.String()
}

// allowedAttrName is the whitelist of presentation attributes a renderer may
// pass through as an extra fragment. Event handlers and href-style attributes
// never belong in generated diagram SVG.
func allowedAttrName(name string) bool {
	switch name {
	case "stroke-dasharray", "class", "opacity", "fill-opacity", "stroke-opacity",
		"stroke-linecap", "stroke-linejoin", "stroke-dashoffset",
		"fill-rule", "clip-rule", "paint-order":
		return true
	}
	return strings.HasPrefix(name, "data-") || strings.HasPrefix(name, "aria-")
}

func isAttrChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == ':' || c == '.' || c == '%' || c == '#' || c == ',' || c == '(' || c == ')' || c == '/'
}

func safeAttrValue(v string) string {
	var b strings.Builder
	for _, r := range v {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		switch r {
		case ' ', ',', '.', '%', '(', ')', '-', '/', '#':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Number formats f for SVG output.
func Number(f float64) string {
	return fmt.Sprintf("%.2f", finite(f))
}

// finite keeps NaN/Inf out of SVG coordinates; a single bad division would
// otherwise make the whole document unparseable on every platform.
func finite(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

// EmptySVG is the placeholder every renderer returns for a diagram with no
// drawable content.
func EmptySVG() string {
	d := NewDoc()
	d.SetSize(100, 40)
	return d.String()
}

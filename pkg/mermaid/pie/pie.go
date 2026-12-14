// Package pie parses and draws Mermaid pie charts.
//
// The parser mirrors mermaid@12.4.1's `pie.langium` grammar
// (packages/parser/src/language/pie/pie.langium) and `pieDb.ts`:
//
//	pie [showData] [title <text>]
//	  "label" : value
//
// `title`, `accTitle:`, `accDescr:` and `accDescr { ... }` are honoured, `%%`
// starts a comment and slice values must be >= 0 (mermaid rejects negative
// values, and so do we, with the line number attached).
//
// The renderer ports `pieRenderer.ts`: a 450 unit square chart, a 40 unit
// margin, slices clockwise from twelve o'clock in input order (d3's
// `pie().sort(null)`), slices below 1% dropped exactly like mermaid, the
// 12 entry theme palette consumed by *all* sections so a dropped slice does
// not shift the colours of the ones after it, percentage labels at
// `textPosition` (0.75) along the radius, and a legend on the right (or
// top/bottom/left/center).
//
// The pie config mermaid exposes through `pie:` — textPosition, donutHole and
// legendPosition — lives on Diagram.Config; everything else (highlightSlice,
// useMaxWidth) is deliberately not modelled. Slices are drawn at 70% opacity
// with a black 2px stroke on a 450px square, exactly like the theme does.
package pie

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Section is one labelled value of a pie chart.
type Section struct {
	Label string
	Value float64
}

// Config carries the subset of mermaid's PieDiagramConfig this package
// implements. The zero value means "use mermaid's defaults".
type Config struct {
	// TextPosition is the axial position of the slice label, from 0 at the
	// centre to 1 at the rim. Mermaid's default is 0.75; 0 means 0.75.
	TextPosition float64
	// DonutHole is the inner radius ratio (0..0.9). 0 draws a full pie.
	DonutHole float64
	// LegendPosition is one of "right", "left", "top", "bottom", "center".
	// Empty means "right", like mermaid.
	LegendPosition string
}

// Diagram is a parsed pie chart.
type Diagram struct {
	Title    string
	ShowData bool
	AccTitle string
	AccDescr string

	Sections []Section

	// Config mirrors mermaid's pie diagram configuration.
	Config Config
}

// index returns the position of label in Sections, or -1.
func (d *Diagram) index(label string) int {
	for i, s := range d.Sections {
		if s.Label == label {
			return i
		}
	}
	return -1
}

// sum returns the total of every slice value.
func (d *Diagram) sum() float64 {
	total := 0.0
	for _, s := range d.Sections {
		total += s.Value
	}
	return total
}

// Parse reads a Mermaid pie chart. Errors carry the 1-based source line.
func Parse(src string) (*Diagram, error) {
	d := &Diagram{}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")

	// Skip YAML front-matter and leading blank lines before the `pie` keyword.
	i := 0
	i = skipFrontMatter(lines, i)
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i >= len(lines) {
		return nil, fmt.Errorf("pie: line 1: expected %q keyword", "pie")
	}
	head := strings.TrimSpace(lines[i])
	kw, rest, ok := cutWord(head)
	if !ok || !strings.EqualFold(kw, "pie") {
		return nil, fmt.Errorf("pie: line %d: expected %q keyword, got %q", i+1, "pie", head)
	}
	if rest != "" {
		if err := d.parseHeader(rest, i+1); err != nil {
			return nil, err
		}
	}

	for i++; i < len(lines); i++ {
		line := strings.TrimSpace(stripComment(lines[i]))
		if line == "" {
			continue
		}
		if isAccDescrBlock(line) {
			body, next, err := accDescrBlock(lines, i)
			if err != nil {
				return nil, fmt.Errorf("pie: line %d: %w", i+1, err)
			}
			d.AccDescr = body
			i = next
			continue
		}
		if err := d.parseLine(line, i+1); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// isAccDescrBlock reports whether line opens a multi-line `accDescr { ... }`.
func isAccDescrBlock(line string) bool {
	lower := strings.ToLower(strings.TrimSpace(line))
	return strings.HasPrefix(lower, "accdescr") && strings.Contains(lower, "{")
}

// accDescrBlock reads an `accDescr { ... }` block starting at index start and
// returns its text plus the index of the closing line.
func accDescrBlock(lines []string, start int) (string, int, error) {
	line := lines[start]
	body := line[strings.Index(line, "{")+1:]
	var parts []string
	if idx := strings.Index(body, "}"); idx >= 0 {
		parts = append(parts, body[:idx])
		return strings.TrimSpace(strings.Join(parts, "\n")), start, nil
	}
	if s := strings.TrimSpace(body); s != "" {
		parts = append(parts, s)
	}
	for i := start + 1; i < len(lines); i++ {
		if idx := strings.Index(lines[i], "}"); idx >= 0 {
			if s := strings.TrimSpace(lines[i][:idx]); s != "" {
				parts = append(parts, s)
			}
			return strings.TrimSpace(strings.Join(parts, "\n")), i, nil
		}
		if s := strings.TrimSpace(lines[i]); s != "" {
			parts = append(parts, s)
		}
	}
	return "", len(lines) - 1, fmt.Errorf("unterminated accDescr block")
}

// parseHeader handles whatever may follow `pie` on the first line:
// `showData`, `title ...`, `accTitle: ...` or a section.
func (d *Diagram) parseHeader(rest string, line int) error {
	rest = strings.TrimSpace(rest)
	for rest != "" {
		kw, tail, ok := cutWord(rest)
		switch {
		case ok && strings.EqualFold(kw, "showData"):
			d.ShowData = true
			rest = strings.TrimSpace(tail)
		case ok && strings.EqualFold(kw, "title"):
			d.Title = strings.TrimSpace(tail)
			return nil
		case ok && strings.EqualFold(kw, "accTitle:"):
			d.AccTitle = strings.TrimSpace(tail)
			return nil
		case ok && strings.EqualFold(kw, "accDescr:"):
			d.AccDescr = strings.TrimSpace(tail)
			return nil
		default:
			return d.addSection(rest, line)
		}
	}
	return nil
}

// parseLine handles one non-empty content line after the `pie` keyword.
func (d *Diagram) parseLine(line string, n int) error {
	kw, rest, _ := cutWord(line)
	switch {
	case strings.EqualFold(kw, "title"):
		d.Title = strings.TrimSpace(rest)
		return nil
	case strings.HasPrefix(strings.ToLower(line), "acctitle:"):
		d.AccTitle = strings.TrimSpace(line[len("accTitle:"):])
		return nil
	case strings.HasPrefix(strings.ToLower(line), "accdescr:"):
		d.AccDescr = strings.TrimSpace(line[len("accDescr:"):])
		return nil
	case strings.HasPrefix(strings.ToLower(line), "accdescr{"):
		// One-line block form: accDescr { text }
		body := strings.TrimSpace(line[len("accDescr{"):])
		body = strings.TrimSuffix(strings.TrimSpace(body), "}")
		d.AccDescr = strings.TrimSpace(body)
		return nil
	}
	return d.addSection(line, n)
}

// addSection parses `"label" : value`.
func (d *Diagram) addSection(line string, n int) error {
	label, rest, err := parseLabel(line)
	if err != nil {
		return fmt.Errorf("pie: line %d: %w", n, err)
	}
	rest, ok := cutColon(rest)
	if !ok {
		return fmt.Errorf("pie: line %d: expected ':' after label %q", n, label)
	}
	valueText := strings.TrimSpace(rest)
	if valueText == "" {
		return fmt.Errorf("pie: line %d: missing value for %q", n, label)
	}
	value, err := strconv.ParseFloat(valueText, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("pie: line %d: %q is not a number", n, valueText)
	}
	if value < 0 {
		// Same wording as pieDb.ts addSection.
		return fmt.Errorf("pie: line %d: %q has invalid value: %s. Negative values are not allowed in pie charts. All slice values must be >= 0.",
			n, label, formatNumber(value))
	}
	if d.index(label) >= 0 {
		// mermaid's `sections` is a Map: the first value wins.
		return nil
	}
	d.Sections = append(d.Sections, Section{Label: label, Value: value})
	return nil
}

// parseLabel reads a quoted (`"x"` or `'x'`) or bare label and returns it
// together with the remainder of the line.
func parseLabel(s string) (label, rest string, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", fmt.Errorf("empty line, expected a section")
	}
	if q := s[0]; q == '"' || q == '\'' {
		var b strings.Builder
		escaped := false
		for i := 1; i < len(s); i++ {
			c := s[i]
			switch {
			case escaped:
				b.WriteByte(c)
				escaped = false
			case c == '\\':
				escaped = true
			case c == q:
				return b.String(), s[i+1:], nil
			default:
				b.WriteByte(c)
			}
		}
		return "", "", fmt.Errorf("unterminated quoted label")
	}
	// Bare label (mermaid only accepts quoted labels, but being lenient here
	// cannot change the meaning of a valid diagram).
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		return strings.TrimSpace(s[:idx]), s[idx:], nil
	}
	return "", "", fmt.Errorf("expected a quoted label followed by ':', got %q", s)
}

// cutWord splits off the leading word (letters, digits, ':') from s.
func cutWord(s string) (word, rest string, ok bool) {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' {
			return s[:i], s[i:], true
		}
		if c == ':' && i > 0 {
			return s[:i+1], s[i+1:], true
		}
	}
	if s == "" {
		return "", "", false
	}
	return s, "", true
}

// cutColon consumes an optional leading ':'.
func cutColon(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s[0] != ':' {
		return s, false
	}
	return s[1:], true
}

// stripComment removes a `%%` comment (mermaid's SINGLE_LINE_COMMENT).
func stripComment(line string) string {
	t := strings.TrimSpace(line)
	if strings.HasPrefix(t, "%%") && !strings.HasPrefix(t, "%%{") {
		return ""
	}
	if idx := strings.Index(line, "%%"); idx >= 0 {
		// Inside a quoted label "%%" is plain text; only strip when the quote
		// count before it is even.
		if strings.Count(line[:idx], `"`)%2 == 0 && strings.Count(line[:idx], "'")%2 == 0 {
			return line[:idx]
		}
	}
	return line
}

func skipFrontMatter(lines []string, i int) int {
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i < len(lines) && strings.TrimSpace(lines[i]) == "---" {
		for i++; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				return i + 1
			}
		}
	}
	return i
}

// formatNumber prints a float the way JavaScript's Number#toString does for
// the magnitudes pie charts use.
func formatNumber(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

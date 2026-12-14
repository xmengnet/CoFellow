package mermaid

import (
	"encoding/xml"
	"strings"
)

// PlainText extracts the visible text of a rendered diagram, in paint order.
// The desktop and web clients draw the SVG as a picture, so text cannot be
// selected with the mouse; this is what a "copy text" action should copy.
func PlainText(svg string) string {
	dec := xml.NewDecoder(strings.NewReader(svg))
	var out []string
	depth := 0
	var buf strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "text" {
				depth++
				buf.Reset()
			}
		case xml.CharData:
			if depth > 0 {
				buf.Write(t)
			}
		case xml.EndElement:
			if t.Name.Local == "text" && depth > 0 {
				depth--
				if s := strings.TrimSpace(buf.String()); s != "" {
					out = append(out, s)
				}
			}
		}
	}
	return strings.Join(out, "\n")
}

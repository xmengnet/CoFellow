package statediagram

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

func TestTransitionLabelsDoNotOverlap(t *testing.T) {
	src := `stateDiagram-v2
    [*] --> Choice
    state Choice <<choice>>
    Choice --> A : 是
    Choice --> B : 否
    Choice --> C : 可能
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	svg, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatal(err)
	}
	doc := parseAuditSVG(t, svg)
	want := map[string]bool{"是": true, "否": true, "可能": true}
	var boxes [][4]float64
	for _, el := range doc.els {
		if el.kind != "text" {
			continue
		}
		if want[strings.TrimSpace(el.content)] {
			boxes = append(boxes, el.box)
		}
	}
	if len(boxes) != 3 {
		t.Fatalf("found %d transition labels, want 3 (%v)", len(boxes), boxes)
	}
	for i := 0; i < len(boxes); i++ {
		for j := i + 1; j < len(boxes); j++ {
			if auditBoxesOverlap(boxes[i], boxes[j]) {
				t.Fatalf("transition labels overlap: %v and %v", boxes[i], boxes[j])
			}
		}
	}
}

package render

import (
	"math"
	"strings"
	"testing"
)

func TestDocSanitizesStyleAttributes(t *testing.T) {
	d := NewDoc()
	d.Rect(0, 0, 10, 10, 0, `x"><foreignObject><body/></foreignObject>`, "red", 1,
		`stroke-dasharray="4 3" onclick="alert(1)"`)
	d.Circle(5, 5, 3, `red" onload="x`, "blue", 1, "")
	d.Path("M0 0 L10 10", "red", `blue" onmouseover="x`, 1, `stroke-dasharray="2,2" onfocus="x"`)
	d.Text(0, 10, "hello", TextStyle{Color: `#fff" onclick="x`}, `onclick="x"`)
	svg := d.String()
	for _, bad := range []string{"foreignObject", "onclick", "onload", "onmouseover", "onfocus", "<body"} {
		if strings.Contains(svg, bad) {
			t.Fatalf("unsafe attribute leaked %q into the SVG:\n%s", bad, svg)
		}
	}
	if !strings.Contains(svg, `stroke-dasharray="4 3"`) || !strings.Contains(svg, `stroke-dasharray="2,2"`) {
		t.Fatalf("dash attributes were lost:\n%s", svg)
	}
}

func TestDocRejectsNonFiniteCoordinates(t *testing.T) {
	nan := math.NaN()
	inf := math.Inf(1)
	d := NewDoc()
	d.SetSize(nan, inf)
	d.Rect(nan, inf, nan, inf, nan, "red", "blue", nan, "")
	d.Circle(inf, nan, inf, "red", "blue", 1, "")
	d.Polygon([]Point{{X: nan, Y: inf}, {X: 1, Y: 2}}, "red", "blue", 1, "")
	d.Text(nan, inf, "x", TextStyle{Size: nan}, "")
	d.Translate(inf, nan, func() {})
	svg := d.String()
	for _, bad := range []string{"NaN", "+Inf", "-Inf"} {
		if strings.Contains(svg, bad) {
			t.Fatalf("non-finite value leaked %q:\n%s", bad, svg)
		}
	}
}

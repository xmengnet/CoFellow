package erdiagram

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// The renderer paints in three passes: relationship routes and markers, then
// the entity tables (backgrounds, dividers, text), then the relationship
// labels. These tests pin that order, because in SVG it is the order that
// decides which element ends up on top of which.

// svgIndexes returns the byte offset of every match of re, with the attributes
// of each element parsed.
func svgIndexes(svg string, re *regexp.Regexp) []int {
	var out []int
	for _, loc := range re.FindAllStringSubmatchIndex(svg, -1) {
		out = append(out, loc[0])
	}
	return out
}

func svgLastIndex(svg string, re *regexp.Regexp) int {
	idx := svgIndexes(svg, re)
	if len(idx) == 0 {
		return -1
	}
	return idx[len(idx)-1]
}

func svgFirstIndex(svg string, re *regexp.Regexp) int {
	idx := svgIndexes(svg, re)
	if len(idx) == 0 {
		return -1
	}
	return idx[0]
}

// TestRender_PaintOrderRoutesBoxesLabels is the regression test for "a line
// must never cover text": the route of every relationship, its crow's foot and
// its two ticks are drawn before the entity tables, the entity text is drawn
// with its table, and the relationship label (on its opaque background) is the
// very last thing painted.
func TestRender_PaintOrderRoutesBoxesLabels(t *testing.T) {
	src := `erDiagram
    direction TB
    CUSTOMER ||--o{ ORDER : places
    ORDER ||--|{ LINE_ITEM : contains
    CUSTOMER {
        string id PK
        string name
    }
    ORDER {
        string id PK
        string customer_id FK
    }
    LINE_ITEM {
        string order_id FK
        int qty
    }
`
	th := render.DefaultTheme(false)
	svg := renderOne(t, src)

	// Every relationship route and marker strokes with the theme line colour.
	routeRe := regexp.MustCompile(`<path [^>]*stroke="` + regexp.QuoteMeta(th.LineStroke) + `"`)
	routes := svgIndexes(svg, routeRe)
	if len(routes) == 0 {
		t.Fatalf("no relationship geometry found: %s", svg)
	}
	lastRoute := routes[len(routes)-1]

	// Entity tables: the outer rect plus the row rects.
	firstRect := svgFirstIndex(svg, regexp.MustCompile(`<rect `))
	if firstRect < 0 {
		t.Fatal("no entity boxes")
	}
	if lastRoute > firstRect {
		t.Errorf("a relationship route is painted after the first entity box (route=%d, box=%d)", lastRoute, firstRect)
	}

	// The label background must be a solid colour: an alpha blend would let
	// the route show through the glyphs.
	labelBg := regexp.MustCompile(`<rect [^>]*fill="` + regexp.QuoteMeta(th.LineLabelBg) + `"[^>]*/>`)
	if strings.Contains(svg, `fill-opacity`) {
		for _, loc := range regexp.MustCompile(`<rect ([^>]*)/>`).FindAllStringSubmatch(svg, -1) {
			if strings.Contains(loc[1], "fill-opacity") && strings.Contains(loc[1], th.LineLabelBg) {
				t.Errorf("relationship label background is translucent: %s", loc[0])
			}
		}
	}
	if svgFirstIndex(svg, labelBg) < 0 {
		t.Fatal("no relationship label background")
	}

	// Every label text (role word) comes after every entity text and after
	// every entity rect, and its background comes with it.
	entityText := func(content string) int {
		i := strings.Index(svg, ">"+content+"</text>")
		if i < 0 {
			t.Fatalf("entity text %q missing", content)
		}
		return i
	}
	lastEntityText := 0
	for _, s := range []string{"CUSTOMER", "string", "customer_id", "FK", "qty"} {
		if i := entityText(s); i > lastEntityText {
			lastEntityText = i
		}
	}
	// Rects of the entity tables only: the label backgrounds are the last
	// rects, and they are supposed to come after the tables.
	lastRect := -1
	rectRe := regexp.MustCompile(`<rect [^>]*/>`)
	for _, loc := range rectRe.FindAllStringIndex(svg, -1) {
		el := svg[loc[0]:loc[1]]
		if strings.Contains(el, `fill="`+th.LineLabelBg+`"`) {
			continue
		}
		lastRect = loc[0]
	}
	if lastRect < 0 {
		t.Fatal("no entity rects")
	}
	for _, role := range []string{"places", "contains"} {
		labelIdx := strings.Index(svg, ">"+role+"</text>")
		if labelIdx < 0 {
			t.Fatalf("label %q missing: %s", role, svg)
		}
		if labelIdx < lastEntityText {
			t.Errorf("label %q is painted before the last entity text", role)
		}
		if labelIdx < lastRect {
			t.Errorf("label %q is painted before an entity box", role)
		}
	}
}

// TestRender_EntityTextOverRouteGeometry checks the other half of the same
// contract: nothing from the relationship pass is painted after an entity
// table starts, so a route or a crow's foot can never land on a table's title
// or attribute text.
func TestRender_EntityTextOverRouteGeometry(t *testing.T) {
	th := render.DefaultTheme(false)
	svg := renderOne(t, `erDiagram
    direction LR
    CUSTOMER ||--o{ ORDER : places
    CUSTOMER {
        string id PK
        string name
    }
    ORDER {
        string id PK
    }
`)
	routeRe := regexp.MustCompile(`<path [^>]*stroke="` + regexp.QuoteMeta(th.LineStroke) + `"`)
	lastRoute := svgLastIndex(svg, routeRe)
	boxRe := regexp.MustCompile(`<rect [^>]*fill="` + regexp.QuoteMeta(orDefault(th.NodeFill, "#eeeeee")) + `"`)
	firstBox := svgFirstIndex(svg, boxRe)
	if lastRoute < 0 || firstBox < 0 {
		t.Fatalf("missing geometry (route=%d box=%d)", lastRoute, firstBox)
	}
	if lastRoute > firstBox {
		t.Fatal("relationship geometry must be painted before the entity tables")
	}
	// Known-good document order: the route, the box, the label.
	labelIdx := strings.Index(svg, ">places</text>")
	if labelIdx < firstBox {
		t.Fatal("the label must be painted after the entity tables")
	}
}

// TestRender_LabelBackgroundCoversRoute width-checks the label background: it
// has to be at least as wide as the text it sits behind, otherwise a route
// would poke out next to the glyphs.
func TestRender_LabelBackgroundCoversRoute(t *testing.T) {
	th := render.DefaultTheme(false)
	svg := renderOne(t, "erDiagram\n A ||--o{ B : places\n")
	if !strings.Contains(svg, `<rect `) {
		t.Fatalf("no label background: %s", svg)
	}
	re := regexp.MustCompile(`<rect x="([-\d.]+)" y="([-\d.]+)" width="([-\d.]+)" height="([-\d.]+)"`)
	m := re.FindStringSubmatch(svg)
	if m == nil {
		t.Fatalf("label rect missing: %s", svg)
	}
	w, _ := strconv.ParseFloat(m[3], 64)
	textW, _ := labelSize("places", th)
	if w+0.01 < textW {
		t.Errorf("label background width %.2f < text width %.2f", w, textW)
	}
}

package flow

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// TestZOrder_LinesBeforeLabels is the regression guard for the rule the
// visual reviews keep returning to: a line may never cover text. Routes are
// painted in one pass and every label in a later pass.
func TestZOrder_LinesBeforeLabels(t *testing.T) {
	d, err := Parse(loginSample)
	if err != nil {
		t.Fatal(err)
	}
	svg, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatal(err)
	}
	lastRoute := lastRouteIndex(svg)
	for _, label := range []string{">是<", ">否<"} {
		if i := strings.Index(svg, label); i >= 0 && i < lastRoute {
			t.Fatalf("edge label %s at %d is drawn before the last route at %d", label, i, lastRoute)
		}
	}
}

func TestZOrder_ClusterTitleAfterRoutes(t *testing.T) {
	src := `flowchart TD
    A[入口] --> B[准备]
    subgraph outer["外层容器"]
        B --> C[处理]
    end
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	svg, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatal(err)
	}
	if i := strings.Index(svg, "外层容器"); i >= 0 && i < lastRouteIndex(svg) {
		t.Fatalf("cluster title at %d is drawn before the last route at %d", i, lastRouteIndex(svg))
	}
}

// lastRouteIndex is the end offset of the last stroked edge path.
func lastRouteIndex(svg string) int {
	last := -1
	rest := svg
	offset := 0
	for {
		i := strings.Index(rest, `<path d="`)
		if i < 0 {
			break
		}
		tagEnd := strings.Index(rest[i:], "/>")
		if tagEnd < 0 {
			break
		}
		if strings.Contains(rest[i:i+tagEnd], `fill="none"`) && strings.Contains(rest[i:i+tagEnd], `stroke=`) {
			last = offset + i + tagEnd
		}
		offset += i + tagEnd + 2
		rest = rest[i+tagEnd+2:]
	}
	return last
}

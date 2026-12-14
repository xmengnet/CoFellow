package flow

import (
	"regexp"
	"strconv"
	"testing"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

type svgRect struct{ x, y, w, h float64 }

var rectTag = regexp.MustCompile(`<rect ([^/]*)/>`)

func rectAttr(tag, name string) float64 {
	m := regexp.MustCompile(name + `="([0-9.]+)"`).FindStringSubmatch(tag)
	if len(m) != 2 {
		return 0
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	return v
}

// TestCompoundClustersDoNotOverlapNodes guards the compound layout: a cluster
// box may contain a node or miss it entirely, but must never cut through one.
func TestCompoundClustersDoNotOverlapNodes(t *testing.T) {
	src := `flowchart LR
    X[外部] --> A1
    subgraph A[组A]
        A1 --> A2
    end
    subgraph B[组B]
        B1 --> B2
    end
    A2 --> B1
`
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	svg, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatal(err)
	}
	var clusters, nodes []svgRect
	for _, m := range rectTag.FindAllStringSubmatch(svg, -1) {
		tag := m[1]
		r := svgRect{rectAttr(tag, "x"), rectAttr(tag, "y"), rectAttr(tag, "width"), rectAttr(tag, "height")}
		switch {
		case regexp.MustCompile(`stroke-dasharray="4 3"`).MatchString(tag):
			clusters = append(clusters, r)
		case regexp.MustCompile(`fill="#eeeeee"`).MatchString(tag):
			nodes = append(nodes, r)
		}
	}
	if len(clusters) != 2 || len(nodes) != 5 {
		t.Fatalf("found %d clusters and %d nodes, want 2 and 5", len(clusters), len(nodes))
	}
	const eps = 1.0
	for _, c := range clusters {
		for _, n := range nodes {
			inside := n.x >= c.x-eps && n.y >= c.y-eps && n.x+n.w <= c.x+c.w+eps && n.y+n.h <= c.y+c.h+eps
			disjoint := n.x+n.w <= c.x+eps || n.x >= c.x+c.w-eps || n.y+n.h <= c.y+eps || n.y >= c.y+c.h-eps
			if !inside && !disjoint {
				t.Fatalf("cluster %+v cuts node %+v", c, n)
			}
		}
	}
}

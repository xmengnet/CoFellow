package dagre

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// TestLayout_ReferenceMaxDelta reports how far the Go layout strays from
// dagre-d3-es@7.0.14 for every reference case. It fails only when the worst
// delta exceeds the 0.5px tolerance; the measured value is logged so the
// numbers quoted in testdata/reference/README.md stay honest.
func TestLayout_ReferenceMaxDelta(t *testing.T) {
	cases := referenceCases()
	names := make([]string, 0, len(cases))
	for name := range cases {
		names = append(names, name)
	}
	worstCase, worstDelta := "", 0.0
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join("testdata", "reference", name+".json"))
		if err != nil {
			t.Fatalf("%s: read reference: %v", name, err)
		}
		var want refCase
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("%s: decode reference: %v", name, err)
		}
		g, opts := cases[name](t)
		width, height, err := LayoutSize(g, opts)
		if err != nil {
			t.Fatalf("%s: layout: %v", name, err)
		}

		delta := func(got, want float64) {
			if d := math.Abs(got - want); d > worstDelta {
				worstDelta = d
				worstCase = name
			}
		}
		delta(width, want.Graph.Width)
		delta(height, want.Graph.Height)
		for v, wn := range want.Nodes {
			label, ok := g.Node(v).(Attributes)
			if !ok {
				t.Fatalf("%s: node %s missing", name, v)
			}
			delta(label.Float("x"), wn.X)
			delta(label.Float("y"), wn.Y)
		}
		for _, we := range want.Edges {
			label, ok := g.Edge(we.V, we.W, we.Name).(Attributes)
			if !ok {
				t.Fatalf("%s: edge %s->%s missing", name, we.V, we.W)
			}
			points := label.Points("points")
			for i := range we.Points {
				if i >= len(points) {
					break
				}
				delta(points[i].X, we.Points[i].X)
				delta(points[i].Y, we.Points[i].Y)
			}
			if we.X != nil && label.Has("x") {
				delta(label.Float("x"), *we.X)
				delta(label.Float("y"), *we.Y)
			}
		}
	}
	t.Logf("worst delta vs dagre-d3-es@7.0.14: %.6fpx (case %q, %d cases)", worstDelta, worstCase, len(names))
	if worstDelta > tolerance {
		t.Fatalf("worst delta %.6fpx exceeds the %.1fpx tolerance", worstDelta, tolerance)
	}
}

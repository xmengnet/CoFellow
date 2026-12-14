// Package dagre is a pure-Go, file-by-file port of dagre-d3-es 7.0.14's
// src/dagre layout engine (which is upstream dagre 3.x). Every file keeps the
// name of the JavaScript module it came from (Go file names replace "-" with
// "_"), and every function keeps the upstream name, so the two
// implementations can be diffed side by side.
//
// # Public API
//
//	g := graph.NewWithOptions(graph.Options{Directed: true, Multigraph: true, Compound: true})
//	g.SetNode("a", &dagre.NodeLabel{Width: 50, Height: 40})
//	g.SetNode("b", &dagre.NodeLabel{Width: 50, Height: 40})
//	g.SetEdge("a", "b", &dagre.EdgeLabel{Minlen: 1, Weight: 1})
//	if err := dagre.Layout(g, dagre.Options{Rankdir: "TB"}); err != nil { ... }
//
// Layout writes results back into the labels it was given:
//
//   - *NodeLabel: X, Y (and Rank, Order, plus Width/Height for compound nodes),
//   - Attributes / map[string]any: "x", "y", "rank", "order", and "width",
//     "height" for compound nodes,
//   - *EdgeLabel: Points, and X/Y when dagre placed a label (HasXY).
//
// The graph label receives "width" and "height" (the layout bounding box) when
// it is an Attributes/map[string]any/*GraphLabel; LayoutSize returns the same
// numbers without needing a writable graph label.
//
// # Faithfulness notes
//
// The port keeps upstream quirks on purpose, because mermaid's rendering is
// tuned against them:
//
//   - Edges only get an x/y label position when the edge spans more than one
//     rank (dagre creates an "edge-label" dummy node); short edges only have
//     points.
//   - makeSpaceForEdgeLabels compares the rankdir case-sensitively against
//     "TB"/"BT" while everything else lowercases it, so 'tb' (dagre's own
//     default) and 'TB' behave differently for edges with a label. Options
//     passes the value through untouched.
//   - The default edge separation is 20, not the 10 that dagre's README
//     mentions: src/dagre/layout.js says `graphDefaults = { ranksep: 50,
//     edgesep: 20, nodesep: 50, rankdir: 'tb' }`.
//
// # Known gap
//
// A graph whose only edges are self loops while its nodes live in clusters can
// end up with the cluster blocks in the mirrored order compared to
// dagre-d3-es 7.0.14: with no real edges every layering ties on the crossing
// count and upstream keeps a different one. Everything else (all reference
// cases, including nested clusters and cycles) matches bit for bit.
//
// # Not ported
//
//   - src/dagre/debug.js (the ASCII layout dump used by the dagre test suite)
//     is not included; Options.DebugTiming covers the phase timings that came
//     from util.time.
//   - util.successorWeights/predecessorWeights are ported for API parity but
//     the layout pipeline does not use them (upstream does not either).
//   - The dagre-js layer (src/dagre-js: shape drawing, arrowheads, d3
//     integration) is out of scope: mermaid's renderer draws the SVG itself.
//
// # Verification against JavaScript
//
// The reference generator lives outside the build (see
// pkg/mermaid/dagre/testdata/reference/README.md). It installs
// dagre-d3-es@7.0.14 and dumps node centres, edge points and graph size for
// the cases in layout_reference_test.go:
//
//	cd /tmp/dagre-ref && npm i dagre-d3-es@7.0.14
//	node dump.mjs out                     # script kept in the README
//	cp out/*.json <repo>/pkg/mermaid/dagre/testdata/reference/
//
// layout_reference_test.go then re-builds the same graphs, runs Layout and
// requires every coordinate to match within 0.5px.
package dagre

// Point is a 2D point (dagre's {x, y}).
type Point struct {
	X float64
	Y float64
}

// NodeLabel is the public node label. Nodes may also be labelled with an
// Attributes map; this struct is the typed convenience form.
type NodeLabel struct {
	Width  float64
	Height float64

	// Outputs.
	X     float64
	Y     float64
	Rank  int
	Order int
}

// EdgeLabel is the public edge label.
type EdgeLabel struct {
	// Outputs.
	Points []Point
	X      float64
	Y      float64
	// HasXY reports whether dagre assigned a label position. Upstream only
	// does that for edges spanning more than one rank.
	HasXY bool

	// Inputs (all optional, zero means "use the dagre default").
	Width       float64
	Height      float64
	Minlen      float64
	Weight      float64
	Labelpos    string
	Labeloffset float64
}

// GraphLabel is the typed form of a graph label. Layout writes Width/Height
// into it and reads the option fields that Options does not override.
type GraphLabel struct {
	Rankdir   string
	Nodesep   float64
	Ranksep   float64
	Edgesep   float64
	MarginX   float64
	MarginY   float64
	Ranker    string
	Acyclicer string
	Align     string

	// Outputs.
	Width  float64
	Height float64
}

// Options configures Layout. Zero values mean "use the dagre default":
// rankdir tb, nodesep 50, ranksep 50, edgesep 20, marginx 0, marginy 0,
// ranker network-simplex, align none, acyclicer dfs.
type Options struct {
	// Rankdir is TB, BT, LR or RL. dagre's own default is the lowercase "tb";
	// the value is passed through as-is because makeSpaceForEdgeLabels
	// compares it case-sensitively (see the package comment).
	Rankdir string
	// Nodesep is the separation between nodes in the same rank (default 50).
	Nodesep float64
	// Ranksep is the separation between ranks (default 50).
	Ranksep float64
	// Edgesep is the separation between edges/edge dummies (default 20).
	Edgesep float64
	// MarginX and MarginY are added around the drawing (default 0).
	MarginX float64
	MarginY float64
	// Ranker is "network-simplex" (default), "tight-tree" or "longest-path".
	Ranker string
	// Align is "", "UL", "UR", "DL" or "DR".
	Align string
	// Acyclicer is "" (depth first search feedback arc set, the default) or
	// "greedy".
	Acyclicer string
	// DebugTiming prints a phase timing table to stdout.
	DebugTiming bool
}

// DefaultOptions returns the dagre defaults as an Options value.
func DefaultOptions() Options {
	return Options{
		Rankdir: "tb",
		Nodesep: 50,
		Ranksep: 50,
		Edgesep: 20,
		Ranker:  "network-simplex",
	}
}

// withDefaults fills the zero fields with the dagre defaults.
func (o Options) withDefaults() Options {
	def := DefaultOptions()
	if o.Rankdir == "" {
		o.Rankdir = def.Rankdir
	}
	if o.Nodesep == 0 {
		o.Nodesep = def.Nodesep
	}
	if o.Ranksep == 0 {
		o.Ranksep = def.Ranksep
	}
	if o.Edgesep == 0 {
		o.Edgesep = def.Edgesep
	}
	if o.Ranker == "" {
		o.Ranker = def.Ranker
	}
	return o
}

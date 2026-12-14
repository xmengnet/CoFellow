// Package diagram is the layout model shared by every diagram parser and
// renderer. It mirrors the data Mermaid's rendering-util consumes: nodes,
// clusters (subgraphs), edges with marker styles, and a per-diagram theme
// class table.
package diagram

// Direction is the flow direction of a graph.
type Direction string

const (
	TD Direction = "TD"
	TB Direction = "TB"
	LR Direction = "LR"
	RL Direction = "RL"
	BT Direction = "BT"
)

// Shape is a node's outline.
type Shape string

const (
	ShapeRect             Shape = "rect"
	ShapeRounded          Shape = "rounded"
	ShapeStadium          Shape = "stadium"
	ShapeSubroutine       Shape = "subroutine"
	ShapeCylinder         Shape = "cylinder"
	ShapeCircle           Shape = "circle"
	ShapeDoubleCircle     Shape = "double-circle"
	ShapeDiamond          Shape = "diamond"
	ShapeHexagon          Shape = "hexagon"
	ShapeParallelogram    Shape = "parallelogram"
	ShapeParallelogramAlt Shape = "parallelogram-alt"
	ShapeTrapezoid        Shape = "trapezoid"
	ShapeTrapezoidAlt     Shape = "trapezoid-alt"
	ShapeAsymmetric       Shape = "asymmetric"
	ShapeData             Shape = "data" // ER entity / class box
	ShapeNote             Shape = "note"
	ShapeState            Shape = "state"
	ShapeFork             Shape = "fork"
	ShapeStart            Shape = "start" // filled circle (state diagram)
	ShapeEnd              Shape = "end"   // ring (state diagram)
)

// Point is a point in diagram coordinates.
type Point struct {
	X float64
	Y float64
}

// Node is one laid-out box.
type Node struct {
	ID     string
	Label  string
	Shape  Shape
	Class  string
	Styles map[string]string

	// Parent is the containing subgraph ID ("" for the root).
	Parent string

	// Width/Height are the measured box size, filled by the renderer.
	Width  float64
	Height float64
	// X/Y is the box centre after layout.
	X float64
	Y float64

	// Lines is the wrapped label, filled by the renderer.
	Lines []string

	// Direction lets a subgraph override the diagram direction.
	Direction Direction
}

// Edge is one connection between nodes.
type Edge struct {
	ID    string
	From  string
	To    string
	Label string
	Class string

	StartMarker string // "", "arrow", "circle", "cross"
	EndMarker   string // "", "arrow", "circle", "cross"
	Style       string // "solid", "dotted", "thick"
	Curve       string // "", "linear", "basis", "step", "bump"

	Styles map[string]string

	// Points is the routed polyline from source to target, filled by the
	// renderer after layout.
	Points []Point
	// LabelX/LabelY is the label centre, filled by the renderer.
	LabelX float64
	LabelY float64
	// HasLabelPos reports that the layout supplied an explicit label anchor;
	// without it (0,0) must not be mistaken for a real position.
	HasLabelPos bool

	// MinLen is dagre's minlen; 0 means 1.
	MinLen int
}

// Subgraph is a cluster.
type Subgraph struct {
	ID        string
	Label     string
	Parent    string
	Direction Direction
	Class     string
	Styles    map[string]string

	X      float64
	Y      float64
	Width  float64
	Height float64
}

// ClassDef is a style class definition.
type ClassDef struct {
	Name        string
	Fill        string
	Stroke      string
	StrokeWidth string
	Color       string
	FontSize    string
	FontWeight  string

	// Styles keeps every declaration, including properties that have no
	// dedicated field above (stroke-dasharray, opacity, ...). Parsers fill it
	// so renderers can resolve a class without losing declarations.
	Styles map[string]string
}

// ShapeEllipse is the `(-text-)` flowchart outline. It is not part of the
// classic renderer's switch yet; parsers map it here so the shape survives a
// round trip.
const ShapeEllipse Shape = "ellipse"

// Apply merges a style map onto a target style map.
func Apply(dst map[string]string, src map[string]string) map[string]string {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]string, len(src))
	}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// Diagram is one parsed flowchart-like graph: flowchart, class, state and ER
// share it. Each node and edge keeps its declaration order.
type Diagram struct {
	Type      string
	Title     string
	Direction Direction
	Nodes     []*Node
	Edges     []*Edge
	Subgraphs []*Subgraph
	Classes   map[string]*ClassDef
}

// NodeByID returns the node with the given ID, or nil.
func (d *Diagram) NodeByID(id string) *Node {
	for _, n := range d.Nodes {
		if n.ID == id {
			return n
		}
	}
	return nil
}

// NodeMap indexes nodes by ID.
func (d *Diagram) NodeMap() map[string]*Node {
	m := make(map[string]*Node, len(d.Nodes))
	for _, n := range d.Nodes {
		m[n.ID] = n
	}
	return m
}

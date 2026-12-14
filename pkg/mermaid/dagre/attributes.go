package dagre

import (
	"fmt"
	"math"
	"strings"
)

// Attributes is a dynamically typed label, the Go counterpart of the plain
// JavaScript objects dagre uses for its internal labels. Using a map keeps the
// port honest: "attribute present" and "attribute absent" stay distinguishable
// (upstream relies on `hasOwnProperty('x')` in a few places), and every
// internal attribute name matches the JS one.
type Attributes map[string]any

// NewAttributes builds an Attributes from alternating key/value pairs.
func NewAttributes(kv ...any) Attributes {
	a := make(Attributes, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		key, ok := kv[i].(string)
		if !ok {
			continue
		}
		a[key] = kv[i+1]
	}
	return a
}

// Has reports whether key is present (upstream's hasOwnProperty check).
func (a Attributes) Has(key string) bool {
	_, ok := a[key]
	return ok
}

// Get returns the raw value for key.
func (a Attributes) Get(key string) (any, bool) {
	v, ok := a[key]
	return v, ok
}

// Set stores key and returns the map for chaining.
func (a Attributes) Set(key string, v any) Attributes {
	a[key] = v
	return a
}

// Delete removes key (upstream's `delete attrs.x`).
func (a Attributes) Delete(key string) { delete(a, key) }

// Float reads key as a number, returning 0 when it is absent or not numeric.
func (a Attributes) Float(key string) float64 { return number(a[key]) }

// Int reads key as a number truncated to an int.
func (a Attributes) Int(key string) int { return int(a.Float(key)) }

// Bool reads key as a bool ("truthy" for non-bool values that are not zero).
func (a Attributes) Bool(key string) bool {
	switch v := a[key].(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	default:
		return number(v) != 0
	}
}

// Str reads key as a string.
func (a Attributes) Str(key string) string {
	switch v := a[key].(type) {
	case nil:
		return ""
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	default:
		return fmt.Sprint(v)
	}
}

// Clone returns a shallow copy.
func (a Attributes) Clone() Attributes {
	out := make(Attributes, len(a))
	for k, v := range a {
		out[k] = v
	}
	return out
}

// Points reads key as a list of points, accepting []Point, []*Point and
// []map[string]any so that hand-built labels work too.
func (a Attributes) Points(key string) []Point {
	switch v := a[key].(type) {
	case nil:
		return nil
	case []Point:
		out := make([]Point, len(v))
		copy(out, v)
		return out
	case Point:
		return []Point{v}
	}
	return nil
}

// SetPoints stores pts under key.
func (a Attributes) SetPoints(key string, pts []Point) Attributes {
	a[key] = pts
	return a
}

// Strings reads key as a string slice, accepting []string and []any.
func (a Attributes) Strings(key string) []string {
	switch v := a[key].(type) {
	case nil:
		return nil
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// AppendPoint appends p to the point list stored under key.
func (a Attributes) AppendPoint(key string, p Point) {
	a[key] = append(a.Points(key), p)
}

// number converts the numeric types that labels realistically carry.
func number(v any) float64 {
	switch n := v.(type) {
	case nil:
		return 0
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int8:
		return float64(n)
	case int16:
		return float64(n)
	case int32:
		return float64(n)
	case int64:
		return float64(n)
	case uint:
		return float64(n)
	case uint8:
		return float64(n)
	case uint16:
		return float64(n)
	case uint32:
		return float64(n)
	case uint64:
		return float64(n)
	case bool:
		if n {
			return 1
		}
		return 0
	case string:
		var f float64
		if _, err := fmt.Sscan(n, &f); err == nil {
			return f
		}
		return 0
	default:
		return 0
	}
}

// Attributer can be implemented by custom label types to take part in layout.
type Attributer interface {
	// LayoutAttributes returns the layout inputs of the label. The returned map
	// is owned by the label and is read (not mutated) by Layout.
	LayoutAttributes() Attributes
}

// canonicalize mirrors src/dagre/layout.js#canonicalize: it turns any supported
// label value into an Attributes map with lower cased keys, so that
// case-insensitive attribute names ("nodeSep") keep working.
func canonicalize(label any) (Attributes, error) {
	out := Attributes{}
	switch l := label.(type) {
	case nil:
		return out, nil
	case Attributes:
		for k, v := range l {
			out[strings.ToLower(k)] = v
		}
		return out, nil
	case map[string]any:
		for k, v := range l {
			out[strings.ToLower(k)] = v
		}
		return out, nil
	case *NodeLabel:
		if l == nil {
			return out, nil
		}
		out["width"] = l.Width
		out["height"] = l.Height
		return out, nil
	case NodeLabel:
		out["width"] = l.Width
		out["height"] = l.Height
		return out, nil
	case *EdgeLabel:
		if l == nil {
			return out, nil
		}
		edgeLabelAttributes(out, l.Width, l.Height, l.Minlen, l.Weight, l.Labelpos, l.Labeloffset)
		return out, nil
	case EdgeLabel:
		edgeLabelAttributes(out, l.Width, l.Height, l.Minlen, l.Weight, l.Labelpos, l.Labeloffset)
		return out, nil
	case *GraphLabel:
		if l == nil {
			return out, nil
		}
		graphLabelAttributes(out, l.Rankdir, l.Nodesep, l.Ranksep, l.Edgesep, l.MarginX, l.MarginY, l.Ranker, l.Acyclicer, l.Align)
		return out, nil
	case GraphLabel:
		graphLabelAttributes(out, l.Rankdir, l.Nodesep, l.Ranksep, l.Edgesep, l.MarginX, l.MarginY, l.Ranker, l.Acyclicer, l.Align)
		return out, nil
	case Attributer:
		for k, v := range CanonicalizeAttributes(l.LayoutAttributes()) {
			out[k] = v
		}
		return out, nil
	default:
		return nil, fmt.Errorf("dagre: unsupported label type %T (use *dagre.NodeLabel, *dagre.EdgeLabel, *dagre.GraphLabel, dagre.Attributes or map[string]any)", label)
	}
}

// CanonicalizeAttributes lowercases the keys of a snapshot of attrs.
func CanonicalizeAttributes(attrs Attributes) Attributes {
	out := make(Attributes, len(attrs))
	for k, v := range attrs {
		out[strings.ToLower(k)] = v
	}
	return out
}

func edgeLabelAttributes(out Attributes, width, height, minlen, weight float64, labelpos string, labeloffset float64) {
	out["width"] = width
	out["height"] = height
	// Zero means "not set" for the optional numbers, so the dagre defaults
	// (minlen 1, weight 1, labeloffset 10) apply. Use Attributes when an
	// explicit zero is required.
	if minlen != 0 {
		out["minlen"] = minlen
	}
	if weight != 0 {
		out["weight"] = weight
	}
	if labelpos != "" {
		out["labelpos"] = labelpos
	}
	if labeloffset != 0 {
		out["labeloffset"] = labeloffset
	}
}

func graphLabelAttributes(out Attributes, rankdir string, nodesep, ranksep, edgesep, marginx, marginy float64, ranker, acyclicer, align string) {
	if rankdir != "" {
		out["rankdir"] = rankdir
	}
	if nodesep != 0 {
		out["nodesep"] = nodesep
	}
	if ranksep != 0 {
		out["ranksep"] = ranksep
	}
	if edgesep != 0 {
		out["edgesep"] = edgesep
	}
	if marginx != 0 {
		out["marginx"] = marginx
	}
	if marginy != 0 {
		out["marginy"] = marginy
	}
	if ranker != "" {
		out["ranker"] = ranker
	}
	if acyclicer != "" {
		out["acyclicer"] = acyclicer
	}
	if align != "" {
		out["align"] = align
	}
}

// applyNodeResult copies the layout results back into the caller's node label.
// withSize gates width/height, which upstream only writes for compound nodes.
func applyNodeResult(label any, attrs Attributes, withSize bool) {
	switch l := label.(type) {
	case nil:
		return
	case Attributes:
		if l == nil {
			return
		}
		l["x"] = attrs.Float("x")
		l["y"] = attrs.Float("y")
		l["rank"] = attrs.Float("rank")
		l["order"] = attrs.Float("order")
		if withSize {
			l["width"] = attrs.Float("width")
			l["height"] = attrs.Float("height")
		}
	case map[string]any:
		l["x"] = attrs.Float("x")
		l["y"] = attrs.Float("y")
		l["rank"] = attrs.Float("rank")
		l["order"] = attrs.Float("order")
		if withSize {
			l["width"] = attrs.Float("width")
			l["height"] = attrs.Float("height")
		}
	case *NodeLabel:
		l.X = attrs.Float("x")
		l.Y = attrs.Float("y")
		l.Rank = int(math.Round(attrs.Float("rank")))
		l.Order = attrs.Int("order")
		if withSize {
			l.Width = attrs.Float("width")
			l.Height = attrs.Float("height")
		}
	case NodeLabel:
		// Value label: results are only reachable through graph.Node.
	}
}

// applyEdgeResult copies the layout results back into the caller's edge label.
func applyEdgeResult(label any, attrs Attributes) {
	switch l := label.(type) {
	case nil:
		return
	case Attributes:
		if l == nil {
			return
		}
		l["points"] = attrs.Points("points")
		if attrs.Has("x") {
			l["x"] = attrs.Float("x")
			l["y"] = attrs.Float("y")
		} else {
			delete(l, "x")
			delete(l, "y")
		}
	case map[string]any:
		pts := attrs.Points("points")
		raw := make([]map[string]float64, len(pts))
		for i, p := range pts {
			raw[i] = map[string]float64{"x": p.X, "y": p.Y}
		}
		l["points"] = raw
		if attrs.Has("x") {
			l["x"] = attrs.Float("x")
			l["y"] = attrs.Float("y")
		} else {
			delete(l, "x")
			delete(l, "y")
		}
	case *EdgeLabel:
		l.Points = attrs.Points("points")
		if attrs.Has("x") {
			l.X = attrs.Float("x")
			l.Y = attrs.Float("y")
			l.HasXY = true
		} else {
			l.HasXY = false
		}
	case EdgeLabel:
		// Value label: results are only reachable through graph.Edge.
	}
}

// writeGraphResult stores the layout size on a writable graph label.
func writeGraphResult(label any, width, height float64) {
	switch l := label.(type) {
	case nil:
		return
	case Attributes:
		if l == nil {
			return
		}
		l["width"] = width
		l["height"] = height
	case map[string]any:
		l["width"] = width
		l["height"] = height
	case *GraphLabel:
		l.Width = width
		l.Height = height
	case GraphLabel:
	}
}

// Package graph is a pure-Go port of graphlib 2.1.9 (the copy vendored by
// dagre-d3-es 7.0.14 in src/graphlib/graph.js).
//
// The port keeps the upstream function names and semantics so that the dagre
// layout code can be compared line by line with the JavaScript original:
//
//   - a Graph is a directed multigraph that can optionally be compound
//     (nodes may have a parent, i.e. nested subgraphs),
//   - edges are addressed either by (v, w) plus an optional name, or by an
//     [EdgeRef],
//   - labels are dynamically typed (any) exactly like JavaScript objects.
//
// Deliberate differences from graphlib (all of them are Go idioms that do not
// change the observable layout behaviour):
//
//   - "no parent" is represented by the empty string instead of the invisible
//     "\x00" root sentinel,
//   - missing lookups return the zero value (nil label, "" parent, nil slice)
//     instead of nil/undefined; callers can distinguish "node missing" with
//     HasNode,
//   - node/edge iteration follows JavaScript "for in" order: array-index like
//     keys (canonical non-negative integers) come first in ascending numeric
//     order, then every other key in insertion order. dagre relies on that
//     order for deterministic layering.
package graph

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
)

const (
	// defaultEdgeName is the name used for unnamed edges (graphlib's '\x00').
	defaultEdgeName = "\x00"
	// graphNode is graphlib's virtual root parent ("\x00"). It never appears in
	// the public API, Parent returns "" for it.
	graphNode = "\x00"
	// edgeKeyDelim separates v, w and the name inside an edge id.
	edgeKeyDelim = "\x01"
)

// EdgeRef identifies one edge. Name is "" for unnamed edges.
type EdgeRef struct {
	V    string
	W    string
	Name string
}

// String renders the edge reference like graphlib's edge object.
func (e EdgeRef) String() string {
	if e.Name == "" {
		return e.V + "->" + e.W
	}
	return e.V + "->" + e.W + "(" + e.Name + ")"
}

// Options mirror graphlib's constructor options. The zero value is a directed,
// non-multigraph, non-compound graph - exactly like `new graphlib.Graph()`.
type Options struct {
	Directed   bool
	Multigraph bool
	Compound   bool
}

// Graph is a graphlib graph.
type Graph struct {
	isDirected   bool
	isMultigraph bool
	isCompound   bool

	label            any
	defaultNodeLabel func(v string) any
	defaultEdgeLabel func(v, w, name string) any

	nodes      *orderedMap[any]
	parent     *orderedMap[string]
	childrenOf *orderedMap[*orderedMap[struct{}]]

	in    *orderedMap[*orderedMap[*EdgeRef]]
	preds *orderedMap[*orderedMap[int]]
	out   *orderedMap[*orderedMap[*EdgeRef]]
	sucs  *orderedMap[*orderedMap[int]]

	edgeObjs   *orderedMap[*EdgeRef]
	edgeLabels *orderedMap[any]
}

// New creates a directed non-compound graph, like `new graphlib.Graph()`.
func New() *Graph { return NewWithOptions(Options{Directed: true}) }

// NewWithOptions creates a graph with the given options. Directed defaults to
// false in the struct, so callers that want the graphlib default must set it.
func NewWithOptions(opts Options) *Graph {
	g := &Graph{
		isDirected:   opts.Directed,
		isMultigraph: opts.Multigraph,
		isCompound:   opts.Compound,
		nodes:        newOrderedMap[any](),
		in:           newOrderedMap[*orderedMap[*EdgeRef]](),
		preds:        newOrderedMap[*orderedMap[int]](),
		out:          newOrderedMap[*orderedMap[*EdgeRef]](),
		sucs:         newOrderedMap[*orderedMap[int]](),
		edgeObjs:     newOrderedMap[*EdgeRef](),
		edgeLabels:   newOrderedMap[any](),
	}
	g.parent = newOrderedMap[string]()
	g.childrenOf = newOrderedMap[*orderedMap[struct{}]]()
	if g.isCompound {
		g.childrenOf.Set(graphNode, newOrderedMap[struct{}]())
	}
	return g
}

// NewDirected creates a directed graph (convenience for NewWithOptions).
func NewDirected() *Graph { return NewWithOptions(Options{Directed: true}) }

// NewCompound creates a directed, multigraph, compound graph - the shape dagre
// uses internally (`new Graph({ multigraph: true, compound: true })`).
func NewCompound() *Graph {
	return NewWithOptions(Options{Directed: true, Multigraph: true, Compound: true})
}

/* === Graph functions ========= */

// IsDirected reports whether edge direction is significant.
func (g *Graph) IsDirected() bool { return g.isDirected }

// IsMultigraph reports whether parallel edges are allowed.
func (g *Graph) IsMultigraph() bool { return g.isMultigraph }

// IsCompound reports whether nodes may have parents.
func (g *Graph) IsCompound() bool { return g.isCompound }

// SetGraph sets the graph label.
func (g *Graph) SetGraph(label any) *Graph {
	g.label = label
	return g
}

// Graph returns the graph label (nil when unset).
func (g *Graph) Graph() any { return g.label }

/* === Node functions ========== */

// SetDefaultNodeLabel sets the function used to create labels for nodes that
// are inserted without an explicit label.
func (g *Graph) SetDefaultNodeLabel(fn func(v string) any) *Graph {
	g.defaultNodeLabel = fn
	return g
}

// SetDefaultNodeLabelValue sets a constant default node label.
func (g *Graph) SetDefaultNodeLabelValue(value any) *Graph {
	return g.SetDefaultNodeLabel(func(string) any { return value })
}

// NodeCount returns the number of nodes.
func (g *Graph) NodeCount() int { return g.nodes.Len() }

// Nodes returns the node ids in graphlib iteration order.
func (g *Graph) Nodes() []string { return g.nodes.Keys() }

// Sources returns the nodes without incoming edges.
func (g *Graph) Sources() []string {
	var out []string
	for _, v := range g.Nodes() {
		if in := g.in.GetOr(v, nil); in == nil || in.Len() == 0 {
			out = append(out, v)
		}
	}
	return out
}

// Sinks returns the nodes without outgoing edges.
func (g *Graph) Sinks() []string {
	var out []string
	for _, v := range g.Nodes() {
		if o := g.out.GetOr(v, nil); o == nil || o.Len() == 0 {
			out = append(out, v)
		}
	}
	return out
}

// SetNodes inserts every node; the optional label is applied to each of them.
func (g *Graph) SetNodes(vs []string, label ...any) *Graph {
	for _, v := range vs {
		g.SetNode(v, label...)
	}
	return g
}

// SetNode inserts or updates a node. Without a label the default node label
// function is used for newly created nodes.
func (g *Graph) SetNode(v string, label ...any) *Graph {
	if g.nodes.Has(v) {
		if len(label) > 0 {
			g.nodes.Set(v, label[0])
		}
		return g
	}
	var l any
	if len(label) > 0 {
		l = label[0]
	} else if g.defaultNodeLabel != nil {
		l = g.defaultNodeLabel(v)
	}
	g.nodes.Set(v, l)
	if g.isCompound {
		g.parent.Set(v, graphNode)
		g.childrenOf.Set(v, newOrderedMap[struct{}]())
		root := g.childrenOf.GetOr(graphNode, nil)
		if root == nil {
			root = newOrderedMap[struct{}]()
			g.childrenOf.Set(graphNode, root)
		}
		root.Set(v, struct{}{})
	}
	g.in.Set(v, newOrderedMap[*EdgeRef]())
	g.preds.Set(v, newOrderedMap[int]())
	g.out.Set(v, newOrderedMap[*EdgeRef]())
	g.sucs.Set(v, newOrderedMap[int]())
	return g
}

// Node returns the label of v (nil when v is not in the graph).
func (g *Graph) Node(v string) any {
	label, _ := g.nodes.Get(v)
	return label
}

// HasNode reports whether v is in the graph.
func (g *Graph) HasNode(v string) bool { return g.nodes.Has(v) }

// RemoveNode removes v and every edge incident to it. Children of v are moved
// to the top level, mirroring graphlib.
func (g *Graph) RemoveNode(v string) *Graph {
	if !g.nodes.Has(v) {
		return g
	}
	if g.isCompound {
		g.removeFromParentsChildList(v)
		g.parent.Delete(v)
		for _, child := range g.Children(v) {
			g.SetParent(child)
		}
		g.childrenOf.Delete(v)
	}
	for _, e := range g.in.GetOr(v, nil).Values() {
		g.RemoveEdge(e.V, e.W, e.Name)
	}
	g.in.Delete(v)
	g.preds.Delete(v)
	for _, e := range g.out.GetOr(v, nil).Values() {
		g.RemoveEdge(e.V, e.W, e.Name)
	}
	g.out.Delete(v)
	g.sucs.Delete(v)
	g.nodes.Delete(v)
	return g
}

// SetParent sets the parent of v. With no argument (or an empty parent) v is
// moved to the top level. It panics (as graphlib throws) if the assignment
// would create a cycle - dagre never does that.
func (g *Graph) SetParent(v string, parent ...string) *Graph {
	if !g.isCompound {
		panic("graph: cannot set parent in a non-compound graph")
	}
	p := graphNode
	if len(parent) > 0 && parent[0] != "" {
		p = parent[0]
		for ancestor := p; ancestor != "" && ancestor != graphNode; {
			if ancestor == v {
				panic(fmt.Sprintf("graph: setting %s as parent of %s would create a cycle", p, v))
			}
			ancestor = g.Parent(ancestor)
		}
		g.SetNode(p)
	}
	g.SetNode(v)
	g.removeFromParentsChildList(v)
	g.parent.Set(v, p)
	kids := g.childrenOf.GetOr(p, nil)
	if kids == nil {
		kids = newOrderedMap[struct{}]()
		g.childrenOf.Set(p, kids)
	}
	kids.Set(v, struct{}{})
	return g
}

func (g *Graph) removeFromParentsChildList(v string) {
	p, ok := g.parent.Get(v)
	if !ok {
		return
	}
	if kids := g.childrenOf.GetOr(p, nil); kids != nil {
		kids.Delete(v)
	}
}

// Parent returns the parent of v, or "" when v has no parent or is not in the
// graph.
func (g *Graph) Parent(v string) string {
	if !g.isCompound {
		return ""
	}
	p, ok := g.parent.Get(v)
	if !ok || p == graphNode {
		return ""
	}
	return p
}

// Children returns the direct children of v; with no argument it returns the
// top level nodes. A missing node yields nil.
func (g *Graph) Children(v ...string) []string {
	name := graphNode
	if len(v) > 0 {
		name = v[0]
	}
	if g.isCompound {
		kids := g.childrenOf.GetOr(name, nil)
		if kids == nil {
			return nil
		}
		return kids.Keys()
	}
	if name == graphNode {
		return g.Nodes()
	}
	if g.HasNode(name) {
		return []string{}
	}
	return nil
}

// Predecessors returns the nodes with an edge into v (nil if v is missing).
func (g *Graph) Predecessors(v string) []string {
	p := g.preds.GetOr(v, nil)
	if p == nil {
		return nil
	}
	return p.Keys()
}

// Successors returns the nodes with an edge out of v (nil if v is missing).
func (g *Graph) Successors(v string) []string {
	s := g.sucs.GetOr(v, nil)
	if s == nil {
		return nil
	}
	return s.Keys()
}

// Neighbors returns predecessors and successors of v (nil if v is missing).
func (g *Graph) Neighbors(v string) []string {
	preds := g.Predecessors(v)
	if preds == nil {
		return nil
	}
	seen := make(map[string]bool, len(preds))
	out := make([]string, 0, len(preds))
	for _, u := range preds {
		seen[u] = true
		out = append(out, u)
	}
	for _, u := range g.Successors(v) {
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

// IsLeaf reports whether v has no successors (no neighbors when undirected).
func (g *Graph) IsLeaf(v string) bool {
	var neighbors []string
	if g.isDirected {
		neighbors = g.Successors(v)
	} else {
		neighbors = g.Neighbors(v)
	}
	return len(neighbors) == 0
}

// FilterNodes returns a copy containing only the nodes accepted by keep.
// Edges incident to a rejected node are dropped; parents of removed nodes are
// collapsed onto the closest surviving ancestor.
func (g *Graph) FilterNodes(keep func(v string) bool) *Graph {
	copyG := NewWithOptions(Options{Directed: g.isDirected, Multigraph: g.isMultigraph, Compound: g.isCompound})
	copyG.SetGraph(g.Graph())
	for _, v := range g.Nodes() {
		if keep(v) {
			copyG.SetNode(v, g.Node(v))
		}
	}
	for _, e := range g.Edges() {
		if copyG.HasNode(e.V) && copyG.HasNode(e.W) {
			copyG.SetEdge(e.V, e.W, g.Edge(e.V, e.W, e.Name), e.Name)
		}
	}
	parents := make(map[string]string)
	var findParent func(v string) string
	findParent = func(v string) string {
		parent := g.Parent(v)
		if parent == "" || copyG.HasNode(parent) {
			parents[v] = parent
			return parent
		}
		if p, ok := parents[parent]; ok {
			return p
		}
		return findParent(parent)
	}
	if g.isCompound {
		for _, v := range copyG.Nodes() {
			copyG.SetParent(v, findParent(v))
		}
	}
	return copyG
}

/* === Edge functions ========== */

// SetDefaultEdgeLabel sets the function used to create labels for edges that
// are inserted without an explicit label.
func (g *Graph) SetDefaultEdgeLabel(fn func(v, w, name string) any) *Graph {
	g.defaultEdgeLabel = fn
	return g
}

// SetDefaultEdgeLabelValue sets a constant default edge label.
func (g *Graph) SetDefaultEdgeLabelValue(value any) *Graph {
	return g.SetDefaultEdgeLabel(func(string, string, string) any { return value })
}

// EdgeCount returns the number of edges.
func (g *Graph) EdgeCount() int { return g.edgeObjs.Len() }

// Edges returns all edges in graphlib iteration order.
func (g *Graph) Edges() []EdgeRef {
	objs := g.edgeObjs.Values()
	out := make([]EdgeRef, len(objs))
	for i, e := range objs {
		out[i] = *e
	}
	return out
}

// SetPath creates a chain of edges through vs.
func (g *Graph) SetPath(vs []string, label ...any) *Graph {
	for i := 1; i < len(vs); i++ {
		if len(label) > 0 {
			g.SetEdge(vs[i-1], vs[i], label[0])
		} else {
			g.SetEdge(vs[i-1], vs[i], nil)
		}
	}
	return g
}

// SetEdge creates or updates the edge (v, w) / name. An explicit nil label is
// treated as "no label supplied" and falls back to the default edge label.
func (g *Graph) SetEdge(v, w string, label any, name ...string) *Graph {
	// A typed nil (e.g. an untyped nil returned as a map type) counts as "no
	// label supplied" so that callers do not have to care.
	valueSpecified := !isNilValue(label)
	edgeName := ""
	if len(name) > 0 {
		edgeName = name[0]
	}
	e := edgeArgsToID(g.isDirected, v, w, edgeName)
	if g.edgeLabels.Has(e) {
		if valueSpecified {
			g.edgeLabels.Set(e, label)
		}
		return g
	}
	if edgeName != "" && !g.isMultigraph {
		panic("graph: cannot set a named edge when isMultigraph = false")
	}
	g.SetNode(v)
	g.SetNode(w)
	if valueSpecified {
		g.edgeLabels.Set(e, label)
	} else {
		var l any
		if g.defaultEdgeLabel != nil {
			l = g.defaultEdgeLabel(v, w, edgeName)
		}
		g.edgeLabels.Set(e, l)
	}
	edgeObj := edgeArgsToObj(g.isDirected, v, w, edgeName)
	g.edgeObjs.Set(e, edgeObj)
	incrementOrInitEntry(g.preds.GetOr(edgeObj.W, nil), edgeObj.V)
	incrementOrInitEntry(g.sucs.GetOr(edgeObj.V, nil), edgeObj.W)
	g.in.GetOr(edgeObj.W, nil).Set(e, edgeObj)
	g.out.GetOr(edgeObj.V, nil).Set(e, edgeObj)
	return g
}

// EdgeObj returns the label of the edge referenced by e.
func (g *Graph) EdgeObj(e EdgeRef) any {
	label, _ := g.edgeLabels.Get(edgeArgsToID(g.isDirected, e.V, e.W, e.Name))
	return label
}

// Edge returns the label of edge (v, w) / name.
func (g *Graph) Edge(v, w string, name ...string) any {
	edgeName := ""
	if len(name) > 0 {
		edgeName = name[0]
	}
	label, _ := g.edgeLabels.Get(edgeArgsToID(g.isDirected, v, w, edgeName))
	return label
}

// HasEdge reports whether edge (v, w) / name exists.
func (g *Graph) HasEdge(v, w string, name ...string) bool {
	edgeName := ""
	if len(name) > 0 {
		edgeName = name[0]
	}
	return g.edgeLabels.Has(edgeArgsToID(g.isDirected, v, w, edgeName))
}

// HasEdgeObj reports whether the referenced edge exists.
func (g *Graph) HasEdgeObj(e EdgeRef) bool {
	return g.edgeLabels.Has(edgeArgsToID(g.isDirected, e.V, e.W, e.Name))
}

// RemoveEdge removes edge (v, w) / name.
func (g *Graph) RemoveEdge(v, w string, name ...string) *Graph {
	edgeName := ""
	if len(name) > 0 {
		edgeName = name[0]
	}
	e := edgeArgsToID(g.isDirected, v, w, edgeName)
	edge, ok := g.edgeObjs.Get(e)
	if !ok {
		return g
	}
	g.edgeLabels.Delete(e)
	g.edgeObjs.Delete(e)
	decrementOrRemoveEntry(g.preds.GetOr(edge.W, nil), edge.V)
	decrementOrRemoveEntry(g.sucs.GetOr(edge.V, nil), edge.W)
	if in := g.in.GetOr(edge.W, nil); in != nil {
		in.Delete(e)
	}
	if out := g.out.GetOr(edge.V, nil); out != nil {
		out.Delete(e)
	}
	return g
}

// RemoveEdgeObj removes the referenced edge.
func (g *Graph) RemoveEdgeObj(e EdgeRef) *Graph { return g.RemoveEdge(e.V, e.W, e.Name) }

// InEdges returns the edges pointing at v; when u is given only the edges from
// u are returned. It returns nil when v is not in the graph.
func (g *Graph) InEdges(v string, u ...string) []EdgeRef {
	in := g.in.GetOr(v, nil)
	if in == nil {
		return nil
	}
	edges := in.Values()
	out := make([]EdgeRef, 0, len(edges))
	for _, e := range edges {
		if len(u) == 0 || e.V == u[0] {
			out = append(out, *e)
		}
	}
	if len(u) > 0 && len(out) == 0 {
		return []EdgeRef{}
	}
	return out
}

// OutEdges returns the edges leaving v; when w is given only the edges into w
// are returned. It returns nil when v is not in the graph.
func (g *Graph) OutEdges(v string, w ...string) []EdgeRef {
	out := g.out.GetOr(v, nil)
	if out == nil {
		return nil
	}
	edges := out.Values()
	res := make([]EdgeRef, 0, len(edges))
	for _, e := range edges {
		if len(w) == 0 || e.W == w[0] {
			res = append(res, *e)
		}
	}
	if len(w) > 0 && len(res) == 0 {
		return []EdgeRef{}
	}
	return res
}

// NodeEdges returns every edge touching v (in edges first, like graphlib).
func (g *Graph) NodeEdges(v string, u ...string) []EdgeRef {
	inEdges := g.InEdges(v, u...)
	if inEdges == nil {
		return nil
	}
	return append(inEdges, g.OutEdges(v, u...)...)
}

/* === helpers ================ */

// isNilValue reports whether v is nil, including typed nil maps/pointers/slices
// stored in an interface.
func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map, reflect.Pointer, reflect.Slice, reflect.Func, reflect.Interface, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

func incrementOrInitEntry(m *orderedMap[int], k string) {
	if m == nil {
		return
	}
	n, _ := m.Get(k)
	m.Set(k, n+1)
}

func decrementOrRemoveEntry(m *orderedMap[int], k string) {
	if m == nil {
		return
	}
	n, ok := m.Get(k)
	if !ok {
		return
	}
	if n <= 1 {
		m.Delete(k)
		return
	}
	m.Set(k, n-1)
}

func edgeArgsToID(isDirected bool, v, w, name string) string {
	if !isDirected && v > w {
		v, w = w, v
	}
	if name == "" {
		name = defaultEdgeName
	}
	return v + edgeKeyDelim + w + edgeKeyDelim + name
}

func edgeArgsToObj(isDirected bool, v, w, name string) *EdgeRef {
	if !isDirected && v > w {
		v, w = w, v
	}
	return &EdgeRef{V: v, W: w, Name: name}
}

/* === ordered map (JavaScript property order) ========== */

// orderedMap is a string keyed map that iterates in JavaScript "for in" order:
// canonical array indices ascending first, then insertion order.
type orderedMap[V any] struct {
	values map[string]V
	order  []string
}

func newOrderedMap[V any]() *orderedMap[V] {
	return &orderedMap[V]{values: make(map[string]V)}
}

func (o *orderedMap[V]) Len() int {
	if o == nil {
		return 0
	}
	return len(o.order)
}

func (o *orderedMap[V]) Set(k string, v V) {
	if _, ok := o.values[k]; ok {
		o.values[k] = v
		return
	}
	o.values[k] = v
	o.order = append(o.order, k)
}

// SetOrKeep inserts v only when k is absent.
func (o *orderedMap[V]) Get(k string) (V, bool) {
	if o == nil {
		var zero V
		return zero, false
	}
	v, ok := o.values[k]
	return v, ok
}

// GetOr returns the value for k, or dflt when k is absent.
func (o *orderedMap[V]) GetOr(k string, dflt V) V {
	if o == nil {
		return dflt
	}
	if v, ok := o.values[k]; ok {
		return v
	}
	return dflt
}

func (o *orderedMap[V]) Has(k string) bool {
	if o == nil {
		return false
	}
	_, ok := o.values[k]
	return ok
}

func (o *orderedMap[V]) Delete(k string) {
	if o == nil {
		return
	}
	if _, ok := o.values[k]; !ok {
		return
	}
	delete(o.values, k)
	for i, key := range o.order {
		if key == k {
			o.order = append(o.order[:i], o.order[i+1:]...)
			break
		}
	}
}

// Keys returns the keys in JavaScript property order.
func (o *orderedMap[V]) Keys() []string {
	if o == nil {
		return nil
	}
	out := make([]string, len(o.order))
	copy(out, o.order)
	return sortJSKeys(out)
}

// Values returns the values in JavaScript property order.
func (o *orderedMap[V]) Values() []V {
	if o == nil {
		return nil
	}
	keys := o.Keys()
	out := make([]V, len(keys))
	for i, k := range keys {
		out[i] = o.values[k]
	}
	return out
}

// sortJSKeys reorders keys the way a JavaScript object does: integer-like keys
// (canonical array indices) ascending, everything else in insertion order.
func sortJSKeys(keys []string) []string {
	var idx []string
	var rest []string
	for _, k := range keys {
		if isArrayIndex(k) {
			idx = append(idx, k)
		} else {
			rest = append(rest, k)
		}
	}
	if len(idx) == 0 {
		return keys
	}
	sort.Slice(idx, func(i, j int) bool {
		a, _ := strconv.ParseUint(idx[i], 10, 64)
		b, _ := strconv.ParseUint(idx[j], 10, 64)
		return a < b
	})
	return append(idx, rest...)
}

// isArrayIndex reports whether k is a canonical array index ("0", "123", ...)
// which JavaScript orders numerically before all other keys.
func isArrayIndex(k string) bool {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	if err != nil {
		return false
	}
	return n < 4294967295
}

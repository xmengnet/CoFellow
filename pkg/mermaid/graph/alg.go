package graph

import "errors"

// This file ports the graphlib algorithms that dagre (and its tests) rely on:
// alg/dfs.js, alg/preorder.js, alg/postorder.js, alg/tarjan.js,
// alg/find-cycles.js, alg/topsort.js and alg/is-acyclic.js.

// DfsOrder selects pre-order or post-order traversal.
type DfsOrder int

const (
	// PreOrder visits a node before its successors.
	PreOrder DfsOrder = iota
	// PostOrder visits a node after its successors.
	PostOrder
)

// Dfs walks the graph from the given start nodes. It returns an error when a
// start node is not part of the graph (graphlib throws in that case).
func Dfs(g *Graph, vs []string, order DfsOrder) ([]string, error) {
	navigation := func(v string) []string {
		if g.IsDirected() {
			return g.Successors(v)
		}
		return g.Neighbors(v)
	}
	acc := make([]string, 0, g.NodeCount())
	visited := make(map[string]bool, g.NodeCount())
	var doDfs func(v string)
	doDfs = func(v string) {
		if visited[v] {
			return
		}
		visited[v] = true
		if order == PreOrder {
			acc = append(acc, v)
		}
		for _, w := range navigation(v) {
			doDfs(w)
		}
		if order == PostOrder {
			acc = append(acc, v)
		}
	}
	for _, v := range vs {
		if !g.HasNode(v) {
			return nil, errors.New("graph: graph does not have node: " + v)
		}
		doDfs(v)
	}
	return acc, nil
}

// Preorder returns the pre-order traversal of g starting at vs.
func Preorder(g *Graph, vs []string) ([]string, error) { return Dfs(g, vs, PreOrder) }

// Postorder returns the post-order traversal of g starting at vs.
func Postorder(g *Graph, vs []string) ([]string, error) { return Dfs(g, vs, PostOrder) }

// Tarjan returns the strongly connected components of g.
func Tarjan(g *Graph) [][]string {
	index := 0
	type entry struct {
		onStack bool
		lowlink int
		index   int
	}
	var stack []string
	visited := make(map[string]*entry, g.NodeCount())
	var results [][]string
	var dfs func(v string)
	dfs = func(v string) {
		e := &entry{onStack: true, lowlink: index, index: index}
		index++
		visited[v] = e
		stack = append(stack, v)
		for _, w := range g.Successors(v) {
			we, ok := visited[w]
			if !ok {
				dfs(w)
				if we2 := visited[w]; we2.lowlink < e.lowlink {
					e.lowlink = we2.lowlink
				}
			} else if we.onStack {
				if we.index < e.lowlink {
					e.lowlink = we.index
				}
			}
		}
		if e.lowlink == e.index {
			var cmpt []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				visited[w].onStack = false
				cmpt = append(cmpt, w)
				if v == w {
					break
				}
			}
			results = append(results, cmpt)
		}
	}
	for _, v := range g.Nodes() {
		if _, ok := visited[v]; !ok {
			dfs(v)
		}
	}
	return results
}

// FindCycles returns the strongly connected components that form a cycle.
func FindCycles(g *Graph) [][]string {
	var out [][]string
	for _, cmpt := range Tarjan(g) {
		if len(cmpt) > 1 || (len(cmpt) == 1 && g.HasEdge(cmpt[0], cmpt[0])) {
			out = append(out, cmpt)
		}
	}
	return out
}

// ErrCycle is returned by Topsort for cyclic graphs.
var ErrCycle = errors.New("graph: graph has at least one cycle")

// Topsort returns a topological ordering of g (graphlib's topsort).
func Topsort(g *Graph) ([]string, error) {
	visited := make(map[string]bool, g.NodeCount())
	onStack := make(map[string]bool, g.NodeCount())
	var results []string
	var visit func(node string) error
	visit = func(node string) error {
		if onStack[node] {
			return ErrCycle
		}
		if visited[node] {
			return nil
		}
		onStack[node] = true
		visited[node] = true
		for _, p := range g.Predecessors(node) {
			if err := visit(p); err != nil {
				return err
			}
		}
		delete(onStack, node)
		results = append(results, node)
		return nil
	}
	for _, v := range g.Sinks() {
		if err := visit(v); err != nil {
			return nil, err
		}
	}
	if len(visited) != g.NodeCount() {
		return nil, ErrCycle
	}
	return results, nil
}

// IsAcyclic reports whether g has no directed cycles.
func IsAcyclic(g *Graph) bool {
	_, err := Topsort(g)
	return err == nil
}

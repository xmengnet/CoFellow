package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/parent-dummy-chains.js.

// postorderNum is the low/lim pair computed by postorder().
type postorderNum struct {
	low int
	lim int
}

// parentDummyChains assigns the dummy nodes of normalized edges to the deepest
// subgraph that contains both endpoints, so that edge segments are laid out
// inside their cluster.
func parentDummyChains(g *graph.Graph) {
	nums := postorderNums(g)
	for _, v := range graphLabelOf(g).Strings("dummyChains") {
		node := nodeLabelOf(g, v)
		edgeObj, _ := node.Get("edgeObj")
		e, ok := edgeObj.(graph.EdgeRef)
		if !ok {
			continue
		}
		path, lca := findPath(g, nums, e.V, e.W)
		pathIdx := 0
		pathV := path[pathIdx]
		ascending := true
		for v != e.W {
			node = nodeLabelOf(g, v)
			if ascending {
				for pathIdx < len(path) && (path[pathIdx] != lca && nodeLabelOf(g, path[pathIdx]).Float("maxRank") < node.Float("rank")) {
					pathIdx++
				}
				if pathIdx < len(path) {
					pathV = path[pathIdx]
				}
				if pathV == lca {
					ascending = false
				}
			}
			if !ascending {
				for pathIdx < len(path)-1 && nodeLabelOf(g, path[pathIdx+1]).Float("minRank") <= node.Float("rank") {
					pathIdx++
				}
				pathV = path[pathIdx]
			}
			g.SetParent(v, pathV)
			succs := g.Successors(v)
			if len(succs) == 0 {
				break
			}
			v = succs[0]
		}
	}
}

func findPath(g *graph.Graph, nums map[string]postorderNum, v, w string) ([]string, string) {
	var vPath, wPath []string
	low := nums[v].low
	if nums[w].low < low {
		low = nums[w].low
	}
	lim := nums[v].lim
	if nums[w].lim > lim {
		lim = nums[w].lim
	}
	var lca string
	parent := v
	for {
		parent = g.Parent(parent)
		vPath = append(vPath, parent)
		if !(parent != "" && (nums[parent].low > low || lim > nums[parent].lim)) {
			break
		}
	}
	lca = parent
	parent = w
	for {
		parent = g.Parent(parent)
		// The upstream invariant says lca is an ancestor of w; guard the
		// walk anyway so a malformed parent chain cannot spin forever.
		if parent == "" || parent == lca {
			break
		}
		wPath = append(wPath, parent)
	}
	for i, j := 0, len(wPath)-1; i < j; i, j = i+1, j-1 {
		wPath[i], wPath[j] = wPath[j], wPath[i]
	}
	return append(vPath, wPath...), lca
}

// postorderNums numbers the nodes of the nesting tree.
func postorderNums(g *graph.Graph) map[string]postorderNum {
	result := map[string]postorderNum{}
	lim := 0
	var dfs func(v string)
	dfs = func(v string) {
		low := lim
		for _, child := range g.Children(v) {
			dfs(child)
		}
		result[v] = postorderNum{low: low, lim: lim}
		lim++
	}
	for _, v := range g.Children() {
		dfs(v)
	}
	return result
}

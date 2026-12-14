package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/order/sort-subgraph.js.

// sortSubgraph sorts the children of v and returns the flattened node order
// together with the barycenter of the block.
func sortSubgraph(g *graph.Graph, v string, cg *graph.Graph, biasRight bool) *sortResult {
	movable := g.Children(v)
	var bl, br string
	if raw := g.Node(v); raw != nil {
		if node, ok := raw.(Attributes); ok {
			bl = node.Str("borderLeft")
			br = node.Str("borderRight")
		}
	}
	subgraphs := map[string]*sortResult{}

	if bl != "" {
		filtered := make([]string, 0, len(movable))
		for _, w := range movable {
			if w != bl && w != br {
				filtered = append(filtered, w)
			}
		}
		movable = filtered
	}

	barycenters := barycenter(g, movable)
	for _, entry := range barycenters {
		if len(g.Children(entry.v)) > 0 {
			subgraphResult := sortSubgraph(g, entry.v, cg, biasRight)
			subgraphs[entry.v] = subgraphResult
			if subgraphResult.hasBarycenter {
				mergeBarycenters(entry, subgraphResult)
			}
		}
	}

	entries := resolveConflicts(barycenters, cg)
	expandSubgraphs(entries, subgraphs)
	result := sortEntries(entries, biasRight)

	if bl != "" {
		vs := make([]string, 0, len(result.vs)+2)
		vs = append(vs, bl)
		vs = append(vs, result.vs...)
		if br != "" {
			vs = append(vs, br)
		}
		result.vs = vs
		blPreds, brPreds := g.Predecessors(bl), g.Predecessors(br)
		if len(blPreds) > 0 && len(brPreds) > 0 {
			blPred := nodeLabelOf(g, blPreds[0])
			brPred := nodeLabelOf(g, brPreds[0])
			if !result.hasBarycenter {
				result.barycenter = 0
				result.hasBarycenter = true
				result.weight = 0
			}
			result.barycenter = (result.barycenter*result.weight + blPred.Float("order") + brPred.Float("order")) / (result.weight + 2)
			result.weight += 2
		}
	}
	return result
}

func expandSubgraphs(entries []*sortEntry, subgraphs map[string]*sortResult) {
	for _, entry := range entries {
		var vs []string
		for _, v := range entry.vs {
			if sub, ok := subgraphs[v]; ok {
				vs = append(vs, sub.vs...)
			} else {
				vs = append(vs, v)
			}
		}
		entry.vs = vs
	}
}

func mergeBarycenters(target *barycenterEntry, other *sortResult) {
	if target.hasBarycenter {
		target.barycenter = (target.barycenter*target.weight + other.barycenter*other.weight) / (target.weight + other.weight)
		target.weight += other.weight
	} else {
		target.barycenter = other.barycenter
		target.hasBarycenter = true
		target.weight = other.weight
	}
}

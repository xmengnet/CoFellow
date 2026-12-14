package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/order/barycenter.js.

// barycenterEntry is upstream's {v, barycenter?, weight?} object. hasBarycenter
// plays the role of "the property is defined".
type barycenterEntry struct {
	v             string
	barycenter    float64
	hasBarycenter bool
	weight        float64
}

// barycenter computes the weighted average order of the predecessors of every
// movable node.
func barycenter(g *graph.Graph, movable []string) []*barycenterEntry {
	entries := make([]*barycenterEntry, 0, len(movable))
	for _, v := range movable {
		inV := g.InEdges(v)
		if len(inV) == 0 {
			entries = append(entries, &barycenterEntry{v: v})
			continue
		}
		sum := 0.0
		weight := 0.0
		for _, e := range inV {
			edgeWeight := edgeLabel(g, e.V, e.W, e.Name).Float("weight")
			nodeU := nodeLabelOf(g, e.V)
			sum += edgeWeight * nodeU.Float("order")
			weight += edgeWeight
		}
		entries = append(entries, &barycenterEntry{
			v:             v,
			barycenter:    sum / weight,
			hasBarycenter: true,
			weight:        weight,
		})
	}
	return entries
}

package dagre

import "liyp.cc/cofellow/pkg/mermaid/graph"

// Ported from src/dagre/order/resolve-conflicts.js.

// resolveConflicts merges entries that the constraint graph forces into the
// same block, and returns the remaining entries in constraint order.
func resolveConflicts(entries []*barycenterEntry, cg *graph.Graph) []*sortEntry {
	mappedEntries := make(map[string]*sortEntry, len(entries))
	var order []string
	for i, entry := range entries {
		tmp := &sortEntry{
			indegree: 0,
			in:       nil,
			out:      nil,
			vs:       []string{entry.v},
			i:        i,
		}
		if entry.hasBarycenter {
			tmp.barycenter = entry.barycenter
			tmp.hasBarycenter = true
			tmp.weight = entry.weight
		}
		mappedEntries[entry.v] = tmp
		order = append(order, entry.v)
	}

	for _, e := range cg.Edges() {
		entryV, okV := mappedEntries[e.V]
		entryW, okW := mappedEntries[e.W]
		if okV && okW {
			entryW.indegree++
			entryV.out = append(entryV.out, entryW)
		}
	}

	// _.filter over the mapped entries object: JavaScript property order.
	var sourceSet []*sortEntry
	for _, key := range jsKeyOrder(order) {
		if entry := mappedEntries[key]; entry.indegree == 0 {
			sourceSet = append(sourceSet, entry)
		}
	}
	return doResolveConflicts(sourceSet)
}

func doResolveConflicts(sourceSet []*sortEntry) []*sortEntry {
	var entries []*sortEntry
	for len(sourceSet) > 0 {
		entry := sourceSet[len(sourceSet)-1]
		sourceSet = sourceSet[:len(sourceSet)-1]
		entries = append(entries, entry)

		// handleIn, applied to the reversed in list (upstream reverses in place).
		for i := len(entry.in) - 1; i >= 0; i-- {
			uEntry := entry.in[i]
			if uEntry.merged {
				continue
			}
			if !uEntry.hasBarycenter || !entry.hasBarycenter || uEntry.barycenter >= entry.barycenter {
				mergeEntries(entry, uEntry)
			}
		}
		// handleOut
		for _, wEntry := range entry.out {
			wEntry.in = append(wEntry.in, entry)
			wEntry.indegree--
			if wEntry.indegree == 0 {
				sourceSet = append(sourceSet, wEntry)
			}
		}
	}

	out := make([]*sortEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.merged {
			continue
		}
		// _.pick(entry, ['vs', 'i', 'barycenter', 'weight'])
		out = append(out, &sortEntry{
			vs:            entry.vs,
			i:             entry.i,
			barycenter:    entry.barycenter,
			hasBarycenter: entry.hasBarycenter,
			weight:        entry.weight,
		})
	}
	return out
}

func mergeEntries(target, source *sortEntry) {
	sum := 0.0
	weight := 0.0
	if truthyNumber(target.weight) {
		sum += target.barycenter * target.weight
		weight += target.weight
	}
	if truthyNumber(source.weight) {
		sum += source.barycenter * source.weight
		weight += source.weight
	}
	// source.vs.concat(target.vs)
	target.vs = append(append([]string{}, source.vs...), target.vs...)
	// Upstream assigns unconditionally: 0/0 becomes NaN, which then behaves as
	// "no real barycenter" but still exists as a property.
	target.barycenter = sum / weight
	target.hasBarycenter = true
	target.weight = weight
	if source.i < target.i {
		target.i = source.i
	}
	source.merged = true
}

package dagre

import "sort"

// Ported from src/dagre/order/sort.js.

// sortEntry is one entry of the conflict-resolution graph (upstream's object
// with vs/i/barycenter/weight plus the DFS bookkeeping fields).
type sortEntry struct {
	vs            []string
	i             int
	barycenter    float64
	hasBarycenter bool
	weight        float64
	indegree      int
	in            []*sortEntry
	out           []*sortEntry
	merged        bool
}

// sortResult is upstream's {vs, barycenter?, weight?}.
type sortResult struct {
	vs            []string
	barycenter    float64
	hasBarycenter bool
	weight        float64
}

// sortEntries sorts the entries by barycenter, keeping the unsortable ones at
// their original index. `biasRight` breaks ties to the right.
func sortEntries(entries []*sortEntry, biasRight bool) *sortResult {
	sortable, unsortable := partition(entries, func(entry *sortEntry) bool { return entry.hasBarycenter })
	sort.SliceStable(unsortable, func(i, j int) bool { return unsortable[i].i > unsortable[j].i })

	var vs [][]string
	sum := 0.0
	weight := 0.0
	vsIndex := 0

	sort.SliceStable(sortable, func(i, j int) bool { return compareWithBias(sortable[i], sortable[j], biasRight) < 0 })

	vsIndex = consumeUnsortable(&vs, &unsortable, vsIndex)
	for _, entry := range sortable {
		vsIndex += len(entry.vs)
		vs = append(vs, entry.vs)
		sum += entry.barycenter * entry.weight
		weight += entry.weight
		vsIndex = consumeUnsortable(&vs, &unsortable, vsIndex)
	}

	result := &sortResult{vs: flatten(vs)}
	if weight != 0 {
		result.barycenter = sum / weight
		result.hasBarycenter = true
		result.weight = weight
	}
	return result
}

func consumeUnsortable(vs *[][]string, unsortable *[]*sortEntry, index int) int {
	for len(*unsortable) > 0 && (*unsortable)[len(*unsortable)-1].i <= index {
		last := (*unsortable)[len(*unsortable)-1]
		*unsortable = (*unsortable)[:len(*unsortable)-1]
		*vs = append(*vs, last.vs)
		index++
	}
	return index
}

func compareWithBias(entryV, entryW *sortEntry, bias bool) int {
	if entryV.barycenter < entryW.barycenter {
		return -1
	} else if entryV.barycenter > entryW.barycenter {
		return 1
	}
	if !bias {
		return entryV.i - entryW.i
	}
	return entryW.i - entryV.i
}

// flatten concatenates groups of node ids.
func flatten(groups [][]string) []string {
	total := 0
	for _, g := range groups {
		total += len(g)
	}
	out := make([]string, 0, total)
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

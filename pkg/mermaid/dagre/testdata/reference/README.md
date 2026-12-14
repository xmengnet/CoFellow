# dagre-d3-es reference dumps

The JSON files in this directory are the *expected* layouts produced by the
JavaScript implementation we ported (`dagre-d3-es@7.0.14`, `src/dagre`), not by
the Go code. `layout_reference_test.go` rebuilds every case in Go, runs
`dagre.Layout` and requires every node centre, edge point and the drawing size
to match within **0.5 px**.

## How the files were produced

```sh
mkdir -p /tmp/dagre-ref && cd /tmp/dagre-ref
cp <repo>/pkg/mermaid/dagre/testdata/reference/package.json .
npm install                      # installs dagre-d3-es@7.0.14 (no other deps)
cp <repo>/pkg/mermaid/dagre/testdata/reference/dump.mjs .
node dump.mjs out
cp out/*.json <repo>/pkg/mermaid/dagre/testdata/reference/
```

`dump.mjs` builds each graph exactly like `layout_reference_test.go` does
(same node insertion order, same sizes, same edge labels), calls
`dagre.layout(g)` and writes:

```json
{ "case": "chain",
  "graph": { "width": 80, "height": 250 },
  "nodes": { "a": { "x": 40, "y": 20, "width": 60, "height": 40 } },
  "edges": [ { "v": "a", "w": "b", "name": "",
               "points": [ { "x": 40, "y": 40 }, ... ],
               "x": null, "y": null } ],
  "parents": {} }
```

Every case is created as `new Graph({ multigraph: true, compound: true })` with
`setGraph({ nodesep: 50, ranksep: 50, edgesep: 20 })` and a default edge label of
`{ weight: 1, minlen: 1, width: 0, height: 0, labelpos: 'r' }`, which is the
same shape the Go test helper `newRefGraph` uses.

## Cases

| case | what it pins down |
| --- | --- |
| `chain` | rank spacing with different node sizes |
| `diamond` | ordering + Brandes-Köpf balancing |
| `cycle` | DFS feedback arc set (back edge routing) |
| `multiedge` | parallel edges between the same nodes |
| `nested`, `nestedDeep` | compound graphs, border segments, subgraph boxes |
| `chainLR`, `chainBT`, `chainRL` | coordinate system adjustment |
| `edgeLabel` | long edge with an edge label (`minlen: 2` dummy label node) |
| `selfLoop` | self-edge reinsertion and routing |
| `diamondAlignUL` | `align: UL` |
| `twoComponents` | disconnected components |
| `cycleGreedy` | `acyclicer: greedy` |
| `fan`, `long` | larger ordering/ranking stress cases |
| `login`, `loginLabelled` | regression: long edge B->C + cross edge F->C + back edge G->E |

## Results

All 18 cases match dagre-d3-es **bit for bit**: the worst measured delta across
every node centre, every edge point and the drawing size is `0.000000 px`
(`TestLayout_ReferenceMaxDelta` prints it; the assertion tolerance stays 0.5 px
so small refactors cannot drift silently). Node order, edge order and the
`parents` map of the dumps all match as well.

Two upstream quirks the comparison locked in:

1. `makeSpaceForEdgeLabels` compares the rankdir case-sensitively against
   `"TB"`/`"BT"`, so dagre's own default `'tb'` puts the edge-label offset on
   the *height* while `'TB'` puts it on the width. The reference dumps use the
   default `'tb'` (no `rankdir` in the graph label) and the port reproduces it.
2. `removeEmptyRanks` multiplies by `nodeRankFactor == 1` for flat graphs, i.e.
   it does **not** compact the empty ranks that the doubled `minlen` creates.
   The y coordinates in `chain` (and the 20 px gaps in `loginLabelled`) depend
   on that.

## Known gap

One randomised topology does **not** match: a graph whose only edges are self
loops while its nodes live in two clusters (`selfLoopsClusters` in the random
sweep, kept as `refSelfLoopsClusters` in `layout_reference_test.go`). Every
layering ties on the crossing count there, and upstream keeps the two cluster
blocks in the mirrored order. The geometry stays sane (same ranks, no overlaps,
self loops routed), so `TestLayout_SelfLoopsWithClusters` only asserts the
structural invariants. Graphs with at least one real edge — including the
`nested`/`nestedDeep` cluster cases and every other random case (59 of 60) —
match bit for bit.

The `login` case is the regression the flow renderer hit (C and G collapsed onto
the same coordinate, B->C degenerated into a straight vertical line). It is
covered twice: by the JSON comparison here and by
`TestLayout_LoginFlowRegression`, which asserts the structural properties
(same rank but distinct x, routed polyline, no overlaps).

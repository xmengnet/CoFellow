// Reference dump for the CoFellow dagre port.
//
// Usage:
//   cd /tmp/dagre-ref && npm i dagre-d3-es@7.0.14
//   node dump.mjs [outdir]
//
// It builds the same graphs as pkg/mermaid/dagre/layout_reference_test.go and
// writes one JSON file per case with node centres, edge points and the graph
// size. The Go test compares its own layout against those files (0.5px).
import { layout } from 'dagre-d3-es/src/dagre/index.js';
import { Graph } from 'dagre-d3-es/src/graphlib/index.js';
import { mkdirSync, writeFileSync } from 'node:fs';

const outdir = process.argv[2] ?? '/tmp/dagre-ref/out';
mkdirSync(outdir, { recursive: true });

function newNode(g, id, width, height) {
  g.setNode(id, { width, height });
}

const cases = {
  // A -> B -> C with two different node sizes.
  chain(g) {
    newNode(g, 'a', 60, 40);
    newNode(g, 'b', 80, 50);
    newNode(g, 'c', 40, 60);
    g.setEdge('a', 'b');
    g.setEdge('b', 'c');
  },
  // A -> B, A -> C, B -> D, C -> D
  diamond(g) {
    for (const v of ['a', 'b', 'c', 'd']) newNode(g, v, 50, 40);
    g.setEdge('a', 'b');
    g.setEdge('a', 'c');
    g.setEdge('b', 'd');
    g.setEdge('c', 'd');
  },
  // A -> B -> C -> A
  cycle(g) {
    for (const v of ['a', 'b', 'c']) newNode(g, v, 50, 40);
    g.setEdge('a', 'b');
    g.setEdge('b', 'c');
    g.setEdge('c', 'a');
  },
  // Two parallel edges between a and b.
  multiedge(g) {
    newNode(g, 'a', 50, 40);
    newNode(g, 'b', 50, 40);
    g.setEdge('a', 'b', { width: 0, height: 0 }, 'one');
    g.setEdge('a', 'b', { width: 0, height: 0 }, 'two');
  },
  // Nested subgraphs: a, b in sg1; c in sg2; both feed c.
  nested(g) {
    newNode(g, 'a', 50, 40);
    newNode(g, 'b', 50, 40);
    newNode(g, 'c', 50, 40);
    g.setNode('sg1', {});
    g.setNode('sg2', {});
    g.setParent('a', 'sg1');
    g.setParent('b', 'sg1');
    g.setParent('c', 'sg2');
    g.setEdge('a', 'c');
    g.setEdge('b', 'c');
  },
  // Deeply nested subgraphs: a in sg1 in outer, b in sg2 in outer.
  nestedDeep(g) {
    newNode(g, 'a', 50, 40);
    newNode(g, 'b', 50, 40);
    newNode(g, 'c', 50, 40);
    g.setNode('sg1', {});
    g.setNode('sg2', {});
    g.setParent('a', 'sg1');
    g.setParent('b', 'sg1');
    g.setParent('sg1', 'outer');
    g.setParent('c', 'sg2');
    g.setParent('sg2', 'outer');
    g.setEdge('a', 'c');
    g.setEdge('b', 'c');
  },
  // Chain laid out left to right.
  chainLR(g) {
    g.setGraph({ rankdir: 'LR' });
    newNode(g, 'a', 60, 40);
    newNode(g, 'b', 80, 50);
    newNode(g, 'c', 40, 60);
    g.setEdge('a', 'b');
    g.setEdge('b', 'c');
  },
  // Chain laid out bottom to top.
  chainBT(g) {
    g.setGraph({ rankdir: 'BT' });
    newNode(g, 'a', 60, 40);
    newNode(g, 'b', 80, 50);
    newNode(g, 'c', 40, 60);
    g.setEdge('a', 'b');
    g.setEdge('b', 'c');
  },
  // Chain laid out right to left.
  chainRL(g) {
    g.setGraph({ rankdir: 'RL' });
    newNode(g, 'a', 60, 40);
    newNode(g, 'b', 80, 50);
    newNode(g, 'c', 40, 60);
    g.setEdge('a', 'b');
    g.setEdge('b', 'c');
  },
  // Long edge with a label, forcing a label dummy node.
  edgeLabel(g) {
    newNode(g, 'a', 50, 40);
    newNode(g, 'b', 50, 40);
    g.setEdge('a', 'b', { width: 60, height: 20, labelpos: 'c', minlen: 2 });
  },
  // Self loop plus a normal edge.
  selfLoop(g) {
    newNode(g, 'a', 100, 60);
    newNode(g, 'b', 60, 40);
    g.setEdge('a', 'a', { width: 40, height: 20 });
    g.setEdge('a', 'b');
  },
  // Diamond with explicit alignment.
  diamondAlignUL(g) {
    g.setGraph({ align: 'UL' });
    for (const v of ['a', 'b', 'c', 'd']) newNode(g, v, 50, 40);
    g.setEdge('a', 'b');
    g.setEdge('a', 'c');
    g.setEdge('b', 'd');
    g.setEdge('c', 'd');
  },
  // Two disconnected components of different heights.
  twoComponents(g) {
    newNode(g, 'a', 50, 40);
    newNode(g, 'b', 50, 40);
    newNode(g, 'c', 80, 90);
    newNode(g, 'd', 80, 90);
    g.setEdge('a', 'b');
    g.setEdge('c', 'd');
  },
  // Cycle broken with the greedy feedback arc set.
  cycleGreedy(g) {
    g.setGraph({ acyclicer: 'greedy' });
    for (const v of ['a', 'b', 'c', 'd']) newNode(g, v, 50, 40);
    g.setEdge('a', 'b');
    g.setEdge('b', 'c');
    g.setEdge('c', 'd');
    g.setEdge('d', 'a', { weight: 1 });
  },
  // Cross-shaped graph that needs ordering work.
  fan(g) {
    newNode(g, 'root', 50, 40);
    for (let i = 0; i < 5; i++) {
      newNode(g, 'l' + i, 40, 30);
      newNode(g, 'r' + i, 40, 30);
      g.setEdge('root', 'l' + i);
      g.setEdge('l' + i, 'r' + (4 - i));
    }
  },
  // Long chain: exercises network simplex with many tight edges.
  long(g) {
    g.setGraph({ nodesep: 30, ranksep: 30, edgesep: 10 });
    for (let i = 0; i < 8; i++) newNode(g, 'n' + i, 40 + (i % 3) * 10, 30);
    for (let i = 0; i < 7; i++) g.setEdge('n' + i, 'n' + (i + 1));
    g.setEdge('n0', 'n4');
    g.setEdge('n2', 'n6', { minlen: 1 });
  },
};

function dump(name, build) {
  const g = new Graph({ multigraph: true, compound: true });
  g.setGraph({ nodesep: 50, ranksep: 50, edgesep: 20 });
  g.setDefaultEdgeLabel(() => ({ weight: 1, minlen: 1, width: 0, height: 0, labelpos: 'r' }));
  build(g);
  // Subgraphs that were only created implicitly by setParent still need a label
  // for dagre to write their bounding box back (mermaid always sets one).
  for (const v of g.nodes()) if (g.children(v).length && g.node(v) === undefined) g.setNode(v, {});
  layout(g);
  const result = {
    case: name,
    graph: { width: g.graph().width, height: g.graph().height },
    nodes: {},
    edges: [],
    parents: {},
  };
  for (const v of g.nodes()) {
    const n = g.node(v);
    if (g.children(v).length) {
      result.nodes[v] = { x: n.x, y: n.y, width: n.width, height: n.height, cluster: true };
      continue;
    }
    result.nodes[v] = { x: n.x, y: n.y, width: n.width, height: n.height };
    const p = g.parent(v);
    if (p) result.parents[v] = p;
  }
  for (const e of g.edges()) {
    const label = g.edge(e);
    result.edges.push({
      v: e.v,
      w: e.w,
      name: e.name ?? '',
      points: (label.points ?? []).map((p) => ({ x: p.x, y: p.y })),
      x: label.x,
      y: label.y,
    });
  }
  writeFileSync(`${outdir}/${name}.json`, JSON.stringify(result, null, 1) + '\n');
  console.log(`${name}: ${Object.keys(result.nodes).length} nodes, ${result.edges.length} edges`);
}

for (const [name, build] of Object.entries(cases)) dump(name, build);

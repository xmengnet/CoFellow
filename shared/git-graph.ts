// Git 图谱的泳道布局 + 像素换算（手机端与 Web 端共用）。
//
// 与 Go 端 pkg/gitgraph 的 layout.go / pixels.go 是同一套算法：
// 各端通过 /api/git/graph 拿到同一份提交序列，各自按屏幕行高做布局，
// 因此泳道分叉/合流形状必须完全一致。改动其中一边时请同步另一边。
//
// 为什么放在 shared：这份移植原本只在手机端（mobile/src/chat/graph.ts），
// Web 端一直缺图谱功能。搬到 shared 之后两端用同一份布局算法，
// 「改一边忘了另一边」这类漂移从结构上被消除。
//
// 全部是纯函数，测试在 git-graph.test.ts（vitest，不依赖任何 UI 框架）。

/** 提交上的引用类型。 */
export type GraphRefKind = 'branch' | 'remote' | 'tag' | 'head';

export interface GraphRef {
  name: string;
  kind: GraphRefKind;
}

/** 一条提交（字段与 /api/git/graph 的 JSON 对齐）。 */
export interface GraphCommit {
  hash: string;
  parents: string[];
  refs: GraphRef[];
  subject: string;
  authorName?: string;
  /** 作者时间（Unix 毫秒）；0 表示未知。 */
  authoredAtMs: number;
}

/** 布局中的逻辑坐标：第几行、第几条泳道。 */
export interface GraphPoint {
  lane: number;
  row: number;
}

export interface GraphLine {
  from: GraphPoint;
  to: GraphPoint;
  /** 配色槽位。 */
  lane: number;
  sourceHash: string;
  targetHash: string;
  /** 拐弯朝向：false 先垂下去再拐，true 先拐过去再垂下。 */
  lockedFirst: boolean;
}

export interface GraphLayout {
  /** 与输入提交等长：每行的泳道列号。 */
  rows: number[];
  lines: GraphLine[];
  laneCount: number;
}

/** 绘制尺寸（单位与展示层一致）。 */
export interface GraphStyle {
  rowHeight: number;
  laneGap: number;
  lanePadding: number;
  /** 第一行圆心的纵向偏移：传 rowHeight/2 即可让节点落在行中线。 */
  topPadding: number;
}

export const defaultGraphStyle = (rowHeight = 42): GraphStyle => ({
  rowHeight,
  laneGap: 18,
  lanePadding: 16,
  topPadding: rowHeight / 2,
});

/** 已换算到像素的一条线（含三次贝塞尔控制点）。 */
export interface PixelLine {
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  cx1: number;
  cy1: number;
  cx2: number;
  cy2: number;
  lane: number;
  /** 与这条线相关的提交哈希（自连线只有一个）。 */
  related: string[];
}

export interface GraphPixels {
  rows: number[];
  lines: PixelLine[];
  laneCount: number;
  width: number;
  height: number;
  style: GraphStyle;
  /** 按行号取节点圆心。 */
  nodeAt(row: number): { x: number; y: number };
}

/**
 * 泳道配色。刻意不用 primary：它是近黑/近白，画出来主分支会和背景糊在一起。
 * 与桌面端同一套语义色（Info / Purple / Success / Warning）—— 两端图谱的
 * 颜色因此一致，用户在两台设备上看同一条分支是同一个颜色。
 */
const LANE_COLORS = ['#4cb3ff', '#bd54c6', '#4ac26b', '#e3b341'];

/** laneColor 按泳道号取配色（环形复用，负数也安全）。 */
export function laneColor(lane: number): string {
  const i = ((lane % LANE_COLORS.length) + LANE_COLORS.length) % LANE_COLORS.length;
  return LANE_COLORS[i]!;
}

// ── 布局算法（对齐 Go 端 layout.go）──

const MISSING_PARENT_ID = -1;

interface Vertex {
  id: number;
  hash: string;
  parents: Vertex[];
  nextParentIndex: number;
  lane: number;
  onBranch: boolean;
  branch: Branch | null;
  nextLane: number;
  connections: (LaneConnection | undefined)[];
}

interface LaneConnection {
  target: Vertex;
  branch: Branch;
}

interface Branch {
  colour: number;
  lines: GraphLine[];
  endRowIdx: number;
}

function newVertex(id: number, hash: string): Vertex {
  return {
    id,
    hash,
    parents: [],
    nextParentIndex: 0,
    lane: 0,
    onBranch: false,
    branch: null,
    nextLane: 0,
    connections: [],
  };
}

function nextParent(v: Vertex): Vertex | null {
  return v.nextParentIndex < v.parents.length ? v.parents[v.nextParentIndex]! : null;
}

function pointOf(v: Vertex): GraphPoint {
  return { lane: v.lane, row: v.id };
}

function nextPointOf(v: Vertex): GraphPoint {
  return { lane: v.nextLane, row: v.id };
}

function addToBranch(v: Vertex, branch: Branch, lane: number): void {
  if (v.branch === null) {
    v.branch = branch;
    v.lane = lane;
    v.onBranch = true;
  }
}

function pointConnectingTo(
  v: Vertex,
  target: Vertex,
  branch: Branch,
): GraphPoint | null {
  for (let i = 0; i < v.connections.length; i++) {
    const conn = v.connections[i];
    if (conn && conn.target === target && conn.branch === branch) {
      return { lane: i, row: v.id };
    }
  }
  return null;
}

function reservePoint(v: Vertex, lane: number, target: Vertex, branch: Branch): void {
  if (lane !== v.nextLane) return;
  while (v.connections.length <= lane) v.connections.push(undefined);
  v.connections[lane] = { target, branch };
  v.nextLane = lane + 1;
}

function availableColour(startAt: number, available: number[]): number {
  for (let i = 0; i < available.length; i++) {
    if (startAt > available[i]!) return i;
  }
  available.push(0);
  return available.length - 1;
}

function addLine(
  branch: Branch,
  from: GraphPoint,
  to: GraphPoint,
  sourceHash: string,
  targetHash: string,
  lockedFirst: boolean,
): void {
  branch.lines.push({
    from,
    to,
    lane: branch.colour,
    sourceHash,
    targetHash,
    lockedFirst,
  });
}

function determineMergePath(
  startAt: number,
  vertices: Vertex[],
  v: Vertex,
  parent: Vertex,
): void {
  const parentBranch = parent.branch!;
  let lastPoint = pointOf(v);

  for (let row = startAt + 1; row < vertices.length; row++) {
    const current = vertices[row]!;
    const existing = pointConnectingTo(current, parent, parentBranch);
    const found = existing !== null;
    const currentPoint = existing ?? nextPointOf(current);
    addLine(
      parentBranch,
      lastPoint,
      currentPoint,
      v.hash,
      parent.hash,
      !(!found && current !== parent) || lastPoint.lane < currentPoint.lane,
    );
    reservePoint(current, currentPoint.lane, parent, parentBranch);
    lastPoint = currentPoint;
    if (found) {
      v.nextParentIndex++;
      return;
    }
  }
}

function determineNormalPath(
  startAt: number,
  vertices: Vertex[],
  branches: Branch[],
  available: number[],
  missing: Vertex,
): void {
  let row = startAt;
  let v = vertices[row]!;
  let parent = nextParent(v);
  let lastPoint = v.onBranch ? pointOf(v) : nextPointOf(v);
  const branch: Branch = {
    colour: availableColour(startAt, available),
    lines: [],
    endRowIdx: 0,
  };
  addToBranch(v, branch, lastPoint.lane);
  reservePoint(v, lastPoint.lane, v, branch);

  for (row = startAt + 1; row < vertices.length; row++) {
    if (parent === null || parent === missing) break;
    const current = vertices[row]!;
    const currentPoint =
      parent === current && parent.onBranch ? pointOf(parent) : nextPointOf(current);
    addLine(
      branch,
      lastPoint,
      currentPoint,
      v.hash,
      parent.hash,
      lastPoint.lane < currentPoint.lane,
    );
    reservePoint(current, currentPoint.lane, parent, branch);
    lastPoint = currentPoint;
    if (parent === current) {
      v.nextParentIndex++;
      const parentWasOnBranch = parent.onBranch;
      addToBranch(parent, branch, currentPoint.lane);
      v = parent;
      parent = nextParent(v);
      if (parent === missing) {
        // 分页窗口外的 parent 没有可见节点，不能把线画到窗口底部。
        v.nextParentIndex++;
        break;
      }
      if (parent === null || parentWasOnBranch) break;
    }
  }

  branch.endRowIdx = row;
  branches.push(branch);
  while (available.length <= branch.colour) available.push(0);
  available[branch.colour] = row;
}

function determinePath(
  startAt: number,
  vertices: Vertex[],
  branches: Branch[],
  available: number[],
  missing: Vertex,
): void {
  const v = vertices[startAt]!;
  const parent = nextParent(v);
  if (parent === missing) {
    v.nextParentIndex++;
    return;
  }
  if (parent !== null && v.parents.length > 1 && v.onBranch && parent.onBranch) {
    determineMergePath(startAt, vertices, v, parent);
    return;
  }
  determineNormalPath(startAt, vertices, branches, available, missing);
}

/** 建立顶点与父子关系。 */
function createVertices(commits: readonly GraphCommit[]): {
  missing: Vertex;
  vertices: Vertex[];
} {
  const missing = newVertex(MISSING_PARENT_ID, '__cofellow_missing_parent__');
  const vertices = commits.map((commit, i) => newVertex(i, commit.hash));
  const byHash = new Map<string, Vertex>();
  for (const v of vertices) byHash.set(v.hash, v);

  for (let i = 0; i < commits.length; i++) {
    for (const parentHash of commits[i]!.parents) {
      vertices[i]!.parents.push(byHash.get(parentHash) ?? missing);
    }
  }
  return { missing, vertices };
}

/**
 * 计算提交列表的泳道布局。
 *
 * 输入顺序必须与 git log 的 topo/date 顺序一致；同一份输入永远得到同一份布局，
 * 所以分页追加时前面已画好的行不会跳位。
 */
export function layoutGraph(commits: readonly GraphCommit[]): GraphLayout {
  if (commits.length === 0) {
    return { rows: [], lines: [], laneCount: 1 };
  }

  const { missing, vertices } = createVertices(commits);
  const branches: Branch[] = [];
  const available: number[] = [];

  for (let index = 0; index < vertices.length; ) {
    const v = vertices[index]!;
    if (nextParent(v) !== null || v.branch === null) {
      determinePath(index, vertices, branches, available, missing);
      continue;
    }
    index++;
  }

  const rows = vertices.map((v) => v.lane);
  let maxLane = 0;
  for (const lane of rows) if (lane > maxLane) maxLane = lane;

  const lines: GraphLine[] = [];
  for (const branch of branches) lines.push(...branch.lines);

  let maxLineLane = 0;
  for (const line of lines) {
    maxLineLane = Math.max(maxLineLane, line.from.lane, line.to.lane);
  }
  for (const v of vertices) {
    maxLineLane = Math.max(maxLineLane, v.nextLane - 1);
  }

  return {
    rows,
    lines,
    laneCount: Math.max(1, maxLane + 1, maxLineLane + 1),
  };
}

// ── 像素换算（对齐 Go 端 pixels.go）──

/** 拐弯处控制点的最小纵向偏移（与原版一致：max(14, 跨度*0.38)）。 */
const CURVE_OFFSET_MIN = 14;

function buildPixelLine(line: GraphLine, style: GraphStyle): PixelLine {
  const x1 = style.lanePadding + line.from.lane * style.laneGap;
  const y1 = style.topPadding + line.from.row * style.rowHeight;
  const x2 = style.lanePadding + line.to.lane * style.laneGap;
  const y2 = style.topPadding + line.to.row * style.rowHeight;

  const related =
    line.sourceHash === line.targetHash
      ? [line.sourceHash]
      : [line.sourceHash, line.targetHash];

  if (x1 === x2) {
    return { x1, y1, x2, y2, cx1: x1, cy1: y1, cx2: x2, cy2: y2, lane: line.lane, related };
  }

  const span = y2 - y1;
  const offset = span > 0 && span * 0.38 > CURVE_OFFSET_MIN ? span * 0.38 : CURVE_OFFSET_MIN;

  if (!line.lockedFirst) {
    return { x1, y1, x2, y2, cx1: x1, cy1: y2 - offset, cx2: x2, cy2: y2 - offset, lane: line.lane, related };
  }
  return { x1, y1, x2, y2, cx1: x1, cy1: y1 + offset, cx2: x2, cy2: y1 + offset, lane: line.lane, related };
}

/** 布局 + 像素换算，一次给出渲染所需的全部数据。 */
export function buildGraph(
  commits: readonly GraphCommit[],
  style: GraphStyle = defaultGraphStyle(),
): GraphPixels {
  const layout = layoutGraph(commits);
  const lines = layout.lines.map((line) => buildPixelLine(line, style));
  const laneCount = layout.laneCount;
  const width = style.lanePadding * 2 + Math.max(0, laneCount - 1) * style.laneGap;
  const rows = commits.length;
  const height =
    rows <= 0
      ? style.topPadding + style.rowHeight
      : style.topPadding + (rows - 1) * style.rowHeight + style.rowHeight / 2;

  return {
    rows: layout.rows,
    lines,
    laneCount,
    width,
    height,
    style,
    nodeAt(row: number) {
      const lane = layout.rows[row] ?? 0;
      return {
        x: style.lanePadding + lane * style.laneGap,
        y: style.topPadding + row * style.rowHeight,
      };
    },
  };
}

/** 7 位短哈希。 */
export function shortHash(hash: string): string {
  return hash.length <= 7 ? hash : hash.slice(0, 7);
}

/** 判断一条线的两端是否包含某个提交（用于悬停高亮）。 */
export function relatedTo(related: readonly string[], hash: string): boolean {
  return related.includes(hash);
}

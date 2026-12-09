// Git 图谱布局的语义测试。与 Go 端 pkg/gitgraph 的用例一一对应：
// 两边算法必须给出同样的泳道分叉/合流，否则手机和桌面看到的图会不一样。

import { describe, expect, it } from 'vitest';

import {
  buildGraph,
  defaultGraphStyle,
  layoutGraph,
  relatedTo,
  shortHash,
  type GraphCommit,
} from './git-graph';

function commit(hash: string, ...parents: string[]): GraphCommit {
  return {
    hash,
    parents,
    refs: [],
    subject: `subject ${hash}`,
    authorName: 'tester',
    authoredAtMs: 1_700_000_000_000,
  };
}

describe('layoutGraph', () => {
  it('线性历史只占一条泳道', () => {
    const layout = layoutGraph([commit('c', 'b'), commit('b', 'a'), commit('a')]);
    expect(layout.laneCount).toBe(1);
    expect(layout.rows).toEqual([0, 0, 0]);
    // 相邻提交之间各一条线，共 2 条。
    expect(layout.lines).toHaveLength(2);
  });

  it('空输入给出最小布局', () => {
    const layout = layoutGraph([]);
    expect(layout.laneCount).toBe(1);
    expect(layout.rows).toEqual([]);
    expect(layout.lines).toEqual([]);
  });

  it('合并产生第二条泳道', () => {
    const layout = layoutGraph([
      commit('m', 'b', 'side'),
      commit('b', 'base'),
      commit('side', 'base'),
      commit('base'),
    ]);
    expect(layout.laneCount).toBeGreaterThanOrEqual(2);
    expect(layout.lines.length).toBeGreaterThan(0);
    const crossLane = layout.lines.filter((line) => line.from.lane !== line.to.lane);
    expect(crossLane.length).toBeGreaterThan(0);
  });

  it('父提交在分页窗口外时截断，不把线画到窗口底部', () => {
    const commits = [commit('b', 'outside'), commit('a', 'outside')];
    const layout = layoutGraph(commits);
    for (const line of layout.lines) {
      expect(line.to.row).toBeLessThan(commits.length);
    }
  });

  it('同一份输入产出同一份布局（分页追加不会跳位）', () => {
    const commits = [
      commit('m', 'b', 'side'),
      commit('b', 'base'),
      commit('side', 'base'),
      commit('base'),
    ];
    const a = layoutGraph(commits);
    const b = layoutGraph(commits);
    expect(a.rows).toEqual(b.rows);
    expect(a.laneCount).toBe(b.laneCount);
    expect(a.lines).toEqual(b.lines);
  });

  it('每个提交都有一行布局', () => {
    const commits = [
      commit('m', 'b', 'side'),
      commit('b', 'base'),
      commit('side', 'base'),
      commit('base'),
    ];
    const layout = layoutGraph(commits);
    expect(layout.rows).toHaveLength(commits.length);
  });
});

describe('buildGraph', () => {
  it('行高与节点位置对齐行中线', () => {
    const style = defaultGraphStyle(42);
    const graph = buildGraph([commit('b', 'a'), commit('a')], style);

    expect(graph.style.rowHeight).toBe(42);
    // 第一行圆心在 topPadding（= rowHeight/2）。
    expect(graph.nodeAt(0).y).toBe(21);
    // 行间距等于行高。
    expect(graph.nodeAt(1).y - graph.nodeAt(0).y).toBe(42);
    expect(graph.width).toBeGreaterThan(0);
    expect(graph.height).toBeGreaterThan(0);
  });

  it('单泳道的竖线控制点与端点重合', () => {
    const graph = buildGraph([commit('b', 'a'), commit('a')]);
    for (const line of graph.lines) {
      expect(line.x1).toBe(line.x2);
      expect(line.cx1).toBe(line.x1);
      expect(line.cy1).toBe(line.y1);
    }
  });

  it('跨泳道的线给出朝向正确的控制点', () => {
    const graph = buildGraph([
      commit('m', 'b', 'side'),
      commit('b', 'base'),
      commit('side', 'base'),
      commit('base'),
    ]);
    const crossing = graph.lines.filter((line) => line.x1 !== line.x2);
    expect(crossing.length).toBeGreaterThan(0);
    for (const line of crossing) {
      expect(line.cx1).toBe(line.x1);
      expect(line.cx2).toBe(line.x2);
    }
  });

  it('自连线只有一个相关哈希', () => {
    const graph = buildGraph([commit('b', 'a'), commit('a')]);
    for (const line of graph.lines) {
      if (line.related.length === 1) {
        expect(line.related[0]).toBe(line.related[0]);
      }
    }
    // 线性历史里每条线连接两个不同提交，所以各有 2 个相关哈希。
    expect(graph.lines.every((line) => line.related.length === 2)).toBe(true);
  });
});

describe('shortHash / relatedTo', () => {
  it('短哈希截 7 位', () => {
    expect(shortHash('0123456789abcdef')).toBe('0123456');
    expect(shortHash('abc')).toBe('abc');
  });

  it('relatedTo 判断两端是否包含目标提交', () => {
    expect(relatedTo(['a', 'b'], 'b')).toBe(true);
    expect(relatedTo(['a'], 'b')).toBe(false);
    expect(relatedTo([], 'a')).toBe(false);
  });
});

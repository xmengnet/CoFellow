// 分组逻辑的回归测试：这些都是「看着简单、写错很难发现」的规则。

import { describe, expect, it } from 'vitest';

import type { ProjectItem, SessionMeta } from '../api/types';
import { buildRows, GROUP_PAGE_SIZE, groupSessions, sessionActivitySignature, sessionRowStatus, UNGROUPED_ID } from './sessions';

const projects: ProjectItem[] = [
  { id: 'p1', name: 'CoFellow' },
  { id: 'p2', name: 'ZCode' },
  { id: 'p3', name: 'Aur' },
];

function meta(id: string, projectId?: string, extra: Partial<SessionMeta> = {}): SessionMeta {
  return {
    id,
    title: id,
    projectId,
    messageCount: 1,
    updatedAt: '2026-11-29T10:00:00Z',
    ...extra,
  };
}

describe('groupSessions', () => {
  it('项目在前（按项目列表顺序），未归类垫底，空项目保留', () => {
    const sessions = [meta('a', 'p3'), meta('b', 'p1'), meta('loose')];
    const groups = groupSessions(sessions, projects);
    expect(groups.map((g) => g.id)).toEqual(['p1', 'p2', 'p3', UNGROUPED_ID]);
    expect(groups.find((g) => g.id === 'p2')?.sessions).toEqual([]);
    // 「独立任务」与项目同级但不是项目：渲染不给文件夹图标，折叠全部也不含它。
    expect(groups.find((g) => g.id === UNGROUPED_ID)?.project).toBe(false);
    expect(groups.find((g) => g.id === 'p1')?.project).toBe(true);
  });

  it('组内非运行会话按完成时间倒序', () => {
    const sessions = [
      meta('old', 'p1', { updatedAt: '2026-11-29T09:00:00Z' }),
      meta('new', 'p1', { updatedAt: '2026-11-29T11:00:00Z' }),
    ];
    const groups = groupSessions(sessions, projects);
    expect(groups.find((g) => g.id === 'p1')?.sessions.map((s) => s.id)).toEqual(['new', 'old']);
  });

  it('运行中会话置顶且按创建时间稳定，工具调用刷新 updatedAt 不换位', () => {
    const sessions = [
      meta('done', 'p1', { updatedAt: '2026-11-29T12:00:00Z' }),
      meta('run-old', 'p1', {
        running: true,
        createdAt: '2026-11-29T08:00:00Z',
        updatedAt: '2026-11-29T11:00:00Z',
      }),
      meta('run-new', 'p1', {
        running: true,
        createdAt: '2026-11-29T09:00:00Z',
        updatedAt: '2026-11-29T10:00:00Z',
      }),
    ];
    const groups = groupSessions(sessions, projects);
    expect(groups.find((g) => g.id === 'p1')?.sessions.map((s) => s.id)).toEqual([
      'run-new',
      'run-old',
      'done',
    ]);
    // 模拟 run-old 的工具调用刷新 updatedAt：顺序必须不变。
    sessions[1].updatedAt = '2026-11-29T13:00:00Z';
    const after = groupSessions(sessions, projects);
    expect(after.find((g) => g.id === 'p1')?.sessions.map((s) => s.id)).toEqual([
      'run-new',
      'run-old',
      'done',
    ]);
  });

  it('会话引用了已不存在的项目：单独成组，不丢', () => {
    const groups = groupSessions([meta('x', 'gone')], projects);
    const gone = groups.find((g) => g.id === 'gone');
    expect(gone?.sessions).toHaveLength(1);
  });

  it('筛选时隐藏空项目', () => {
    const groups = groupSessions([meta('a', 'p1', { unread: true })], projects, { unreadOnly: true });
    expect(groups.map((g) => g.id)).toEqual(['p1']);
  });

  it('搜索按标题、不区分大小写', () => {
    const sessions = [meta('a', 'p1', { title: 'Fix Login' }), meta('b', 'p1', { title: '其他' })];
    const groups = groupSessions(sessions, projects, { query: 'login' });
    expect(groups.flatMap((g) => g.sessions).map((s) => s.id)).toEqual(['a']);
  });
});

describe('buildRows', () => {
  it('每组默认最多 5 条，超出补「显示更多」', () => {
    const sessions = Array.from({ length: GROUP_PAGE_SIZE + 2 }, (_, i) => meta(`s${i}`, 'p1'));
    const rows = buildRows(groupSessions(sessions, projects));
    const group = rows.find((r) => r.kind === 'group');
    expect(group?.kind === 'group' && group.count).toBe(GROUP_PAGE_SIZE + 2);
    expect(rows.filter((r) => r.kind === 'session')).toHaveLength(GROUP_PAGE_SIZE);
    const more = rows.find((r) => r.kind === 'more');
    expect(more?.kind === 'more' && more.remaining).toBe(2);
  });

  it('展开后显示全量且没有「显示更多」', () => {
    const sessions = Array.from({ length: GROUP_PAGE_SIZE + 2 }, (_, i) => meta(`s${i}`, 'p1'));
    const groups = groupSessions(sessions, projects);
    const rows = buildRows(groups, { expanded: { p1: true } });
    expect(rows.filter((r) => r.kind === 'session')).toHaveLength(GROUP_PAGE_SIZE + 2);
    expect(rows.some((r) => r.kind === 'more')).toBe(false);
  });

  it('独立任务分组标记为非项目', () => {
    const rows = buildRows(groupSessions([meta('loose')], projects));
    const group = rows.find((r) => r.kind === 'group' && r.groupId === UNGROUPED_ID);
    expect(group?.kind === 'group' && group.project).toBe(false);
  });

  it('折叠的组只有分组头', () => {
    const groups = groupSessions([meta('a', 'p1'), meta('b', 'p1')], projects);
    const rows = buildRows(groups, { collapsed: { p1: true } });
    const p1Rows = rows.filter((r) => r.key === 'g:p1' || (r.kind === 'session' && r.session.projectId === 'p1'));
    expect(p1Rows).toHaveLength(1);
    expect(p1Rows[0].kind).toBe('group');
  });

  it('置顶会话排在组内最前', () => {
    const groups = groupSessions([meta('a', 'p1'), meta('b', 'p1', { pinned: true })], projects);
    const rows = buildRows(groups);
    const p1 = rows.filter((r) => r.kind === 'session' && r.session.projectId === 'p1');
    expect(p1.map((r) => r.kind === 'session' && r.session.id)).toEqual(['b', 'a']);
  });
});

describe('sessionRowStatus', () => {
  it('待确认压过运行中：等审批时 seat 仍在跑，但用户唯一能推进的是去点确认', () => {
    expect(sessionRowStatus(meta('a', undefined, { running: true, awaitingInteraction: true }))).toBe(
      'awaiting',
    );
  });

  it('运行中压过未读与置顶', () => {
    expect(sessionRowStatus(meta('a', undefined, { running: true, unread: true, pinned: true }))).toBe(
      'running',
    );
  });

  it('未读压过置顶，其余为空状态', () => {
    expect(sessionRowStatus(meta('a', undefined, { unread: true, pinned: true }))).toBe('unread');
    expect(sessionRowStatus(meta('a', undefined, { pinned: true }))).toBe('pinned');
    expect(sessionRowStatus(meta('a'))).toBe('plain');
  });

  it('旧桌面不返回活动字段时按普通状态处理', () => {
    expect(sessionRowStatus(meta('a', undefined, { running: undefined }))).toBe('plain');
  });
});

describe('sessionActivitySignature', () => {
  it('活动信号变化时签名变化', () => {
    const base = [meta('a')];
    expect(sessionActivitySignature([meta('a', undefined, { running: true })])).not.toBe(
      sessionActivitySignature(base),
    );
    expect(sessionActivitySignature([meta('a', undefined, { awaitingInteraction: true })])).not.toBe(
      sessionActivitySignature(base),
    );
    expect(sessionActivitySignature([meta('a', undefined, { unread: true })])).not.toBe(
      sessionActivitySignature(base),
    );
  });

  it('内容相同则签名相同（轮询不替换 store 的依据）', () => {
    expect(sessionActivitySignature([meta('a'), meta('b', 'p1')])).toBe(
      sessionActivitySignature([meta('a'), meta('b', 'p1')]),
    );
  });

  it('顺序变化也算变化：服务端排序本身就是列表事实', () => {
    expect(sessionActivitySignature([meta('a'), meta('b')])).not.toBe(
      sessionActivitySignature([meta('b'), meta('a')]),
    );
  });
});

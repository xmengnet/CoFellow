import { describe, expect, it } from 'vitest';

import type { SessionMeta, Snapshot } from '../api/types';
import { snapshotIsFresh } from './snapshot-freshness';

function snap(overrides: Partial<Snapshot> = {}): Snapshot {
  return {
    session: {
      id: 's1',
      title: '任务',
      messages: [
        { role: 'user', content: '问题' },
        { role: 'assistant', content: '回答' },
      ],
    },
    pendingInteractions: [],
    running: false,
    ...overrides,
  };
}

function meta(overrides: Partial<SessionMeta> = {}): SessionMeta {
  return {
    id: 's1',
    title: '任务',
    messageCount: 2,
    updatedAt: '2026-12-01T00:00:00Z',
    ...overrides,
  };
}

describe('snapshotIsFresh', () => {
  it('条数一致且没有实时活动信号 → 新鲜，不需要重拉', () => {
    expect(snapshotIsFresh(snap(), meta())).toBe(true);
  });

  it('列表说多了消息 → 不新鲜（后台期间有新内容）', () => {
    expect(snapshotIsFresh(snap(), meta({ messageCount: 4 }))).toBe(false);
  });

  it('列表说在跑而本地不知道 → 不新鲜（错过 turn.started 要自愈）', () => {
    expect(snapshotIsFresh(snap({ running: false }), meta({ running: true }))).toBe(false);
    expect(snapshotIsFresh(snap({ running: true }), meta({ running: true }))).toBe(true);
  });

  it('列表说有待确认而本地没有卡 → 不新鲜', () => {
    expect(snapshotIsFresh(snap(), meta({ awaitingInteraction: true }))).toBe(false);
    const withCard = snap({
      pendingInteractions: [{ kind: 'permission', requestId: 'r1' }],
    });
    expect(snapshotIsFresh(withCard, meta({ awaitingInteraction: true }))).toBe(true);
  });

  it('没有快照或没有元数据时一律不新鲜（保守重拉）', () => {
    expect(snapshotIsFresh(null, meta())).toBe(false);
    expect(snapshotIsFresh(snap(), undefined)).toBe(false);
  });

  it('老桌面缺 messageCount / messages 时不猜，按不新鲜处理', () => {
    expect(snapshotIsFresh(snap({ session: { id: 's1', title: 't', messages: null } }), meta())).toBe(
      false,
    );
    const legacy = meta();
    delete (legacy as Partial<SessionMeta>).messageCount;
    expect(snapshotIsFresh(snap(), legacy)).toBe(false);
  });
});

// 「工作中 N 秒」起点解析：手机进会话必须沿用桌面的真实起跑时刻。

import { describe, expect, it } from 'vitest';

import { resolveWorkingStart, type WorkingStart } from './working-start';

const now = Date.parse('2026-12-01T10:00:00.000Z');

describe('resolveWorkingStart', () => {
  it('同一轮复用已定下的起点，快照刷新不让计时回跳', () => {
    const previous: WorkingStart = { turnId: 't1', at: now - 30_000 };
    const got = resolveWorkingStart({
      turnId: 't1',
      // 快照比首帧更新得更晚（turnStartedAt 不变，但事件 at 可能缺失）
      snapshotStartedAt: '2026-12-01T10:00:00.000Z',
      previous,
      now,
    });
    expect(got).toEqual(previous);
  });

  it('优先采用 turn.started 的事件时间（整轮重放也保留原值）', () => {
    const got = resolveWorkingStart({
      turnId: 't2',
      eventStartedAt: '2026-12-01T09:58:00.000Z',
      snapshotStartedAt: '2026-12-01T09:59:00.000Z',
      now,
    });
    expect(got.turnId).toBe('t2');
    expect(now - got.at).toBe(120_000);
  });

  it('没有事件 at 时回落到快照的 turnStartedAt', () => {
    const got = resolveWorkingStart({
      turnId: 't3',
      snapshotStartedAt: '2026-12-01T09:58:30.000Z',
      now,
    });
    expect(now - got.at).toBe(90_000);
  });

  it('轮次身份未知时先按快照起算，事件补到同一轮后不把读数拉回', () => {
    // 首帧只有快照（running + turnStartedAt），随后 turn.started 带着同一轮的 at 到达。
    const first = resolveWorkingStart({
      turnId: null,
      snapshotStartedAt: '2026-12-01T09:58:00.000Z',
      now,
    });
    expect(now - first.at).toBe(120_000);

    const later = resolveWorkingStart({
      turnId: 't4',
      // 事件时间比快照更晚：仍应取更早的那个，读数只增不减。
      eventStartedAt: '2026-12-01T09:59:00.000Z',
      previous: first,
      now,
    });
    expect(later.turnId).toBe('t4');
    expect(now - later.at).toBe(120_000);
  });

  it('上一轮残留的起点不继承给新一轮', () => {
    // 上一轮 09:57 起跑、09:59:30 收尾；新一轮 10:00 起跑。
    const got = resolveWorkingStart({
      turnId: 't5',
      snapshotStartedAt: '2026-12-01T09:57:00.000Z',
      lastFinished: Date.parse('2026-12-01T09:59:30.000Z'),
      now,
    });
    expect(got.turnId).toBe('t5');
    expect(got.at).toBe(now);
  });

  it('服务端时钟略快于本机时不产生负计时', () => {
    const got = resolveWorkingStart({
      turnId: 't6',
      eventStartedAt: '2026-12-01T10:00:02.000Z',
      now,
    });
    expect(got.at).toBe(now);
  });

  it('三个来源都缺失时最后兜底为本端时刻', () => {
    const got = resolveWorkingStart({ turnId: 't7', now });
    expect(got).toEqual({ turnId: 't7', at: now });
  });

  it('非法时间串被忽略，不会把 NaN 当成起点', () => {
    const got = resolveWorkingStart({
      turnId: 't8',
      eventStartedAt: 'not-a-date',
      snapshotStartedAt: '2026-12-01T09:58:00.000Z',
      now,
    });
    expect(now - got.at).toBe(120_000);
  });

  it('同一轮 hour 以上的长任务读数与桌面一致', () => {
    // PC 上跑了 25 分钟，手机才点进来：读数必须是 25 分钟级，而不是 0。
    const got = resolveWorkingStart({
      turnId: 't9',
      eventStartedAt: '2026-12-01T09:35:00.000Z',
      now,
    });
    expect(Math.floor((now - got.at) / 60000)).toBe(25);
  });
});

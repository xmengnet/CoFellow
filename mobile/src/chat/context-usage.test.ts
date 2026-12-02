import { describe, expect, it } from 'vitest';

import type { Session } from '../api/types';
import { breakdownRows, contextBreakdown, formatTokenCount, sessionContextUsage } from './context-usage';
import {
  DEFAULT_PERMISSION_MODE,
  isRiskyPermissionMode,
  PERMISSION_MODES,
  permissionModeOption,
} from './permissions';

function session(extra: Partial<Session> = {}): Session {
  return { id: 's1', title: 't', messages: [], ...extra };
}

describe('sessionContextUsage', () => {
  it('取最近一轮有 ContextTokens 的记录，而不是整轮累加', () => {
    const usage = sessionContextUsage(
      session({
        turnUsages: [
          { turnId: 't1', inputTokens: 9000, contextTokens: 12000 },
          { turnId: 't2', inputTokens: 500, contextTokens: 0 },
          { turnId: 't3', inputTokens: 300, contextTokens: 8000 },
        ],
      }),
      64000,
    );
    expect(usage.used).toBe(8000);
    expect(usage.window).toBe(64000);
    expect(usage.pct).toBeCloseTo(12.5);
  });

  it('没有逐轮用量时退回最近一次输入分类 Total', () => {
    const usage = sessionContextUsage(
      session({ lastBreakdown: { total: 3000, messages: 3000 } }),
      10000,
    );
    expect(usage.used).toBe(3000);
    expect(usage.pct).toBeCloseTo(30);
  });

  it('没有任何用量时为 0，且不伪造窗口', () => {
    const usage = sessionContextUsage(session(), 0);
    expect(usage).toEqual({ used: 0, window: 0, pct: 0 });
  });

  it('百分比封顶 100', () => {
    const usage = sessionContextUsage(
      session({ turnUsages: [{ contextTokens: 200000 }] }),
      128000,
    );
    expect(usage.pct).toBe(100);
  });

  it('运行中优先用 model.step 的实时水位，而不是快照', () => {
    const usage = sessionContextUsage(
      session({ turnUsages: [{ contextTokens: 5000 }] }),
      10000,
      { contextTokens: 8000, breakdown: null },
    );
    expect(usage.used).toBe(8000);
    expect(usage.pct).toBeCloseTo(80);
  });

  it('实时水位为 0 时回落快照', () => {
    const usage = sessionContextUsage(
      session({ turnUsages: [{ contextTokens: 5000 }] }),
      10000,
      { contextTokens: 0, breakdown: null },
    );
    expect(usage.used).toBe(5000);
  });
});

describe('contextBreakdown', () => {
  it('运行中优先事件里的分类', () => {
    const live = { contextTokens: 8000, breakdown: { messages: 8000, total: 8000 } };
    expect(contextBreakdown(session({ lastBreakdown: { total: 5000 } }), live)).toEqual({
      messages: 8000,
      total: 8000,
    });
  });

  it('压缩后分类作废：不回落快照的旧拆解', () => {
    const live = { contextTokens: 3000, breakdown: null };
    expect(
      contextBreakdown(session({ lastBreakdown: { total: 9000, messages: 9000 } }), live),
    ).toBeNull();
  });

  it('旧版桌面没下发拆解时回落快照', () => {
    const live = { contextTokens: 3000 };
    expect(
      contextBreakdown(session({ lastBreakdown: { total: 9000, messages: 9000 } }), live),
    ).toEqual({ total: 9000, messages: 9000 });
  });

  it('没有实时水位时回落快照', () => {
    expect(contextBreakdown(session({ lastBreakdown: { total: 9000 } }), null)).toEqual({
      total: 9000,
    });
  });
});

describe('formatTokenCount', () => {
  it('常见量级', () => {
    expect(formatTokenCount(0)).toBe('0');
    expect(formatTokenCount(999)).toBe('999');
    expect(formatTokenCount(1200)).toBe('1.2k');
    expect(formatTokenCount(25600)).toBe('26k');
    expect(formatTokenCount(1_250_000)).toBe('1.3M');
    expect(formatTokenCount(12_000_000)).toBe('12M');
  });
});

describe('breakdownRows', () => {
  it('只保留非零项并保持桌面顺序', () => {
    const rows = breakdownRows({ messages: 100, skills: 20, total: 120 });
    expect(rows.map((r) => r.label)).toEqual(['技能', '消息']);
  });

  it('没有分类数据时为空', () => {
    expect(breakdownRows(null)).toEqual([]);
  });
});

describe('permission modes', () => {
  it('未知/空值回落到默认档位', () => {
    expect(permissionModeOption('').key).toBe(DEFAULT_PERMISSION_MODE);
    expect(permissionModeOption('nope').key).toBe(DEFAULT_PERMISSION_MODE);
    expect(permissionModeOption('guarded').label).toBe('自主模式');
  });

  it('三档顺序与桌面一致', () => {
    expect(PERMISSION_MODES.map((m) => m.key)).toEqual(['build', 'guarded', 'yolo']);
  });

  it('只有完全访问需要二次确认', () => {
    expect(isRiskyPermissionMode('yolo')).toBe(true);
    expect(isRiskyPermissionMode('guarded')).toBe(false);
    expect(isRiskyPermissionMode(null)).toBe(false);
  });
});

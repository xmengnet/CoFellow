import { describe, expect, it } from 'vitest';

import type { UsageSummary } from '../api/types';
import {
  formatDurationMs,
  modelShare,
  summaryMetrics,
  toolErrorRate,
  topModels,
  topTools,
  usagePercent,
} from './usage';

function summary(overrides: Partial<UsageSummary> = {}): UsageSummary {
  return {
    totalTokens: 12_345,
    inputTokens: 10_000,
    outputTokens: 2_345,
    cacheHitRate: 0.823,
    totalSessions: 3,
    totalTurns: 9,
    toolCallCount: 21,
    toolErrorRate: 0.05,
    activeDays: 4,
    cacheReadTokens: 8_000,
    cacheWriteTokens: 1_000,
    cacheMeasuredTurns: 6,
    cacheExcludedTurns: 3,
    cacheHitRateKnown: true,
    currentStreakDays: 2,
    longestStreakDays: 5,
    peakDayTokens: 6_000,
    longestSessionMs: 120_000,
    avgTurnDurationMs: 13_500,
    favoriteModel: null,
    ...overrides,
  };
}

describe('usagePercent', () => {
  it('未知数据明确显示「暂无数据」，不伪造 0%', () => {
    expect(usagePercent(0.5, false)).toBe('暂无数据');
  });

  it('百分比按大小决定小数位并收敛到 0..100', () => {
    expect(usagePercent(0, true)).toBe('0%');
    expect(usagePercent(0.052, true)).toBe('5.2%');
    expect(usagePercent(0.823, true)).toBe('82%');
    expect(usagePercent(1.4, true)).toBe('100%');
    expect(usagePercent(Number.NaN, true)).toBe('0%');
  });
});

describe('formatDurationMs', () => {
  it('按秒/分/小时折成短文案', () => {
    expect(formatDurationMs(0)).toBe('0s');
    expect(formatDurationMs(500)).toBe('<1s');
    expect(formatDurationMs(12_000)).toBe('12s');
    expect(formatDurationMs(65_000)).toBe('1m 5s');
    expect(formatDurationMs(120_000)).toBe('2m');
    expect(formatDurationMs(3_930_000)).toBe('1h 5m');
  });
});

describe('summaryMetrics', () => {
  it('指标顺序稳定，缓存未知时显示暂无数据', () => {
    const rows = summaryMetrics(summary());
    expect(rows.map((row) => row.key)).toEqual([
      'total',
      'cache',
      'input',
      'output',
      'sessions',
      'turns',
      'tools',
      'activeDays',
    ]);
    expect(rows.find((row) => row.key === 'total')?.value).toBe('12k');
    expect(rows.find((row) => row.key === 'cache')?.value).toBe('82%');
    expect(rows.find((row) => row.key === 'sessions')?.value).toBe('3');

    const unknown = summaryMetrics(summary({ cacheHitRateKnown: false }));
    expect(unknown.find((row) => row.key === 'cache')?.value).toBe('暂无数据');
  });
});

describe('topModels', () => {
  it('过滤零值、按 token 降序并限流', () => {
    const models = [
      { modelId: 'a', tokens: 100, input: 80, output: 20, requests: 2 },
      { modelId: 'b', tokens: 500, input: 400, output: 100, requests: 5 },
      { modelId: 'zero', tokens: 0, input: 0, output: 0, requests: 0 },
      { modelId: 'c', tokens: 200, input: 150, output: 50, requests: 3 },
    ];
    expect(topModels(models).map((m) => m.modelId)).toEqual(['b', 'c', 'a']);
    expect(topModels(models, 2).map((m) => m.modelId)).toEqual(['b', 'c']);
    expect(topModels(null)).toEqual([]);
  });
});

describe('modelShare', () => {
  it('返回 0..1，总量非法时为 0', () => {
    expect(modelShare({ modelId: 'a', tokens: 50, input: 0, output: 0, requests: 1 }, 100)).toBe(0.5);
    expect(modelShare({ modelId: 'a', tokens: 50, input: 0, output: 0, requests: 1 }, 0)).toBe(0);
    expect(modelShare({ modelId: 'a', tokens: 200, input: 0, output: 0, requests: 1 }, 100)).toBe(1);
  });
});

describe('topTools', () => {
  it('过滤零调用、按调用次数降序并限流', () => {
    const tools = [
      { name: 'bash', calls: 5, errors: 1, totalTimeMs: 5000 },
      { name: 'read', calls: 9, errors: 0, totalTimeMs: 900 },
      { name: 'idle', calls: 0, errors: 0, totalTimeMs: 0 },
    ];
    expect(topTools(tools).map((t) => t.name)).toEqual(['read', 'bash']);
    expect(topTools(tools, 1).map((t) => t.name)).toEqual(['read']);
    expect(topTools(undefined)).toEqual([]);
  });
});

describe('toolErrorRate', () => {
  it('失败率 = 失败数 / 调用数，零调用为 0', () => {
    expect(toolErrorRate({ name: 'a', calls: 4, errors: 1, totalTimeMs: 0 })).toBe(0.25);
    expect(toolErrorRate({ name: 'a', calls: 0, errors: 2, totalTimeMs: 0 })).toBe(0);
  });
});

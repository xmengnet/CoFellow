// 气泡时间戳的文案口径（对齐桌面 formatMessageTimeLabel）。

import { describe, expect, it } from 'vitest';

import { formatMessageTime } from './time';

/** local 用本地时区构造时间，断言不依赖运行机器的 TZ。 */
function local(y: number, m: number, d: number, h = 0, min = 0): string {
  return new Date(y, m - 1, d, h, min).toISOString();
}

const now = new Date(2026, 10, 30, 20, 0); // 2026-11-30 20:00 本地

describe('formatMessageTime', () => {
  it('空值与非法时间返回空串', () => {
    expect(formatMessageTime(undefined, now)).toBe('');
    expect(formatMessageTime('', now)).toBe('');
    expect(formatMessageTime('not-a-date', now)).toBe('');
  });

  it('今天只显示时分', () => {
    expect(formatMessageTime(local(2026, 11, 30, 9, 5), now)).toBe('09:05');
    expect(formatMessageTime(local(2026, 11, 30, 0, 0), now)).toBe('00:00');
  });

  it('昨天带「昨天」前缀', () => {
    expect(formatMessageTime(local(2026, 11, 29, 23, 59), now)).toBe('昨天 23:59');
  });

  it('同年更早的日期显示月日与时分', () => {
    expect(formatMessageTime(local(2026, 11, 3, 8, 0), now)).toBe('11-03 08:00');
  });

  it('跨年显示完整日期', () => {
    expect(formatMessageTime(local(2025, 12, 31, 23, 59), now)).toBe('2025-12-31 23:59');
  });
});

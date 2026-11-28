import { describe, expect, it } from 'vitest';

import { isHorizontallyScrollable } from './horizontal-scroll';

describe('isHorizontallyScrollable', () => {
  it('内容超出可视宽度才可滚动', () => {
    expect(isHorizontallyScrollable(400, 300)).toBe(true);
    expect(isHorizontallyScrollable(300, 300)).toBe(false);
  });

  it('1px 以内的舍入误差不算溢出', () => {
    expect(isHorizontallyScrollable(300.5, 300)).toBe(false);
    expect(isHorizontallyScrollable(301.5, 300)).toBe(true);
  });

  it('宽高还没量出来时保持不可滚动，避免首次布局抢手势', () => {
    expect(isHorizontallyScrollable(0, 0)).toBe(false);
    expect(isHorizontallyScrollable(Number.NaN, 300)).toBe(false);
  });
});

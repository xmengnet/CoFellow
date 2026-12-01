import { describe, expect, it } from 'vitest';

import { newestFirst } from './list-order';

describe('newestFirst', () => {
  it('最新的排在 index 0（inverted 列表的视觉底部）', () => {
    expect(newestFirst(['a', 'b', 'c'])).toEqual(['c', 'b', 'a']);
  });

  it('返回副本，不改动入参：状态胶囊仍按正序推导', () => {
    const rows = ['a', 'b'];
    expect(newestFirst(rows)).not.toBe(rows);
    expect(rows).toEqual(['a', 'b']);
  });

  it('空列表仍是空列表（草稿页走 ListEmptyComponent）', () => {
    expect(newestFirst([])).toEqual([]);
  });
});

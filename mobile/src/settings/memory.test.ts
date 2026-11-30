import { describe, expect, it } from 'vitest';

import type { MemoryItem } from '../api/types';
import { filterMemories, memorySubtitle, memoryTitle, memoryTypeLabel } from './memory';

function item(overrides: Partial<MemoryItem>): MemoryItem {
  return {
    filename: 'a.md',
    name: 'a',
    title: '',
    description: '',
    type: 'user',
    ...overrides,
  };
}

describe('memoryTypeLabel', () => {
  it('把四类记忆翻成中文，未知分类原样保留', () => {
    expect(memoryTypeLabel('user')).toBe('用户');
    expect(memoryTypeLabel('feedback')).toBe('反馈');
    expect(memoryTypeLabel('project')).toBe('项目');
    expect(memoryTypeLabel('reference')).toBe('参考');
    expect(memoryTypeLabel('custom')).toBe('custom');
    expect(memoryTypeLabel('')).toBe('记忆');
  });
});

describe('memoryTitle', () => {
  it('依次回落到标题、slug、文件名', () => {
    expect(memoryTitle(item({ title: '偏好', name: 'prefer', filename: 'p.md' }))).toBe('偏好');
    expect(memoryTitle(item({ name: 'prefer' }))).toBe('prefer');
    expect(memoryTitle(item({ name: '', filename: 'a.md' }))).toBe('a.md');
  });
});

describe('memorySubtitle', () => {
  it('分类 + 摘要', () => {
    expect(memorySubtitle(item({ type: 'feedback', description: '别加 CGO' }))).toBe(
      '反馈 · 别加 CGO',
    );
    expect(memorySubtitle(item({ type: 'project' }))).toBe('项目');
  });
});

describe('filterMemories', () => {
  const list = [
    item({ filename: 'a.md', name: 'prefer-go', title: '偏好 Go', type: 'feedback' }),
    item({ filename: 'b.md', name: 'server', title: '服务器', description: 'Nginx', type: 'project' }),
  ];

  it('空查询返回原列表', () => {
    expect(filterMemories(list, '   ')).toEqual(list);
  });

  it('匹配标题、slug、描述与分类中文名', () => {
    expect(filterMemories(list, 'GO').map((m) => m.name)).toEqual(['prefer-go']);
    expect(filterMemories(list, 'nginx').map((m) => m.name)).toEqual(['server']);
    expect(filterMemories(list, '项目').map((m) => m.name)).toEqual(['server']);
  });

  it('无命中返回空数组', () => {
    expect(filterMemories(list, 'nope')).toEqual([]);
  });
});

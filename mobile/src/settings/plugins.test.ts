import { describe, expect, it } from 'vitest';

import type { PluginItem } from '../api/types';
import { pluginMeta, sortPlugins, splitPlugins } from './plugins';

function plugin(overrides: Partial<PluginItem>): PluginItem {
  return {
    id: 'p',
    name: 'P',
    marketplace: 'official',
    version: '1.0.0',
    enabled: true,
    ...overrides,
  };
}

describe('sortPlugins', () => {
  it('按名称排序且不改原数组', () => {
    const list = [plugin({ id: 'b', name: 'Beta' }), plugin({ id: 'a', name: 'Alpha' })];
    expect(sortPlugins(list).map((p) => p.id)).toEqual(['a', 'b']);
    expect(list.map((p) => p.id)).toEqual(['b', 'a']);
  });
});

describe('splitPlugins', () => {
  it('内置与用户安装分组，组内按名称排序', () => {
    const groups = splitPlugins([
      plugin({ id: 'z', name: 'Zeta' }),
      plugin({ id: 'b2', name: 'Builtin B', builtin: true }),
      plugin({ id: 'a', name: 'Alpha' }),
      plugin({ id: 'b1', name: 'Builtin A', builtin: true }),
    ]);
    expect(groups.installed.map((p) => p.id)).toEqual(['a', 'z']);
    expect(groups.builtin.map((p) => p.id)).toEqual(['b1', 'b2']);
  });
});

describe('pluginMeta', () => {
  it('市场与版本拼接，缺项不留分隔符', () => {
    expect(pluginMeta(plugin({ marketplace: 'official', version: '1.2.3' }))).toBe(
      'official · 1.2.3',
    );
    expect(pluginMeta(plugin({ marketplace: '', version: '1.2.3' }))).toBe('1.2.3');
    expect(pluginMeta(plugin({ marketplace: 'official', version: '' }))).toBe('official');
    expect(pluginMeta(plugin({ marketplace: '', version: '' }))).toBe('');
  });
});

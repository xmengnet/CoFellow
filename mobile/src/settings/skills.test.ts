import { describe, expect, it } from 'vitest';

import type { SkillItem } from '../api/types';
import { filterSkills, isPluginSkill, skillSourceLabel } from './skills';

function skill(overrides: Partial<SkillItem>): SkillItem {
  return {
    name: 'demo',
    description: '',
    path: '/tmp/demo/SKILL.md',
    source: 'user-cofellow',
    scope: 'user',
    enabled: true,
    ...overrides,
  };
}

describe('skillSourceLabel', () => {
  it('覆盖全部 Go 来源并有未知兜底', () => {
    expect(skillSourceLabel('user-cofellow')).toBe('用户 · .cofellow');
    expect(skillSourceLabel('user-agents')).toBe('用户 · .agents');
    expect(skillSourceLabel('project-cofellow')).toBe('项目 · .cofellow');
    expect(skillSourceLabel('project-agents')).toBe('项目 · .agents');
    expect(skillSourceLabel('plugin')).toBe('插件');
    expect(skillSourceLabel('builtin')).toBe('内置');
    expect(skillSourceLabel('mystery')).toBe('mystery');
    expect(skillSourceLabel('')).toBe('未知来源');
  });
});

describe('isPluginSkill', () => {
  it('有 pluginName 或 source=plugin 都算插件技能', () => {
    expect(isPluginSkill({ source: 'plugin' })).toBe(true);
    expect(isPluginSkill({ source: 'user-cofellow', pluginName: 'official' })).toBe(true);
    expect(isPluginSkill({ source: 'user-cofellow' })).toBe(false);
  });
});

describe('filterSkills', () => {
  const list = [
    skill({ name: 'review', description: '代码审查', source: 'user-cofellow' }),
    skill({ name: 'pdf', description: 'PDF 处理', source: 'plugin', pluginName: 'official' }),
    skill({ name: 'deploy', description: '发布上线', source: 'project-agents', scope: 'project' }),
  ];

  it('空查询返回原列表', () => {
    expect(filterSkills(list, '  ')).toEqual(list);
  });

  it('匹配名称、描述与来源标签', () => {
    expect(filterSkills(list, 'REVIEW').map((s) => s.name)).toEqual(['review']);
    expect(filterSkills(list, 'PDF').map((s) => s.name)).toEqual(['pdf']);
    expect(filterSkills(list, '项目').map((s) => s.name)).toEqual(['deploy']);
    expect(filterSkills(list, 'official').map((s) => s.name)).toEqual(['pdf']);
  });

  it('没有命中返回空数组', () => {
    expect(filterSkills(list, 'nope')).toEqual([]);
  });
});

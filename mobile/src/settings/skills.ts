// 技能列表的展示逻辑（纯函数，便于 vitest 覆盖）。

import type { SkillItem } from '../api/types';

/** skillSourceLabel 把 Go 侧 skills.Source 翻成来源标签。 */
export function skillSourceLabel(source: string): string {
  switch (source) {
    case 'user-cofellow':
      return '用户 · .cofellow';
    case 'user-agents':
      return '用户 · .agents';
    case 'project-cofellow':
      return '项目 · .cofellow';
    case 'project-agents':
      return '项目 · .agents';
    case 'plugin':
      return '插件';
    case 'builtin':
      return '内置';
    default:
      return source || '未知来源';
  }
}

/** isPluginSkill 判断技能是否随插件启停（不能单独开关）。 */
export function isPluginSkill(skill: Pick<SkillItem, 'pluginName' | 'source'>): boolean {
  return Boolean(skill.pluginName) || skill.source === 'plugin';
}

/** filterSkills 按名称/描述/来源过滤，大小写不敏感。 */
export function filterSkills(skills: SkillItem[], query: string): SkillItem[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return skills;
  return skills.filter((skill) => {
    const haystack = [
      skill.name,
      skill.description,
      skill.source,
      skillSourceLabel(skill.source),
      skill.pluginName ?? '',
    ]
      .join(' ')
      .toLowerCase();
    return haystack.includes(needle);
  });
}

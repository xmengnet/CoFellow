// 插件列表的展示逻辑（纯函数，便于 vitest 覆盖）。

import type { PluginItem } from '../api/types';

export interface PluginGroups {
  installed: PluginItem[];
  builtin: PluginItem[];
}

/** sortPlugins 按名称稳定排序。 */
export function sortPlugins(plugins: PluginItem[]): PluginItem[] {
  return [...plugins].sort((a, b) => (a.name || a.id).localeCompare(b.name || b.id));
}

/** splitPlugins 把「用户安装」与「随应用分发」分组，与桌面设置页口径一致。 */
export function splitPlugins(plugins: PluginItem[]): PluginGroups {
  const installed: PluginItem[] = [];
  const builtin: PluginItem[] = [];
  for (const plugin of sortPlugins(plugins)) {
    if (plugin.builtin) builtin.push(plugin);
    else installed.push(plugin);
  }
  return { installed, builtin };
}

/** pluginMeta 是插件行的次要说明：市场 + 版本。 */
export function pluginMeta(plugin: PluginItem): string {
  return [plugin.marketplace, plugin.version].filter(Boolean).join(' · ');
}

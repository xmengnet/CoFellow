// 记忆列表的展示逻辑（纯函数，便于 vitest 覆盖）。

import type { MemoryItem } from '../api/types';

const TYPE_LABELS: Record<string, string> = {
  user: '用户',
  feedback: '反馈',
  project: '项目',
  reference: '参考',
};

/** memoryTypeLabel 把 Go 侧记忆分类翻成中文。 */
export function memoryTypeLabel(type: string): string {
  return TYPE_LABELS[(type || '').toLowerCase()] ?? (type || '记忆');
}

/** memoryTitle 优先用索引标题，其次 slug/文件名。 */
export function memoryTitle(item: MemoryItem): string {
  return item.title || item.name || item.filename;
}

/** memorySubtitle 是列表第二行：分类 + 摘要。 */
export function memorySubtitle(item: MemoryItem): string {
  const label = memoryTypeLabel(item.type);
  return item.description ? `${label} · ${item.description}` : label;
}

/** filterMemories 按标题/slug/描述/分类过滤，大小写不敏感。 */
export function filterMemories(items: MemoryItem[], query: string): MemoryItem[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return items;
  return items.filter((item) => {
    const haystack = [
      item.title,
      item.name,
      item.filename,
      item.description,
      item.type,
      memoryTypeLabel(item.type),
    ]
      .join(' ')
      .toLowerCase();
    return haystack.includes(needle);
  });
}

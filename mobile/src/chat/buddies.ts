// 伙伴在手机列表里的投影规则（纯函数，可单测）。
//
// 关键约定：伙伴主会话只从「伙伴」区进入，不再混进任务列表——同一个入口
// 重复出现两次会让人以为是两个任务。委派任务（buddy_task）保留在任务列表，
// 它们是普通任务，只是由伙伴开出。

import type { BuddyFiles, BuddyProfile, SessionMeta } from '../api/types';

/** BuddyMenuKey 是伙伴长按菜单的动作标识。 */
export type BuddyMenuKey = 'pause' | 'resume' | 'identity' | 'delete';

export interface BuddyMenuAction {
  key: BuddyMenuKey;
  label: string;
  danger?: boolean;
}

/**
 * buddyMenuActions 生成伙伴长按菜单。
 *
 * 暂停/恢复是同一个槽位的互斥动作，按当前状态只出现一个：
 * 已暂停的伙伴不该再显示「暂停」（点了没反应，看起来像坏了）。
 */
export function buddyMenuActions(buddy: BuddyProfile): BuddyMenuAction[] {
  return [
    buddy.status === 'paused'
      ? { key: 'resume', label: '恢复伙伴' }
      : { key: 'pause', label: '暂停伙伴' },
    { key: 'identity', label: '编辑身份' },
    { key: 'delete', label: '删除伙伴', danger: true },
  ];
}

/**
 * buildBuddyFilesPatch 只回传被改动的身份槽位。
 *
 * 身份弹层一次展示三块内容，但保存时只提交用户真正改过的字段：
 * 全量 PUT 会用本地旧副本覆盖桌面端刚写过的其他槽位。
 */
export function buildBuddyFilesPatch(
  original: BuddyFiles,
  next: BuddyFiles,
): Partial<BuddyFiles> {
  const patch: Partial<BuddyFiles> = {};
  if (next.soul !== original.soul) patch.soul = next.soul;
  if (next.userProfile !== original.userProfile) patch.userProfile = next.userProfile;
  if (next.overlay !== original.overlay) patch.overlay = next.overlay;
  return patch;
}

/** canonicalIds 返回所有伙伴的主会话 id。 */
export function canonicalIds(buddies: BuddyProfile[]): Set<string> {
  const ids = new Set<string>();
  for (const buddy of buddies) {
    if (buddy.canonicalSessionId) ids.add(buddy.canonicalSessionId);
  }
  return ids;
}

/**
 * filterBuddyCanonical 从任务列表里剔除伙伴主会话。
 *
 * 没有任何伙伴或没有匹配项时返回原数组（调用方可以据此跳过重新分组），
 * 有剔除时返回新数组，不修改入参。
 */
export function filterBuddyCanonical(
  sessions: SessionMeta[],
  buddies: BuddyProfile[],
): SessionMeta[] {
  if (buddies.length === 0 || sessions.length === 0) return sessions;
  const ids = canonicalIds(buddies);
  if (ids.size === 0) return sessions;
  const kept = sessions.filter((session) => !ids.has(session.id));
  return kept.length === sessions.length ? sessions : kept;
}

/** buddySubtitle 是伙伴卡片右侧/下方的一行状态。 */
export function buddySubtitle(buddy: BuddyProfile): string {
  if (buddy.status === 'paused') return '已暂停';
  if (buddy.status === 'archived') return '已归档';
  return '伙伴';
}

/**
 * buddyAvatarText 是圆形头像块里的字符。
 *
 * 桌面端新增了 "agent:<shape>:<color>" 的 LobeHub 预设头像；手机端不渲染
 * 那套矢量造型，统一回落到机器人，别把 token 原文画出来。
 */
export function buddyAvatarText(buddy: BuddyProfile): string {
  const avatar = (buddy.avatar || '').trim();
  if (!avatar || avatar.toLowerCase().startsWith('agent:')) return '🤖';
  return avatar;
}

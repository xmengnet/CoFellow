// 伙伴在手机列表里的投影规则（纯函数，可单测）。
//
// 关键约定：伙伴主会话只从「伙伴」区进入，不再混进任务列表——同一个入口
// 重复出现两次会让人以为是两个任务。委派任务（buddy_task）保留在任务列表，
// 它们是普通任务，只是由伙伴开出。

import type {
  AvatarCrop,
  BuddyCreateInput,
  BuddyFiles,
  BuddyProfile,
  ProjectItem,
  SessionMeta,
} from '../api/types';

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
 * buildBuddyCreateInput 把新建弹层的草稿折成 POST /api/buddies 的入参。
 *
 * 两条硬规则（都由桌面契约决定）：
 *   - 头像为空就不发 avatar：桌面 NormalizeAvatar 会落它自己的默认预设，
 *     手机端不写死 token（否则桌面换默认头像后手机还在传旧的那一个）；
 *   - 自定义头像优先于预设：传了 avatarImagePath 就不再传 avatar，桌面会
 *     按裁剪框生成最终 data URL；
 *   - 模型三件套要么一起发，要么都不发：只给 providerId 不给 modelId 会让
 *     canonical 会话落进「有供应商、没模型」的非法组合。
 */
export function buildBuddyCreateInput(draft: {
  name: string;
  avatar?: string;
  avatarImagePath?: string;
  avatarCrop?: AvatarCrop;
  model?: { providerId: string; modelId: string; reasoningLevel?: string } | null;
}): BuddyCreateInput {
  const input: BuddyCreateInput = { name: draft.name.trim() };
  const imagePath = (draft.avatarImagePath ?? '').trim();
  if (imagePath) {
    input.avatarImagePath = imagePath;
    input.avatarCrop = draft.avatarCrop ?? { centerX: 0.5, centerY: 0.5, radius: 0.5 };
  } else {
    const avatar = (draft.avatar ?? '').trim();
    if (avatar) input.avatar = avatar;
  }
  const model = draft.model;
  if (model && model.providerId.trim() && model.modelId.trim()) {
    input.providerId = model.providerId.trim();
    input.modelId = model.modelId.trim();
    if (model.reasoningLevel?.trim()) input.reasoningLevel = model.reasoningLevel.trim();
  }
  return input;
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

/** buddySubtitle 是伙伴卡片名字下方的一行说明。 */
export function buddySubtitle(
  buddy: BuddyProfile,
  meta?: SessionMeta,
): string {
  if (buddy.status === 'paused') return '已暂停';
  if (buddy.status === 'archived') return '已归档';
  // 「等待确认」压过「运行中」：等审批的 seat 仍是 running，但用户能推进的
  // 动作只有去点确认，文案要说这件事。
  if (meta?.awaitingInteraction) return '等待你确认';
  if (meta?.running) return '正在工作';
  if (meta?.unread) return '有新消息';
  const description = (buddy.description || '').trim();
  if (description) return description;
  return '开始对话';
}

/**
 * buddyAvatarText 是头像块里的回退字符。
 *
 * "agent:<shape>:<color>" 预设由 BuddyAvatar 组件按矢量绘制（与桌面
 * display.AgentAvatar 同一套造型/配色），这里返回空串表示「交给矢量渲染」；
 * 空头像回落到机器人，其它值（emoji/字符，旧数据）原样显示。
 */
export function buddyAvatarText(buddy: BuddyProfile): string {
  const avatar = (buddy.avatar || '').trim();
  if (parseMascot(avatar)) return '';
  if (parseAgentAvatar(avatar)) return '';
  // 自定义头像由 BuddyAvatar 用 <Image> 画，不能把 data URL 当文字。
  if (avatar.startsWith('data:image/')) return '';
  if (!avatar) return '🤖';
  return avatar;
}

/** buddyAvatarImage 返回自定义头像的 data URL；不是图片时返回 null。 */
export function buddyAvatarImage(avatar: string | undefined): string | null {
  const raw = (avatar ?? '').trim();
  return raw.startsWith('data:image/') ? raw : null;
}

/** AgentAvatarPreset 是桌面 LobeHub 程序化头像 token 的解析结果。 */
export interface AgentAvatarPreset {
  /** 造型 1..12（AgentFace..AgentCat）。 */
  shape: number;
  /** 配色 1..7（AgentPurple..AgentGray）。 */
  color: number;
}

/**
 * parseAgentAvatar 解析 "agent:<shape>:<color>"，区间与桌面
 * internal/buddy/avatar.go 的 ParseAgentAvatar 完全一致。
 * 非该格式、非纯数字或越界都返回 null（按字符头像处理）。
 */
export function parseAgentAvatar(avatar: string | undefined): AgentAvatarPreset | null {
  const raw = (avatar ?? '').trim();
  if (!raw.startsWith('agent:')) return null;
  const parts = raw.slice('agent:'.length).split(':');
  if (parts.length !== 2) return null;
  if (!/^\d+$/.test(parts[0]) || !/^\d+$/.test(parts[1])) return null;
  const shape = Number(parts[0]);
  const color = Number(parts[1]);
  if (shape < 1 || shape > 12) return null;
  if (color < 1 || color > 7) return null;
  return { shape, color };
}

/** MascotPreset 是官方吉祥物头像 token 的解析结果。 */
export interface MascotPreset {
  /** 配色 1..5（Coral/Forest/Sky/Lilac/Butter）。 */
  palette: number;
  /** 状态；token 省略时按 idle。 */
  state: string;
}

const MASCOT_STATES = ['idle', 'work', 'think', 'wow', 'happy', 'sleep'];

/**
 * parseMascot 解析 "mascot:<palette>[:<state>]"，区间与桌面
 * internal/buddy/avatar_mascot.go 的 ParseMascot 完全一致。
 * 非该格式、配色越界或状态未知都返回 null（按字符头像处理）。
 */
export function parseMascot(avatar: string | undefined): MascotPreset | null {
  const raw = (avatar ?? '').trim();
  if (!raw.startsWith('mascot:')) return null;
  const parts = raw.slice('mascot:'.length).split(':');
  if (parts.length < 1 || parts.length > 2) return null;
  if (!/^\d+$/.test(parts[0])) return null;
  const palette = Number(parts[0]);
  if (palette < 1 || palette > 5) return null;
  if (parts.length === 1 || parts[1].trim() === '') {
    return { palette, state: 'idle' };
  }
  const state = parts[1].trim();
  if (!MASCOT_STATES.includes(state)) return null;
  return { palette, state };
}

/** isMascotAvatar 报告头像字段是否是 mascot 预设。 */
export function isMascotAvatar(avatar: string | undefined): boolean {
  return parseMascot(avatar) !== null;
}

/**
 * buddyProjectIds 返回伙伴工作区对应的项目 id。
 *
 * 主会话的 projectId 是权威来源（项目可能被复用/改过名）；桌面自动创建的
 * 项目 id 固定是 `proj_<buddyId>`，作为主会话缺失（已归档/未同步）时的兜底。
 */
export function buddyProjectIds(
  buddies: BuddyProfile[],
  sessions: SessionMeta[] = [],
): Set<string> {
  const ids = new Set<string>();
  if (buddies.length === 0) return ids;
  const canonical = canonicalIds(buddies);
  for (const buddy of buddies) ids.add(`proj_${buddy.id}`);
  if (canonical.size === 0) return ids;
  for (const session of sessions) {
    if (session.projectId && canonical.has(session.id)) ids.add(session.projectId);
  }
  return ids;
}

/**
 * visibleTaskLists 计算任务页真正要渲染的会话与项目：
 *   1. 剔除伙伴主会话——它只从「伙伴」区进入，任务列表里不重复出现；
 *   2. 剔除伙伴工作区项目——伙伴不是普通项目，列进「项目」区就等于
 *      把助手当成了一个普通对话/仓库；
 *   3. 落在伙伴工作区里的委派任务仍然要能被看到（桌面端也留在任务列表），
 *      它们不属于用户的项目，清掉 projectId 落到「任务」收件箱。
 *
 * 没有伙伴时原样返回；调用方据此跳过无谓的重新分组。
 */
export function visibleTaskLists(
  sessions: SessionMeta[],
  projects: ProjectItem[],
  buddies: BuddyProfile[],
): { sessions: SessionMeta[]; projects: ProjectItem[] } {
  if (buddies.length === 0) return { sessions, projects };
  const hidden = buddyProjectIds(buddies, sessions);
  const canonical = canonicalIds(buddies);
  const keptSessions: SessionMeta[] = [];
  for (const session of sessions) {
    if (canonical.has(session.id)) continue;
    if (session.projectId && hidden.has(session.projectId)) {
      keptSessions.push({ ...session, projectId: undefined });
      continue;
    }
    keptSessions.push(session);
  }
  const keptProjects = projects.filter((project) => !hidden.has(project.id));
  return { sessions: keptSessions, projects: keptProjects };
}

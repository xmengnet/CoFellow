// 会话分组：把「会话列表 + 项目列表」折成手机列表要渲染的行。
//
// 纯函数，单独放这里是为了能测：
//   - 分组顺序、空分组是否保留、未归类会话放哪；
//   - 每组默认只显示前 N 条，「显示更多」的判定；
//   - 搜索与筛选（只看置顶/只看未读）。
//
// 渲染层（app/index.tsx）只负责把 rows 画出来，不再自己算顺序——
// 顺序规则一旦分散，就会出现「列表顺序和分组内顺序对不上」这类问题。

import type { ProjectItem, SessionMeta } from '../api/types';

/** 每组默认显示条数；超出时补一行「显示更多」。 */
export const GROUP_PAGE_SIZE = 5;

export type ListRow =
  | {
      kind: 'group';
      key: string;
      groupId: string;
      name: string;
      count: number;
      collapsed: boolean;
      hasMore: boolean;
      /**
       * project=false 表示「独立任务」这一类：它与项目分组同级，
       * 但不是文件夹——渲染上不给文件夹图标，折叠全部也只作用于项目。
       */
      project: boolean;
    }
  | { kind: 'session'; key: string; session: SessionMeta }
  | { kind: 'more'; key: string; groupId: string; remaining: number };

export interface GroupOptions {
  /** 搜索词（按标题，不区分大小写）。 */
  query?: string;
  /** 只看置顶。 */
  pinnedOnly?: boolean;
  /** 只看未读。 */
  unreadOnly?: boolean;
  /** 已展开全量的分组（默认每组只显示 GROUP_PAGE_SIZE 条）。 */
  expanded?: Record<string, boolean>;
  /** 已折叠的分组（只显示分组头）。 */
  collapsed?: Record<string, boolean>;
}

export interface SessionGroup {
  id: string;
  name: string;
  /** 是否是项目分组；false 只用于「独立任务」。 */
  project: boolean;
  sessions: SessionMeta[];
}

export const UNGROUPED_ID = '__ungrouped__';
export const UNGROUPED_NAME = '任务';

/**
 * groupSessions 按项目分组。
 *
 * 顺序约定：
 *   1. 项目按 /api/projects 的顺序（服务端已按 pinned/updated 排好）；
 *   2. 未归类（没有 projectId 的会话）放最后，名字叫「任务」——
 *      项目是列表的主入口，散落会话沉底，不抢项目的位置；
 *   3. 会话在组内 pinned 优先，其次保持服务端的 updatedAt 顺序。
 *
 * 空项目也保留分组头：手机上「这个项目现在没任务」本身是信息，
 * 而且与 ZCode 手机端的形态一致。
 */
export function groupSessions(
  sessions: SessionMeta[],
  projects: ProjectItem[],
  opts: GroupOptions = {},
): SessionGroup[] {
  const filtered = sessions.filter((s) => matches(s, opts));

  const byProject = new Map<string, SessionMeta[]>();
  const ungrouped: SessionMeta[] = [];
  for (const s of filtered) {
    const pid = s.projectId || '';
    if (!pid) {
      ungrouped.push(s);
      continue;
    }
    const list = byProject.get(pid);
    if (list) list.push(s);
    else byProject.set(pid, [s]);
  }

  const groups: SessionGroup[] = [];
  const hasFilter = Boolean(opts.query || opts.pinnedOnly || opts.unreadOnly);
  for (const p of projects) {
    const list = byProject.get(p.id) ?? [];
    // 搜索/筛选时隐藏空项目，否则一屏全是空分组头。
    if (list.length === 0 && hasFilter) continue;
    groups.push({ id: p.id, name: p.name || p.id, project: true, sessions: sortInGroup(list) });
  }
  // 会话引用了不存在的项目（项目被删/改名）：不要静默丢会话。
  for (const [pid, list] of byProject) {
    if (projects.some((p) => p.id === pid)) continue;
    groups.push({ id: pid, name: pid, project: true, sessions: sortInGroup(list) });
  }
  // 未归类永远垫底：项目分组讲「哪个仓库」，独立任务只是收件箱。
  if (ungrouped.length > 0) {
    groups.push({ id: UNGROUPED_ID, name: UNGROUPED_NAME, project: false, sessions: sortInGroup(ungrouped) });
  }
  return groups;
}

/** buildRows 把分组折成扁平行，供 FlatList 一次渲染。 */
export function buildRows(groups: SessionGroup[], opts: GroupOptions = {}): ListRow[] {
  const rows: ListRow[] = [];
  for (const g of groups) {
    const collapsed = Boolean(opts.collapsed?.[g.id]);
    const limit = opts.expanded?.[g.id] ? g.sessions.length : GROUP_PAGE_SIZE;
    const shown = collapsed ? [] : g.sessions.slice(0, limit);
    const hasMore = !collapsed && g.sessions.length > shown.length;
    rows.push({
      kind: 'group',
      key: `g:${g.id}`,
      groupId: g.id,
      name: g.name,
      count: g.sessions.length,
      collapsed,
      hasMore,
      project: g.project,
    });
    for (const s of shown) {
      rows.push({ kind: 'session', key: `s:${s.id}`, session: s });
    }
    if (hasMore) {
      rows.push({
        kind: 'more',
        key: `m:${g.id}`,
        groupId: g.id,
        remaining: g.sessions.length - shown.length,
      });
    }
  }
  return rows;
}

function timeValue(value?: string): number {
  if (!value) return 0;
  const time = Date.parse(value);
  return Number.isNaN(time) ? 0 : time;
}

/**
 * 组内任务行两层排序（对齐原版 compareTaskListItemsWithRunningFirst）：
 *
 * 1. 置顶优先：CoFellow 的置顶是用户显式偏好；
 * 2. 运行中的会话整体置顶，运行层内按创建时间倒序，**禁止用 updatedAt 决胜**——
 *    运行中的会话每步工具调用都会刷新 updated_at，按它排会让同一批运行中的
 *    任务互相换位（用户看到的「每次调用工具就改顺序」）；
 * 3. 非运行会话按 updatedAt 倒序：最近完成的在前。用户中途给较早的会话发消息
 *    会先进入运行层拍到上面，完成后按新的完成时间回到非运行层。
 *
 * 旧桌面不返回 createdAt：运行层退化为保持服务端顺序（stable sort 返回 0），
 * 不拿 updatedAt 决胜，避免把顺序打乱成 id 倒序。
 */
function sortInGroup(list: SessionMeta[]): SessionMeta[] {
  return [...list].sort((a, b) => {
    const pinnedDelta = Number(!!b.pinned) - Number(!!a.pinned);
    if (pinnedDelta !== 0) return pinnedDelta;
    const aRunning = a.running === true;
    const bRunning = b.running === true;
    if (aRunning !== bRunning) return aRunning ? -1 : 1;
    if (aRunning) {
      const aCreated = timeValue(a.createdAt);
      const bCreated = timeValue(b.createdAt);
      if (aCreated !== bCreated) return bCreated - aCreated;
      if (aCreated === 0) return 0;
      return b.id.localeCompare(a.id);
    }
    const updatedDelta = timeValue(b.updatedAt) - timeValue(a.updatedAt);
    if (updatedDelta !== 0) return updatedDelta;
    return b.id.localeCompare(a.id);
  });
}

function matches(s: SessionMeta, opts: GroupOptions): boolean {
  if (opts.pinnedOnly && !s.pinned) return false;
  if (opts.unreadOnly && !s.unread) return false;
  const q = (opts.query ?? '').trim().toLowerCase();
  if (!q) return true;
  return (s.title || '').toLowerCase().includes(q);
}

/**
 * SessionRowStatus 是会话行首状态槽的取值。各状态互斥，只画一个图标。
 *
 * 与桌面侧栏同一套优先级：运行中/待确认是「现场状态」，压过未读与置顶。
 */
export type SessionRowStatus = 'running' | 'awaiting' | 'unread' | 'pinned' | 'plain';

/**
 * sessionRowStatus 决定行首画什么。
 *
 * 待确认排在运行中之前：等审批时 seat 仍是 running（内核阻塞在审批上），
 * 但用户唯一能推进的动作是去点确认——画转圈会让人觉得它自己在动。
 */
export function sessionRowStatus(session: SessionMeta): SessionRowStatus {
  if (session.awaitingInteraction) return 'awaiting';
  if (session.running) return 'running';
  if (session.unread) return 'unread';
  if (session.pinned) return 'pinned';
  return 'plain';
}

/**
 * sessionActivitySignature 是列表轮询的比对键。
 *
 * 轮询每几秒拉一次 /api/sessions；内容没变就不替换 store，
 * 避免整表重绘（FlatList 每帧重算行样式），也避免覆盖用户正在做的
 * 本地动作（改名/移动提交后紧跟着的旧响应）。
 */
export function sessionActivitySignature(sessions: SessionMeta[]): string {
  return sessions
    .map((s) =>
      [
        s.id,
        s.updatedAt,
        s.messageCount,
        s.unread ? 'u' : '',
        s.pinned ? 'p' : '',
        s.running ? 'r' : '',
        s.awaitingInteraction ? 'a' : '',
      ].join(':'),
    )
    .join('|');
}

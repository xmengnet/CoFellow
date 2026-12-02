import type { ProjectItem, SessionMeta } from '../../types';
import { baseName } from '../../lib/format';

export type GroupMode = 'project' | 'time';

export type SidebarGroupKind = 'project' | 'orphan' | 'tasks' | 'time' | 'archived';

export interface SidebarGroup {
  id: string;
  kind: SidebarGroupKind;
  name: string;
  path?: string;
  project?: ProjectItem;
  orphan?: boolean;
  sessions: SessionMeta[];
  count: number;
}

export interface SidebarModel {
  pinned: SessionMeta[];
  groups: SidebarGroup[];
  archived: SessionMeta[];
  archivedCount: number;
  totalActive: number;
  projectNames: Map<string, string>;
}

export interface SidebarActions {
  selectSession: (id: string) => void;
  startRename: (id: string) => void;
  stopRename: () => void;
  renameSession: (id: string, title: string) => Promise<void>;
  setPinned: (session: SessionMeta, pinned: boolean) => Promise<void>;
  setArchived: (session: SessionMeta, archived: boolean) => Promise<void>;
  moveSession: (session: SessionMeta, projectId: string) => Promise<void>;
  deleteSession: (session: SessionMeta) => void;
  newTask: (project?: ProjectItem) => void;
  newProject: () => void;
  renameProject: (project: ProjectItem) => void;
  toggleProjectPinned: (project: ProjectItem) => Promise<void>;
  deleteProject: (project: ProjectItem) => void;
}

export interface BuildSidebarModelOptions {
  groupMode: GroupMode;
  showArchived: boolean;
}

const TASKS_GROUP_ID = '__tasks__';

function timeValue(value?: string): number {
  if (!value) return 0;
  const time = new Date(value).getTime();
  return Number.isNaN(time) ? 0 : time;
}

function sortSessions(sessions: SessionMeta[]): SessionMeta[] {
  return [...sessions].sort((a, b) => timeValue(b.updatedAt) - timeValue(a.updatedAt));
}

/**
 * 任务行两层排序（对齐原版 compareTaskListItemsWithRunningFirst）：
 *
 * 1. 运行中的会话整体置顶，运行层内按创建时间倒序，**禁止用 updatedAt 决胜**——
 *    运行中的会话每步工具调用都会刷新 updated_at，按它排会让同一批运行中的
 *    任务互相换位（用户看到的「每次调用工具就改顺序」）；
 * 2. 非运行会话按 updatedAt 倒序：最近完成的在前。用户中途给较早的会话发消息
 *    会先进入运行层拍到上面，完成后按新的完成时间回到非运行层。
 *
 * 旧服务端不返回 createdAt：运行层退化为保持原顺序（stable sort 返回 0），
 * 不拿 updatedAt 决胜，避免把顺序打乱成 id 倒序。
 */
function sortSessionsWithRunning(sessions: SessionMeta[]): SessionMeta[] {
  return [...sessions].sort((a, b) => {
    const aRunning = a.running === true;
    const bRunning = b.running === true;
    if (aRunning !== bRunning) return aRunning ? -1 : 1;
    if (aRunning) {
      const aCreated = timeValue(a.createdAt);
      const bCreated = timeValue(b.createdAt);
      if (aCreated !== bCreated) return bCreated - aCreated;
      if (aCreated === 0) return 0;
      // 运行层禁止以 updatedAt 决胜；id 是不会随事件变化的稳定 tie-break。
      return b.id.localeCompare(a.id);
    }
    const updatedDelta = timeValue(b.updatedAt) - timeValue(a.updatedAt);
    if (updatedDelta !== 0) return updatedDelta;
    return b.id.localeCompare(a.id);
  });
}

function orphanName(projectId: string, sessions: SessionMeta[]): string {
  const workspacePath = sessions.find((item) => item.workspacePath)?.workspacePath;
  const base = baseName(workspacePath);
  if (base && base !== '.' && base !== '/') return base;
  if (projectId && !projectId.startsWith('proj_')) return projectId;
  return '项目已移除';
}

function buildTimeGroups(sessions: SessionMeta[], now: Date): SidebarGroup[] {
  const buckets: Array<{ id: string; name: string; sessions: SessionMeta[] }> = [
    { id: 'time:today', name: '今天', sessions: [] },
    { id: 'time:yesterday', name: '昨天', sessions: [] },
    { id: 'time:earlier', name: '更早', sessions: [] },
  ];

  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const yesterday = today - 24 * 60 * 60 * 1000;

  for (const session of sessions) {
    const time = timeValue(session.updatedAt);
    // 无效时间或未来时间都归入「今天」，避免任务从列表里消失。
    if (time >= today) buckets[0].sessions.push(session);
    else if (time >= yesterday) buckets[1].sessions.push(session);
    else buckets[2].sessions.push(session);
  }

  return buckets
    .filter((bucket) => bucket.sessions.length > 0)
    .map((bucket) => ({
      id: bucket.id,
      kind: 'time' as const,
      name: bucket.name,
      sessions: sortSessions(bucket.sessions),
      count: bucket.sessions.length,
    }));
}

export function buildSidebarModel(
  sessions: SessionMeta[],
  projects: ProjectItem[],
  options: BuildSidebarModelOptions
): SidebarModel {
  const active = sessions.filter((session) => !session.archived);
  const archived = sessions.filter((session) => session.archived);
  const pinned = active.filter((session) => session.pinned);
  const rest = active.filter((session) => !session.pinned);

  const projectNames = new Map<string, string>();
  for (const project of projects) projectNames.set(project.id, project.name);

  if (options.groupMode === 'time') {
    return {
      pinned: sortSessions(pinned),
      groups: buildTimeGroups(rest, new Date()),
      archived: sortSessions(archived),
      archivedCount: archived.length,
      totalActive: active.length,
      projectNames,
    };
  }

  const projectGroups = new Map<string, SidebarGroup>();
  for (const project of projects) {
    projectGroups.set(project.id, {
      id: project.id,
      kind: 'project',
      name: project.name,
      path: project.path,
      project,
      sessions: [],
      count: 0,
    });
  }

  const orphanGroups = new Map<string, SidebarGroup>();
  const tasks: SessionMeta[] = [];

  for (const session of rest) {
    if (!session.projectId) {
      tasks.push(session);
      continue;
    }

    const projectGroup = projectGroups.get(session.projectId);
    if (projectGroup) {
      projectGroup.sessions.push(session);
      continue;
    }

    let orphanGroup = orphanGroups.get(session.projectId);
    if (!orphanGroup) {
      const name = orphanName(session.projectId, [session]);
      orphanGroup = {
        id: `orphan:${session.projectId}`,
        kind: 'orphan',
        name,
        path: session.workspacePath,
        orphan: true,
        sessions: [],
        count: 0,
      };
      orphanGroups.set(session.projectId, orphanGroup);
      projectNames.set(session.projectId, name);
    }
    orphanGroup.sessions.push(session);
  }

  // 项目分组顺序固定：置顶优先，其余保持 /api/projects 的服务端顺序
  // （服务端按 sort_order 排，新项目前插）。不能按组内最新会话时间排——
  // 会话运行中每 10s 检查点落盘都会刷新 updated_at，项目分组会跟着反复跳动。
  const sortedProjectGroups = [...projectGroups.values()]
    .map((group) => ({
      ...group,
      sessions: sortSessionsWithRunning(group.sessions),
      count: group.sessions.length,
    }))
    .sort((a, b) => {
      const pinnedDelta = Number(b.project?.pinned ?? false) - Number(a.project?.pinned ?? false);
      return pinnedDelta;
    });

  // 孤儿项目没有创建时间/服务端顺序可依，按名称固定排序，避免随会话活动跳动。
  const sortedOrphanGroups = [...orphanGroups.values()]
    .map((group) => ({
      ...group,
      sessions: sortSessionsWithRunning(group.sessions),
      count: group.sessions.length,
    }))
    .sort((a, b) => a.name.localeCompare(b.name, 'zh-CN'));

  const groups: SidebarGroup[] = [...sortedProjectGroups, ...sortedOrphanGroups];

  if (tasks.length > 0) {
    groups.push({
      id: TASKS_GROUP_ID,
      kind: 'tasks',
      name: '任务',
      sessions: sortSessionsWithRunning(tasks),
      count: tasks.length,
    });
  }

  return {
    pinned: sortSessions(pinned),
    groups,
    archived: sortSessions(archived),
    archivedCount: archived.length,
    totalActive: active.length,
    projectNames,
  };
}

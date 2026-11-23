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

function orphanName(projectId: string, sessions: SessionMeta[]): string {
  const workspacePath = sessions.find((item) => item.workspacePath)?.workspacePath;
  const base = baseName(workspacePath);
  if (base && base !== '.' && base !== '/') return base;
  if (projectId && !projectId.startsWith('proj_')) return projectId;
  return '项目已移除';
}

function groupLatestTime(group: SidebarGroup): number {
  const latestSession = group.sessions.reduce(
    (max, session) => Math.max(max, timeValue(session.updatedAt)),
    0
  );
  return latestSession || timeValue(group.project?.updatedAt);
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

  const sortedProjectGroups = [...projectGroups.values()]
    .map((group) => ({
      ...group,
      sessions: sortSessions(group.sessions),
      count: group.sessions.length,
    }))
    .sort((a, b) => {
      const pinnedDelta = Number(b.project?.pinned ?? false) - Number(a.project?.pinned ?? false);
      if (pinnedDelta !== 0) return pinnedDelta;
      // 空项目排在非空项目之后，避免刚创建的项目把活跃项目挤出视野。
      const emptyDelta = Number(a.sessions.length === 0) - Number(b.sessions.length === 0);
      if (emptyDelta !== 0) return emptyDelta;
      const latestDelta = groupLatestTime(b) - groupLatestTime(a);
      if (latestDelta !== 0) return latestDelta;
      return a.name.localeCompare(b.name, 'zh-CN');
    });

  const sortedOrphanGroups = [...orphanGroups.values()]
    .map((group) => ({
      ...group,
      sessions: sortSessions(group.sessions),
      count: group.sessions.length,
    }))
    .sort((a, b) => groupLatestTime(b) - groupLatestTime(a));

  const groups: SidebarGroup[] = [...sortedProjectGroups, ...sortedOrphanGroups];

  if (tasks.length > 0) {
    groups.push({
      id: TASKS_GROUP_ID,
      kind: 'tasks',
      name: '任务',
      sessions: sortSessions(tasks),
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

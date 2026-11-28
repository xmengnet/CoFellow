import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { CSSProperties, PointerEvent as ReactPointerEvent } from 'react';
import { Plus } from 'lucide-react';
import type { ProjectItem, SessionMeta, SessionSearchHit } from '../../types';
import { api } from '../../services/api';
import { useAppStore } from '../../store/useAppStore';
import type { AppView } from '../../store/useAppStore';
import { ConfirmDialog, SkeletonRows, toast } from '../../ui/primitives';
import { TaskListHeader } from './TaskListHeader';
import { PrimaryNav } from './PrimaryNav';
import { SidebarFooter } from './SidebarFooter';
import { ProjectGroup } from './ProjectGroup';
import { SearchResults } from './SearchResults';
import { SessionRow } from './SessionRow';
import { BuddySection } from './BuddySection';
import { BuddyFormDialog, ProjectFormDialog } from './dialogs';
import {
  buildSidebarModel,
  type GroupMode,
  type SidebarActions,
  type SidebarGroup,
} from './model';
import {
  GROUP_MODE_KEY,
  SHOW_ARCHIVED_KEY,
  SIDEBAR_DEFAULT_WIDTH,
  useCollapsedGroups,
  useSidebarWidth,
  useStoredState,
} from './preferences';

interface SidebarProps {
  open: boolean;
  onClose: () => void;
}

type DialogState =
  | { type: 'create-project' }
  | { type: 'create-buddy' }
  | { type: 'rename-project'; project: ProjectItem }
  | { type: 'delete-project'; project: ProjectItem }
  | { type: 'delete-session'; session: SessionMeta }
  | null;

function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.message ? error.message : fallback;
}

export function Sidebar({ open, onClose }: SidebarProps) {
  const sessions = useAppStore((state) => state.sessions);
  const projects = useAppStore((state) => state.projects);
  const buddies = useAppStore((state) => state.buddies);
  const createBuddy = useAppStore((state) => state.createBuddy);
  const activeSessionId = useAppStore((state) => state.activeSessionId);
  const activeView = useAppStore((state) => state.activeView);
  const sessionsLoading = useAppStore((state) => state.sessionsLoading);
  const projectsLoading = useAppStore((state) => state.projectsLoading);
  const sessionsError = useAppStore((state) => state.sessionsError);
  const projectsError = useAppStore((state) => state.projectsError);
  const setActiveView = useAppStore((state) => state.setActiveView);
  const startDraftSession = useAppStore((state) => state.startDraftSession);
  const loadSessions = useAppStore((state) => state.loadSessions);
  const loadProjects = useAppStore((state) => state.loadProjects);
  const createProject = useAppStore((state) => state.createProject);
  const updateProject = useAppStore((state) => state.updateProject);
  const deleteProject = useAppStore((state) => state.deleteProject);
  const selectSession = useAppStore((state) => state.selectSession);
  const updateSessionMeta = useAppStore((state) => state.updateSessionMeta);
  const deleteSession = useAppStore((state) => state.deleteSession);

  const [groupMode, setGroupMode] = useStoredState<GroupMode>(GROUP_MODE_KEY, 'project');
  const [showArchived, setShowArchived] = useStoredState<boolean>(SHOW_ARCHIVED_KEY, false);
  const [collapsedIds, setCollapsed] = useCollapsedGroups();
  const [width, setWidth] = useSidebarWidth();

  const [searchOpen, setSearchOpen] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const [searchHits, setSearchHits] = useState<SessionSearchHit[]>([]);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState<string | null>(null);
  const [searchNonce, setSearchNonce] = useState(0);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const searchRequestRef = useRef(0);

  const [editingSessionId, setEditingSessionId] = useState<string | null>(null);
  const [dialog, setDialog] = useState<DialogState>(null);

  // 伙伴主会话只从「伙伴」区进入：任务列表里剔除，避免同一条会话出现两次。
  const visibleSessions = useMemo(() => {
    if (buddies.length === 0) return sessions;
    const canonical = new Set(
      buddies.map((buddy) => buddy.canonicalSessionId).filter((id): id is string => !!id)
    );
    if (canonical.size === 0) return sessions;
    return sessions.filter((session) => !canonical.has(session.id));
  }, [sessions, buddies]);

  const model = useMemo(
    () => buildSidebarModel(visibleSessions, projects, { groupMode, showArchived }),
    [visibleSessions, projects, groupMode, showArchived]
  );

  const activeSession = sessions.find((session) => session.id === activeSessionId);

  // 选中任务后自动展开其所属项目，避免用户看到“任务在折叠组里”的困惑。
  useEffect(() => {
    const projectId = activeSession?.projectId;
    if (!projectId) return;
    if (collapsedIds.includes(projectId)) setCollapsed(projectId, false);
  }, [activeSession?.projectId, collapsedIds, setCollapsed]);

  useEffect(() => {
    if (!searchOpen) return;
    const keyword = searchQuery.trim();
    if (!keyword) {
      setSearchHits([]);
      setSearchError(null);
      setSearching(false);
      return;
    }

    const requestId = ++searchRequestRef.current;
    setSearching(true);
    setSearchError(null);
    setSearchHits([]);

    const timer = window.setTimeout(async () => {
      try {
        const hits = await api.searchSessions(keyword, 30);
        if (requestId === searchRequestRef.current) setSearchHits(hits);
      } catch (error) {
        if (requestId === searchRequestRef.current) {
          setSearchError(errorMessage(error, '搜索失败'));
          setSearchHits([]);
        }
      } finally {
        if (requestId === searchRequestRef.current) setSearching(false);
      }
    }, 260);

    return () => window.clearTimeout(timer);
  }, [searchOpen, searchQuery, searchNonce]);

  const closeSearch = useCallback(() => {
    searchRequestRef.current += 1;
    setSearchOpen(false);
    setSearchQuery('');
    setSearchHits([]);
    setSearchError(null);
    setSearching(false);
  }, []);

  const openSearch = useCallback(() => {
    setSearchOpen(true);
    window.setTimeout(() => searchInputRef.current?.focus(), 0);
  }, []);

  const handleNewTask = useCallback(
    (project?: ProjectItem) => {
      startDraftSession(project);
      onClose();
    },
    [onClose, startDraftSession]
  );

  const handleSelectSession = useCallback(
    async (id: string) => {
      setActiveView('chat');
      try {
        await selectSession(id);
        onClose();
      } catch (error) {
        toast(errorMessage(error, '打开任务失败'), 'error');
      }
    },
    [onClose, selectSession, setActiveView]
  );

  const handleCreateBuddy = useCallback(
    async (name: string, description: string) => {
      const buddy = await createBuddy(name, description);
      toast(`伙伴「${buddy.displayName}」已创建`);
      if (buddy.canonicalSessionId) await handleSelectSession(buddy.canonicalSessionId);
    },
    [createBuddy, handleSelectSession]
  );

  const handleRenameSession = useCallback(
    async (id: string, title: string) => {
      try {
        await updateSessionMeta(id, { title });
      } catch (error) {
        toast(errorMessage(error, '重命名失败'), 'error');
      } finally {
        setEditingSessionId(null);
      }
    },
    [updateSessionMeta]
  );

  const handleSetPinned = useCallback(
    async (session: SessionMeta, pinned: boolean) => {
      try {
        await updateSessionMeta(session.id, { pinned });
      } catch (error) {
        toast(errorMessage(error, pinned ? '置顶失败' : '取消置顶失败'), 'error');
      }
    },
    [updateSessionMeta]
  );

  const handleSetArchived = useCallback(
    async (session: SessionMeta, archived: boolean) => {
      try {
        await updateSessionMeta(session.id, { archived });
        toast(archived ? '已归档' : '已取消归档');
      } catch (error) {
        toast(errorMessage(error, archived ? '归档失败' : '取消归档失败'), 'error');
      }
    },
    [updateSessionMeta]
  );

  const handleMoveSession = useCallback(
    async (session: SessionMeta, projectId: string) => {
      try {
        await updateSessionMeta(session.id, { projectId });
        const target = projectId
          ? projects.find((project) => project.id === projectId)?.name || '项目'
          : '任务';
        toast(`已移动到 ${target}`);
      } catch (error) {
        toast(errorMessage(error, '移动任务失败'), 'error');
      }
    },
    [projects, updateSessionMeta]
  );

  const handleToggleProjectPinned = useCallback(
    async (project: ProjectItem) => {
      try {
        await updateProject(project.id, { pinned: !project.pinned });
      } catch (error) {
        toast(errorMessage(error, '更新项目失败'), 'error');
      }
    },
    [updateProject]
  );

  const actions: SidebarActions = useMemo(
    () => ({
      selectSession: (id) => {
        void handleSelectSession(id);
      },
      startRename: (id) => setEditingSessionId(id),
      stopRename: () => setEditingSessionId(null),
      renameSession: handleRenameSession,
      setPinned: handleSetPinned,
      setArchived: handleSetArchived,
      moveSession: handleMoveSession,
      deleteSession: (session) => setDialog({ type: 'delete-session', session }),
      newTask: (project) => {
        void handleNewTask(project);
      },
      newProject: () => setDialog({ type: 'create-project' }),
      renameProject: (project) => setDialog({ type: 'rename-project', project }),
      toggleProjectPinned: handleToggleProjectPinned,
      deleteProject: (project) => setDialog({ type: 'delete-project', project }),
    }),
    [
      handleMoveSession,
      handleNewTask,
      handleRenameSession,
      handleSetArchived,
      handleSetPinned,
      handleToggleProjectPinned,
    ]
  );

  useEffect(() => {
    const handler = (event: KeyboardEvent) => {
      if (event.defaultPrevented) return;
      const commandKey = event.metaKey || event.ctrlKey;

      if (commandKey && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        openSearch();
        return;
      }

      if (commandKey && event.key.toLowerCase() === 'n') {
        event.preventDefault();
        void handleNewTask();
        return;
      }

      if (event.key === 'Escape' && searchOpen) {
        event.preventDefault();
        closeSearch();
      }
    };

    window.addEventListener('keydown', handler);
    return () => window.removeEventListener('keydown', handler);
  }, [closeSearch, handleNewTask, openSearch, searchOpen]);

  const handleResizeStart = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (window.matchMedia('(max-width: 900px)').matches) return;
    event.preventDefault();
    const startX = event.clientX;
    const startWidth = width;

    const handleMove = (moveEvent: PointerEvent) => {
      setWidth(startWidth + moveEvent.clientX - startX);
    };
    const handleUp = () => {
      document.body.style.cursor = '';
      window.removeEventListener('pointermove', handleMove);
      window.removeEventListener('pointerup', handleUp);
    };

    document.body.style.cursor = 'col-resize';
    window.addEventListener('pointermove', handleMove);
    window.addEventListener('pointerup', handleUp);
  };

  const handleToggleGroup = (id: string) => {
    setCollapsed(id, !collapsedIds.includes(id));
  };

  const handleRefresh = () => {
    void Promise.all([loadSessions(), loadProjects()]);
  };

  const handleNavigate = (view: AppView) => {
    setActiveView(view);
    onClose();
  };

  const isLoading =
    (sessionsLoading && sessions.length === 0) || (projectsLoading && projects.length === 0);
  const loadError =
    sessions.length === 0 && projects.length === 0 ? sessionsError || projectsError : null;

  const archivedGroup: SidebarGroup = {
    id: '__archived__',
    kind: 'archived',
    name: '已归档',
    sessions: model.archived,
    count: model.archivedCount,
  };

  const projectDialogMode =
    dialog?.type === 'create-project'
      ? 'create'
      : dialog?.type === 'rename-project'
        ? 'rename'
        : null;
  const deleteSessionTarget = dialog?.type === 'delete-session' ? dialog.session : null;
  const deleteProjectTarget = dialog?.type === 'delete-project' ? dialog.project : null;

  const sidebarStyle = { '--sidebar-width': `${width}px` } as CSSProperties;

  return (
    <aside className="app-sidebar" data-open={open} style={sidebarStyle}>
      <div
        className="app-sidebar__resizer"
        title="拖动调整侧栏宽度，双击恢复默认"
        onDoubleClick={() => setWidth(SIDEBAR_DEFAULT_WIDTH)}
        onPointerDown={handleResizeStart}
      />

      <PrimaryNav
        activeView={activeView}
        onNavigate={handleNavigate}
        onNewTask={() => {
          void handleNewTask();
        }}
      />

      <BuddySection
        buddies={buddies}
        activeSessionId={activeSessionId}
        onCreate={() => setDialog({ type: 'create-buddy' })}
        onOpen={(buddy) => {
          if (buddy.canonicalSessionId) void handleSelectSession(buddy.canonicalSessionId);
        }}
      />

      <TaskListHeader
        count={model.totalActive}
        groupMode={groupMode}
        searchInputRef={searchInputRef}
        searchOpen={searchOpen}
        searchQuery={searchQuery}
        searching={searching}
        showArchived={showArchived}
        onCloseSearch={closeSearch}
        onGroupModeChange={setGroupMode}
        onNewProject={() => setDialog({ type: 'create-project' })}
        onOpenSearch={openSearch}
        onRefresh={handleRefresh}
        onSearchQueryChange={setSearchQuery}
        onToggleArchived={() => setShowArchived((value) => !value)}
      />

      <div className="app-sidebar__scroll">
        {searchOpen ? (
          <SearchResults
            error={searchError}
            hits={searchHits}
            loading={searching}
            projectNames={model.projectNames}
            query={searchQuery}
            onRetry={() => setSearchNonce((value) => value + 1)}
            onSelect={(id) => {
              closeSearch();
              void handleSelectSession(id);
            }}
          />
        ) : isLoading ? (
          <SkeletonRows rows={6} />
        ) : loadError ? (
          <div className="ui-empty-state">
            <span className="ui-empty-state__title">任务列表加载失败</span>
            <span className="ui-empty-state__hint">{loadError}</span>
            <button className="ui-button ui-button--ghost" type="button" onClick={handleRefresh}>
              重试
            </button>
          </div>
        ) : (
          <>
            {model.pinned.length > 0 && (
              <div className="app-sidebar__section">
                <div className="ui-section-header">
                  <span className="ui-section-title">置顶</span>
                  <span className="ui-section-count">{model.pinned.length}</span>
                </div>
                <div className="ui-group-children ui-group-children--flat">
                  {model.pinned.map((session) => (
                    <SessionRow
                      actions={actions}
                      active={session.id === activeSessionId}
                      editing={session.id === editingSessionId}
                      key={session.id}
                      projectName={model.projectNames.get(session.projectId || '')}
                      projects={projects}
                      session={session}
                    />
                  ))}
                </div>
              </div>
            )}

            {model.groups.map((group) => (
              <ProjectGroup
                actions={actions}
                activeSessionId={activeSessionId}
                collapsed={collapsedIds.includes(group.id)}
                editingSessionId={editingSessionId}
                group={group}
                key={group.id}
                projectNames={model.projectNames}
                projects={projects}
                showProjectMeta={groupMode === 'time'}
                onToggle={() => handleToggleGroup(group.id)}
              />
            ))}

            {showArchived && model.archivedCount > 0 && (
              <ProjectGroup
                actions={actions}
                activeSessionId={activeSessionId}
                collapsed={collapsedIds.includes(archivedGroup.id)}
                editingSessionId={editingSessionId}
                group={archivedGroup}
                projectNames={model.projectNames}
                projects={projects}
                onToggle={() => handleToggleGroup(archivedGroup.id)}
              />
            )}

            {!isLoading && !loadError && model.totalActive === 0 && model.groups.length === 0 && (
              <div className="ui-empty-state">
                <span className="ui-empty-state__title">还没有任务</span>
                <span className="ui-empty-state__hint">新建一个任务，或先创建一个项目。</span>
                <button
                  className="ui-button ui-button--primary"
                  type="button"
                  onClick={() => {
                    void handleNewTask();
                  }}
                >
                  <Plus size={14} />
                  新建任务
                </button>
              </div>
            )}
          </>
        )}
      </div>

      <SidebarFooter activeView={activeView} onNavigate={handleNavigate} />

      <BuddyFormDialog
        open={dialog?.type === 'create-buddy'}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) setDialog(null);
        }}
        onSubmit={handleCreateBuddy}
      />

      <ProjectFormDialog
        mode={projectDialogMode ?? 'create'}
        open={projectDialogMode !== null}
        project={dialog?.type === 'rename-project' ? dialog.project : undefined}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) setDialog(null);
        }}
        onSubmit={async (name, path) => {
          if (dialog?.type === 'create-project') {
            await createProject(name, path || undefined);
            toast('项目已创建');
            return;
          }
          if (dialog?.type === 'rename-project') {
            await updateProject(dialog.project.id, { name });
            toast('项目已重命名');
          }
        }}
      />

      <ConfirmDialog
        danger
        confirmLabel="删除任务"
        description={
          deleteSessionTarget
            ? `将永久删除「${deleteSessionTarget.title || '未命名任务'}」及其消息记录。`
            : undefined
        }
        open={deleteSessionTarget !== null}
        title="删除任务"
        onOpenChange={(nextOpen) => {
          if (!nextOpen) setDialog(null);
        }}
        onConfirm={async () => {
          if (!deleteSessionTarget) return;
          await deleteSession(deleteSessionTarget.id);
          toast('任务已删除');
        }}
      />

      <ConfirmDialog
        danger
        confirmLabel="删除项目"
        description={
          deleteProjectTarget
            ? `删除「${deleteProjectTarget.name}」后，项目中的任务不会删除，会出现在「项目已移除」组。`
            : undefined
        }
        open={deleteProjectTarget !== null}
        title="删除项目"
        onOpenChange={(nextOpen) => {
          if (!nextOpen) setDialog(null);
        }}
        onConfirm={async () => {
          if (!deleteProjectTarget) return;
          await deleteProject(deleteProjectTarget.id);
          toast('项目已删除，任务已保留');
        }}
      />
    </aside>
  );
}

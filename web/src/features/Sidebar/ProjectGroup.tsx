import type { KeyboardEvent } from 'react';
import {
  Archive,
  CalendarClock,
  ChevronRight,
  Edit2,
  Folder,
  FolderOpen,
  Inbox,
  MoreHorizontal,
  Pin,
  PinOff,
  Plus,
  Trash2,
} from 'lucide-react';
import type { ProjectItem, SessionMeta } from '../../types';
import { DropdownMenu, IconButton } from '../../ui/primitives';
import type { MenuEntry } from '../../ui/primitives';
import type { SidebarActions, SidebarGroup } from './model';
import { SessionRow } from './SessionRow';

interface ProjectGroupProps {
  group: SidebarGroup;
  collapsed: boolean;
  activeSessionId: string | null;
  editingSessionId: string | null;
  projects: ProjectItem[];
  projectNames: Map<string, string>;
  actions: SidebarActions;
  onToggle: () => void;
  showProjectMeta?: boolean;
}

function groupIcon(group: SidebarGroup, collapsed: boolean) {
  switch (group.kind) {
    case 'project':
    case 'orphan':
      return collapsed ? <Folder size={15} strokeWidth={1.5} /> : <FolderOpen size={15} strokeWidth={1.5} />;
    case 'tasks':
      return <Inbox size={15} strokeWidth={1.5} />;
    case 'time':
      return <CalendarClock size={15} strokeWidth={1.5} />;
    case 'archived':
      return <Archive size={15} strokeWidth={1.5} />;
    default:
      return <Folder size={15} strokeWidth={1.5} />;
  }
}

export function ProjectGroup({
  group,
  collapsed,
  activeSessionId,
  editingSessionId,
  projects,
  projectNames,
  actions,
  onToggle,
  showProjectMeta,
}: ProjectGroupProps) {
  const isTree = group.kind === 'project' || group.kind === 'orphan';
  const project = group.project;
  const isProject = Boolean(project);

  const projectMenu: MenuEntry[] = project
    ? [
        {
          type: 'item',
          key: 'new-task',
          label: '新建任务',
          icon: <Plus size={14} />,
          onClick: () => actions.newTask(project),
        },
        {
          type: 'item',
          key: 'rename',
          label: '重命名项目',
          icon: <Edit2 size={14} />,
          onClick: () => actions.renameProject(project),
        },
        { type: 'separator', key: 'separator-pin' },
        {
          type: 'item',
          key: 'pin',
          label: project.pinned ? '取消置顶' : '置顶项目',
          icon: project.pinned ? <PinOff size={14} /> : <Pin size={14} />,
          onClick: () => {
            void actions.toggleProjectPinned(project);
          },
        },
        { type: 'separator', key: 'separator-delete' },
        {
          type: 'item',
          key: 'delete',
          label: '删除项目',
          icon: <Trash2 size={14} />,
          danger: true,
          onClick: () => actions.deleteProject(project),
        },
      ]
    : [];

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      onToggle();
    }
  };

  const descriptionFor = (session: SessionMeta): string | undefined => {
    if (!showProjectMeta) return undefined;
    if (!session.projectId) return '任务';
    return projectNames.get(session.projectId) || '项目已移除';
  };

  return (
    <section className="ui-group">
      <div
        aria-expanded={!collapsed}
        className="ui-group-header"
        data-collapsed={collapsed}
        data-orphan={group.orphan || undefined}
        role="button"
        tabIndex={0}
        title={group.orphan ? '原项目已删除，任务仍保留' : undefined}
        onClick={onToggle}
        onKeyDown={handleKeyDown}
      >
        <ChevronRight className="ui-group-header__chevron" size={14} />
        <span className="ui-group-header__icon">{groupIcon(group, collapsed)}</span>
        <span className="ui-group-header__name">{group.name}</span>
        {project?.pinned && <Pin className="ui-group-header__pin" size={11} />}
        <span className="ui-group-header__count">{group.count}</span>
        {(isProject || group.kind === 'tasks') && (
          <span
            className="ui-group-header__actions"
            onClick={(event) => event.stopPropagation()}
            onKeyDown={(event) => event.stopPropagation()}
          >
            <IconButton
              label={group.kind === 'tasks' ? '新建任务' : '在此项目中新建任务'}
              onClick={() => actions.newTask(project)}
            >
              <Plus size={14} />
            </IconButton>
            {project && (
              <DropdownMenu
                items={projectMenu}
                label="项目操作"
                trigger={<MoreHorizontal size={14} />}
              />
            )}
          </span>
        )}
      </div>

      {!collapsed && (
        <div
          className={[
            'ui-group-children',
            isTree && 'ui-group-children--tree',
            group.kind === 'archived' && 'ui-group-children--flat',
          ]
            .filter(Boolean)
            .join(' ')}
        >
          {group.sessions.map((session) => (
            <SessionRow
              actions={actions}
              active={session.id === activeSessionId}
              editing={session.id === editingSessionId}
              key={session.id}
              description={descriptionFor(session)}
              projectName={
                isTree ? group.name : projectNames.get(session.projectId || '')
              }
              projects={projects}
              session={session}
            />
          ))}

          {group.sessions.length === 0 && project && (
            <button
              className="ui-group-empty"
              title={`在 ${group.name} 中新建任务`}
              type="button"
              onClick={() => actions.newTask(project)}
            >
              <Plus size={14} />
              新建任务
            </button>
          )}
        </div>
      )}
    </section>
  );
}

import { useEffect, useRef, useState } from 'react';
import {
  Archive,
  ArchiveRestore,
  FolderInput,
  MoreHorizontal,
  Pencil,
  Pin,
  PinOff,
  Trash2,
} from 'lucide-react';
import type { ProjectItem, SessionMeta } from '../../types';
import { cleanSessionTitle, formatRelativeTime } from '../../lib/format';
import { DropdownMenu, NavRow } from '../../ui/primitives';
import type { MenuEntry } from '../../ui/primitives';
import type { SidebarActions } from './model';

interface SessionRowProps {
  session: SessionMeta;
  active: boolean;
  editing: boolean;
  projectName?: string;
  description?: string;
  projects: ProjectItem[];
  actions: SidebarActions;
}

export function SessionRow({
  session,
  active,
  editing,
  projectName,
  description,
  projects,
  actions,
}: SessionRowProps) {
  const title = cleanSessionTitle(session.title, projectName);
  const [draft, setDraft] = useState(title);
  const cancelled = useRef(false);

  useEffect(() => {
    if (!editing) return;
    setDraft(title);
    cancelled.current = false;
  }, [editing, title]);

  if (editing) {
    return (
      <div className="ui-nav-row" data-active={active || undefined}>
        <input
          autoFocus
          className="ui-inline-rename"
          value={draft}
          onBlur={() => {
            if (cancelled.current) {
              cancelled.current = false;
              return;
            }
            const next = draft.trim();
            if (!next || next === title) {
              actions.stopRename();
              return;
            }
            void actions.renameSession(session.id, next);
          }}
          onChange={(event) => setDraft(event.target.value)}
          onClick={(event) => event.stopPropagation()}
          onKeyDown={(event) => {
            if (event.key === 'Enter') {
              event.preventDefault();
              event.currentTarget.blur();
            }
            if (event.key === 'Escape') {
              event.preventDefault();
              cancelled.current = true;
              actions.stopRename();
            }
          }}
        />
      </div>
    );
  }

  const moveItems: MenuEntry[] = [
    ...projects.map((project) => ({
      type: 'item' as const,
      key: `move-${project.id}`,
      label: project.name,
      checked: session.projectId === project.id,
      disabled: session.projectId === project.id,
      onClick: () => {
        void actions.moveSession(session, project.id);
      },
    })),
    ...(projects.length > 0
      ? [{ type: 'separator' as const, key: 'move-separator' }]
      : []),
    {
      type: 'item' as const,
      key: 'move-none',
      label: '任务（未归类）',
      checked: !session.projectId,
      disabled: !session.projectId,
      onClick: () => {
        void actions.moveSession(session, '');
      },
    },
  ];

  const menuItems: MenuEntry[] = [
    {
      type: 'item',
      key: 'rename',
      label: '重命名',
      icon: <Pencil size={14} />,
      onClick: () => actions.startRename(session.id),
    },
    {
      type: 'item',
      key: 'pin',
      label: session.pinned ? '取消置顶' : '置顶',
      icon: session.pinned ? <PinOff size={14} /> : <Pin size={14} />,
      onClick: () => {
        void actions.setPinned(session, !session.pinned);
      },
    },
    {
      type: 'submenu',
      key: 'move',
      label: '移动到项目',
      icon: <FolderInput size={14} />,
      items: moveItems,
    },
    { type: 'separator', key: 'separator-archive' },
    {
      type: 'item',
      key: 'archive',
      label: session.archived ? '取消归档' : '归档',
      icon: session.archived ? <ArchiveRestore size={14} /> : <Archive size={14} />,
      onClick: () => {
        void actions.setArchived(session, !session.archived);
      },
    },
    { type: 'separator', key: 'separator-delete' },
    {
      type: 'item',
      key: 'delete',
      label: '删除',
      icon: <Trash2 size={14} />,
      danger: true,
      onClick: () => actions.deleteSession(session),
    },
  ];

  return (
    <NavRow
      actions={
        <DropdownMenu
          items={menuItems}
          label="任务操作"
          trigger={<MoreHorizontal size={14} />}
        />
      }
      active={active}
      description={description}
      meta={<span>{formatRelativeTime(session.updatedAt)}</span>}
      twoLine={Boolean(description)}
      title={
        session.pinned ? (
          <span className="ui-nav-row__title--pinned">
            <Pin className="ui-nav-row__pin" size={11} />
            <span className="ui-nav-row__title-text">{title}</span>
          </span>
        ) : (
          title
        )
      }
      onClick={() => actions.selectSession(session.id)}
      onDoubleClick={() => actions.startRename(session.id)}
    />
  );
}

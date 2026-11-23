import type { RefObject } from 'react';
import {
  ChevronDown,
  Loader2,
  Plus,
  RefreshCw,
  Search,
  SlidersHorizontal,
  X,
} from 'lucide-react';
import { DropdownMenu, IconButton } from '../../ui/primitives';
import type { MenuEntry } from '../../ui/primitives';
import type { GroupMode } from './model';

interface TaskListHeaderProps {
  count: number;
  searchOpen: boolean;
  searchQuery: string;
  searching: boolean;
  searchInputRef: RefObject<HTMLInputElement | null>;
  groupMode: GroupMode;
  showArchived: boolean;
  onSearchQueryChange: (value: string) => void;
  onOpenSearch: () => void;
  onCloseSearch: () => void;
  onGroupModeChange: (mode: GroupMode) => void;
  onToggleArchived: () => void;
  onNewProject: () => void;
  onRefresh: () => void;
}

export function TaskListHeader({
  count,
  searchOpen,
  searchQuery,
  searching,
  searchInputRef,
  groupMode,
  showArchived,
  onSearchQueryChange,
  onOpenSearch,
  onCloseSearch,
  onGroupModeChange,
  onToggleArchived,
  onNewProject,
  onRefresh,
}: TaskListHeaderProps) {
  const viewItems: MenuEntry[] = [
    {
      type: 'item',
      key: 'view-project',
      label: '按项目',
      checked: groupMode === 'project',
      onClick: () => onGroupModeChange('project'),
    },
    {
      type: 'item',
      key: 'view-time',
      label: '按时间',
      checked: groupMode === 'time',
      onClick: () => onGroupModeChange('time'),
    },
  ];

  const filterItems: MenuEntry[] = [
    {
      type: 'item',
      key: 'show-archived',
      label: '显示已归档',
      checked: showArchived,
      onClick: onToggleArchived,
    },
    { type: 'separator', key: 'filter-separator' },
    {
      type: 'item',
      key: 'refresh',
      label: '刷新列表',
      icon: <RefreshCw size={14} />,
      onClick: onRefresh,
    },
  ];

  return (
    <div className="app-sidebar__section">
      <div className="ui-section-header">
        <span className="ui-section-title">任务列表</span>
        {count > 0 && <span className="ui-section-count">{count}</span>}
        <span className="ui-section-actions">
          <IconButton
            active={searchOpen}
            label={searchOpen ? '关闭搜索' : '搜索任务'}
            onClick={searchOpen ? onCloseSearch : onOpenSearch}
          >
            <Search size={15} />
          </IconButton>
          <DropdownMenu
            items={filterItems}
            label="筛选与刷新"
            trigger={<SlidersHorizontal size={15} />}
          />
        </span>
      </div>

      {searchOpen ? (
        <div className="ui-search-field">
          <Search className="ui-search-field__icon" size={14} />
          <input
            ref={searchInputRef}
            className="ui-search-field__input"
            placeholder="搜索任务标题或正文…"
            value={searchQuery}
            onChange={(event) => onSearchQueryChange(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Escape') {
                event.preventDefault();
                onCloseSearch();
              }
            }}
          />
          {searching && <Loader2 className="ui-search-field__spinner" size={13} />}
          <IconButton
            label={searchQuery ? '清空搜索' : '关闭搜索'}
            onClick={searchQuery ? () => onSearchQueryChange('') : onCloseSearch}
          >
            <X size={14} />
          </IconButton>
        </div>
      ) : (
        <div className="ui-view-row">
          <DropdownMenu
            align="start"
            items={viewItems}
            label="切换视图"
            trigger={
              <>
                {groupMode === 'project' ? '项目' : '时间'}
                <ChevronDown size={12} />
              </>
            }
            triggerClassName="ui-view-trigger"
          />
          <span className="ui-view-row__spacer" />
          <IconButton label="新建项目" onClick={onNewProject}>
            <Plus size={14} />
          </IconButton>
        </div>
      )}
    </div>
  );
}

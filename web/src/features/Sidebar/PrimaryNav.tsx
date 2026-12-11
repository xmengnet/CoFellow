import { Laptop, Settings, SquarePen } from 'lucide-react';
import type { AppView } from '../../store/useAppStore';
import { useAppStore } from '../../store/useAppStore';
import { shortcutLabel } from '../../lib/format';
import { NavRow } from '../../ui/primitives';

interface PrimaryNavProps {
  activeView: AppView;
  onNavigate: (view: AppView) => void;
  onNewTask: () => void;
}

/**
 * PrimaryNav 是侧栏顶部：主机行（含设置入口）+ 新建任务。
 *
 * 以手机端为准：Web 不再把「自动化 / 使用统计 / 长期记忆 / 知识库 / 归档任务 /
 * 插件市场」放在顶层，它们改为设置页里的分组条目（shared/navigation）。
 * 这样 Web 的桌面侧栏与手机端会话列表页是同一套信息架构。
 */
export function PrimaryNav({ onNavigate, onNewTask }: PrimaryNavProps) {
  const hostname = useAppStore((state) => state.hostname);
  const connection = useAppStore((state) => state.connection);
  const online = connection === 'online';

  return (
    <nav className="app-sidebar__nav">
      {/* 主机行：回答「连的是哪台电脑」，右侧是设置入口（手机端同位置）。 */}
      <div className="app-sidebar__host-row">
        <span className="app-sidebar__host-icon">
          <Laptop size={18} strokeWidth={1.75} />
        </span>
        <span className="app-sidebar__host-name" title={hostname || '本地工作区'}>
          {hostname || '本地工作区'}
        </span>
        <span
          aria-label={online ? '在线' : '离线'}
          className="app-sidebar__host-dot"
          data-online={online || undefined}
        />
        <button
          aria-label="设置"
          className="app-sidebar__host-settings"
          onClick={() => onNavigate('settings')}
          title="设置"
          type="button"
        >
          <Settings size={17} />
        </button>
      </div>

      <NavRow
        icon={<SquarePen size={18} strokeWidth={1.75} />}
        meta={<span className="ui-kbd">{shortcutLabel('N')}</span>}
        title="新建任务"
        onClick={onNewTask}
      />
    </nav>
  );
}

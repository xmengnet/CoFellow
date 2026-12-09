import {
  Archive,
  BarChart3,
  BookOpen,
  Brain,
  CalendarClock,
  Laptop,
  SquarePen,
  Store,
} from 'lucide-react';
import type { AppView } from '../../store/useAppStore';
import { useAppStore } from '../../store/useAppStore';
import { shortcutLabel } from '../../lib/format';
import { useIsMobile } from '../../lib/useMediaQuery';
import { NavRow } from '../../ui/primitives';

interface PrimaryNavProps {
  activeView: AppView;
  onNavigate: (view: AppView) => void;
  onNewTask: () => void;
}

const VIEW_ITEMS: Array<{ view: AppView; label: string; icon: typeof BarChart3 }> = [
  { view: 'automations', label: '自动化', icon: CalendarClock },
  { view: 'usage', label: '使用统计', icon: BarChart3 },
  { view: 'memory', label: '长期记忆', icon: Brain },
  { view: 'knowledge', label: '知识库', icon: BookOpen },
  { view: 'archives', label: '归档任务', icon: Archive },
  { view: 'plugins', label: '插件市场', icon: Store },
];

export function PrimaryNav({ activeView, onNavigate, onNewTask }: PrimaryNavProps) {
  const hostname = useAppStore((state) => state.hostname);
  const isMobile = useIsMobile();

  return (
    <nav className="app-sidebar__nav">
      {/*
        手机端在导航最上方显示主机名，用来回答「我现在连的是哪台电脑」。
        手机上可能同时配了多台桌面，而列表页没有任何其他地方能区分它们；
        桌面端不需要——它本来就跑在那台机器上。
        主机名取不到（老版本后端 / 离线无缓存）时整行不渲染，而不是显示
        「未知主机」：一行占位文字比不显示更容易让人以为连错了机器。
      */}
      {isMobile && hostname && (
        <NavRow
          className="app-sidebar__host"
          disabled
          icon={<Laptop size={18} strokeWidth={1.75} />}
          meta={<span className="app-sidebar__host-badge">已连接</span>}
          title={hostname}
        />
      )}
      <NavRow
        icon={<SquarePen size={18} strokeWidth={1.75} />}
        meta={<span className="ui-kbd">{shortcutLabel('N')}</span>}
        title="新建任务"
        onClick={onNewTask}
      />
      {VIEW_ITEMS.map(({ view, label, icon: Icon }) => (
        <NavRow
          active={activeView === view}
          icon={<Icon size={18} strokeWidth={1.75} />}
          key={view}
          title={label}
          onClick={() => onNavigate(view)}
        />
      ))}
    </nav>
  );
}

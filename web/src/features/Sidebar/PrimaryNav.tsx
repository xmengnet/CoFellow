import { BarChart3, Brain, CalendarClock, SquarePen, Store } from 'lucide-react';
import type { AppView } from '../../store/useAppStore';
import { shortcutLabel } from '../../lib/format';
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
  { view: 'plugins', label: '插件市场', icon: Store },
];

export function PrimaryNav({ activeView, onNavigate, onNewTask }: PrimaryNavProps) {
  return (
    <nav className="app-sidebar__nav">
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

import { Fragment } from 'react';
import {
  Archive,
  Bell,
  BookOpen,
  Brain,
  CalendarClock,
  ChartBar,
  ChevronRight,
  Cpu,
  Laptop,
  Palette,
  Plug,
  ScrollText,
  Server,
  Sparkles,
  Store,
} from 'lucide-react';
import { settingsGroupsFor, type SettingsTarget } from '@shared/navigation';
import { useAppStore } from '../../store/useAppStore';
import './settings.css';

const ICONS: Record<string, React.ComponentType<{ size?: number; strokeWidth?: number }>> = {
  palette: Palette,
  bell: Bell,
  cpu: Cpu,
  sparkles: Sparkles,
  plug: Plug,
  brain: Brain,
  'book-open': BookOpen,
  'calendar-clock': CalendarClock,
  'chart-bar': ChartBar,
  archive: Archive,
  'scroll-text': ScrollText,
  server: Server,
  store: Store,
};

/**
 * SettingsHome 是设置首页：设备概览 + 分组入口。
 *
 * 以手机端为准：分组、标签与顺序来自 shared/navigation（手机设置页读同一份）。
 * 这里只负责把 target 交给外层（子页或 AppView），不再自己判断页面归属。
 */
export function SettingsHome({ onOpen }: { onOpen(target: SettingsTarget): void }) {
  const hostname = useAppStore((state) => state.hostname);
  const connection = useAppStore((state) => state.connection);
  const workspace = useAppStore((state) => state.activeSnapshot?.session?.workspacePath || '');
  const groups = settingsGroupsFor('web');

  return (
    <div className="settings-home">
      <header className="settings-home__head">
        <div>
          <div className="settings-home__title">设置</div>
          <div className="settings-home__subtitle">主机、偏好、Agent 与数据</div>
        </div>
      </header>

      <div className="settings-home__body">
        <section className="settings-home__section">
          <div className="settings-home__section-title">设备</div>
          <div className="settings-home__card">
            <div className="settings-home__row settings-home__row--static">
              <span className="settings-home__icon">
                <Laptop size={18} strokeWidth={1.75} />
              </span>
              <span className="settings-home__row-main">
                <span className="settings-home__row-label">{hostname || '本地工作区'}</span>
                <span className="settings-home__row-desc">
                  {connection === 'online'
                    ? '已连接'
                    : connection === 'reconnecting'
                      ? '正在重连…'
                      : '离线，看到的可能是旧数据'}
                </span>
              </span>
            </div>
            {workspace && (
              <>
                <div className="settings-home__divider" />
                <div className="settings-home__row settings-home__row--static">
                  <span className="settings-home__row-main">
                    <span className="settings-home__row-label">当前工作区</span>
                    <span className="settings-home__row-desc" title={workspace}>
                      {workspace}
                    </span>
                  </span>
                </div>
              </>
            )}
          </div>
        </section>

        {groups.map((group) => (
          <section className="settings-home__section" key={group.id}>
            <div className="settings-home__section-title">{group.title}</div>
            <div className="settings-home__card">
              {group.entries.map((entry, index) => {
                const Icon = ICONS[entry.icon];
                return (
                  <Fragment key={entry.id}>
                    {index > 0 && <div className="settings-home__divider" />}
                    <button
                      className="settings-home__row"
                      onClick={() => onOpen(entry.target)}
                      type="button"
                    >
                      <span className="settings-home__icon">
                        {Icon ? <Icon size={18} strokeWidth={1.75} /> : null}
                      </span>
                      <span className="settings-home__row-main">
                        <span className="settings-home__row-label">{entry.label}</span>
                        <span className="settings-home__row-desc">{entry.description}</span>
                      </span>
                      <ChevronRight className="settings-home__chevron" size={16} />
                    </button>
                  </Fragment>
                );
              })}
            </div>
          </section>
        ))}
      </div>
    </div>
  );
}

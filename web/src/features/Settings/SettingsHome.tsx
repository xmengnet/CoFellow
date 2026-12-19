import { Fragment, useEffect, useState } from 'react';
import {
  Archive,
  Bell,
  BookOpen,
  Brain,
  CalendarClock,
  ChartBar,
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
import { api } from '../../services/api';
import { SettingsDivider, SettingsPage, SettingsRow, SettingsSection } from './ui';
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

interface SystemInfo {
  hostname?: string;
  version?: string;
  os?: string;
  osId?: string;
  osName?: string;
  arch?: string;
  workspacePath?: string;
}

/**
 * SettingsHome 是设置首页：设备概览 + 分组入口。
 *
 * 以手机端为准：分组、标签与顺序来自 shared/navigation（手机设置页读同一份），
 * 设备卡字段与手机端同源（/api/system）。这里只负责把 target 交给外层
 * （子页或 AppView），不再自己判断页面归属。
 */
export function SettingsHome({ onOpen }: { onOpen(target: SettingsTarget): void }) {
  const hostname = useAppStore((state) => state.hostname);
  const connection = useAppStore((state) => state.connection);
  const workspace = useAppStore((state) => state.activeSnapshot?.session?.workspacePath || '');
  const [system, setSystem] = useState<SystemInfo | null>(null);
  const groups = settingsGroupsFor('web');

  // 设备卡与手机端同源：版本/系统/架构都取 /api/system，取不到就只显示主机名。
  useEffect(() => {
    let cancelled = false;
    void api
      .getSystemInfo()
      .then((info) => {
        if (!cancelled) setSystem(info);
      })
      .catch(() => {
        /* 展示信息，失败不打断设置页。 */
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const name = system?.hostname || hostname || '本地工作区';
  const version = system?.version || '';
  const versionLabel = version ? (version.startsWith('v') ? version : `v${version}`) : undefined;
  const osLabel = [system?.osName || system?.os, system?.arch].filter(Boolean).join(' · ');
  const address = typeof window !== 'undefined' ? window.location.origin : '';
  const workspacePath = workspace || system?.workspacePath || '';
  const connectionLabel =
    connection === 'online'
      ? '已连接'
      : connection === 'reconnecting'
        ? '正在重连…'
        : '离线，看到的可能是旧数据';

  return (
    <SettingsPage title="设置">
      <SettingsSection title="设备">
        <SettingsRow
          icon={<Laptop size={18} strokeWidth={1.75} />}
          label={name}
          description={connectionLabel}
          value={versionLabel}
        />
        {osLabel && (
          <>
            <SettingsDivider />
            <SettingsRow label="系统" value={osLabel} />
          </>
        )}
        {address && (
          <>
            <SettingsDivider />
            <SettingsRow label="地址" value={address} />
          </>
        )}
        {workspacePath && (
          <>
            <SettingsDivider />
            <SettingsRow label="当前工作区" value={workspacePath} />
          </>
        )}
      </SettingsSection>

      {groups.map((group) => (
        <SettingsSection key={group.id} title={group.title}>
          {group.entries.map((entry, index) => {
            const Icon = ICONS[entry.icon];
            return (
              <Fragment key={entry.id}>
                {index > 0 && <SettingsDivider />}
                <SettingsRow
                  icon={Icon ? <Icon size={18} strokeWidth={1.75} /> : undefined}
                  label={entry.label}
                  description={entry.description}
                  onPress={() => onOpen(entry.target)}
                />
              </Fragment>
            );
          })}
        </SettingsSection>
      ))}
    </SettingsPage>
  );
}

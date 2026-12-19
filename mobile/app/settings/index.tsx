import Constants from 'expo-constants';
import { router } from 'expo-router';
import { Fragment, useEffect, useState } from 'react';
import {
  ActivityIndicator,
  Alert,
  Pressable,
  StyleSheet,
  Switch,
  Text,
  View,
} from 'react-native';
import {
  Archive,
  Bell,
  BookOpen,
  Brain,
  CalendarClock,
  ChartBar,
  Check,
  Cpu,
  Palette,
  Plug,
  Plus,
  ScrollText,
  Server,
  Smartphone,
  Sparkles,
  Store,
} from 'lucide-react-native';

import { targetLabel, targetLabelOf } from '../../src/api/link';
import {
  getNotificationsEnabled,
  setNotificationsEnabled,
} from '../../src/notify/notifications';
import {
  themeModeLabel,
  usePreferencesStore,
} from '../../src/settings/preferences';
import {
  SettingsDivider,
  SettingsPage,
  SettingsRow,
  SettingsSection,
} from '../../src/settings/ui';
import {
  settingsGroupsFor,
  type SettingsTarget,
} from '@shared/navigation';
import { useAppStore } from '../../src/store/app';
import { SystemIcon } from '../../src/ui/system-icon';
import { useTheme, type Theme } from '../../src/ui/theme';
import { SecondaryButton } from '../../src/ui/components';

// 设置首页：设备与连接 + 各设置分组入口。
//
// 之前这里只有设备卡片与一个通知开关，用户点「设置」实际看到的是「本机」。
// 现在首页只保留概览与入口，具体配置（外观/技能/用量）各自进子页；
// 设备卡片仍在第一屏，因为手机端最常确认的仍是「我连的是哪台电脑」。

export default function SettingsHomeScreen() {
  const theme = useTheme();
  const target = useAppStore((s) => s.target);
  const record = useAppStore((s) => s.record);
  const system = useAppStore((s) => s.system);
  const status = useAppStore((s) => s.status);
  const connected = useAppStore((s) => s.online);
  const unpair = useAppStore((s) => s.unpair);
  const loadSystem = useAppStore((s) => s.loadSystem);
  const switchEndpoint = useAppStore((s) => s.switchEndpoint);
  const themeMode = usePreferencesStore((s) => s.themeMode);

  const [notifyOn, setNotifyOn] = useState(true);
  // 手动切地址要先探活（最多 ~2s），期间锁住整个列表避免连点。
  const [switchingBase, setSwitchingBase] = useState('');

  // 进入页面就刷新一次设备信息：用户很可能是刚在电脑上换过版本/改过名。
  useEffect(() => {
    void loadSystem();
  }, [loadSystem]);

  useEffect(() => {
    void getNotificationsEnabled().then(setNotifyOn);
  }, []);

  const name = system?.hostname?.trim();
  const version = system?.version?.trim();
  const online = status === 'ready' && connected;
  const activeEndpoint = record?.endpoints.find((ep) => ep.base === record.activeBase);
  const connectionLabel = activeEndpoint
    ? targetLabelOf(activeEndpoint.base, activeEndpoint.kind)
    : target
      ? targetLabel(target)
      : '未配对';

  return (
    <SettingsPage title="设置">
      <SettingsSection title="设备">
        <DeviceCard
          theme={theme}
          name={name || '未获取到电脑名称'}
          online={online}
          pending={status === 'pending'}
          version={version || '桌面端需更新后才能读取'}
          osId={system?.osId}
          os={system?.os}
          osName={system?.osName}
          arch={system?.arch}
          targetLabelText={connectionLabel}
          address={record?.activeBase || (target ? target.base : '—')}
          workspace={system?.workspacePath || '—'}
        />
      </SettingsSection>

      {record ? (
        <SettingsSection
          title="连接地址"
          description="同一台电脑可以保存网关与局域网多条地址，自动挑能用的那条；切换不会重新配对"
        >
          {record.endpoints.map((ep, i) => {
            const active = ep.base === record.activeBase;
            return (
              <Fragment key={ep.base}>
                {i > 0 ? <SettingsDivider /> : null}
                <SettingsRow
                  label={targetLabelOf(ep.base, ep.kind)}
                  description={
                    switchingBase === ep.base
                      ? '正在检查这个地址…'
                      : active
                        ? `当前使用 · ${lastOkText(ep.lastOkAt)}`
                        : lastOkText(ep.lastOkAt)
                  }
                  right={
                    active ? (
                      <Check color={theme.success} size={18} />
                    ) : switchingBase === ep.base ? (
                      <ActivityIndicator size="small" color={theme.textTertiary} />
                    ) : (
                      <Text style={{ color: theme.textTertiary, fontSize: 12 }}>切换</Text>
                    )
                  }
                  disabled={Boolean(switchingBase) && switchingBase !== ep.base}
                  onPress={
                    active || switchingBase
                      ? undefined
                      : () => {
                          setSwitchingBase(ep.base);
                          void switchEndpoint(ep.base)
                            .catch((e) => {
                              Alert.alert(
                                '切换失败',
                                e instanceof Error ? e.message : String(e),
                              );
                            })
                            .finally(() => setSwitchingBase(''));
                        }
                  }
                />
              </Fragment>
            );
          })}
          <SettingsDivider />
          <SettingsRow
            label="添加连接地址"
            description="粘贴或扫描这台电脑的另一条配对链接（例如局域网地址）"
            right={<Plus color={theme.textTertiary} size={18} />}
            onPress={() =>
              router.push({ pathname: '/pair', params: { mode: 'add' } })
            }
          />
        </SettingsSection>
      ) : null}

      {/* 偏好 / Agent / 数据：分组与文案来自 shared/navigation（与 Web 同一份），
          手机端只负责把 target 映射到本地路由、把通知渲染成开关。 */}
      {settingsGroupsFor('mobile').map((group) => (
        <SettingsSection key={group.id} title={group.title}>
          {group.entries.map((entry, index) => (
            <Fragment key={entry.id}>
              {index > 0 ? <SettingsDivider /> : null}
              <SettingsRow
                label={entry.label}
                description={entry.description}
                right={
                  entry.target === 'notifications' ? (
                    <Switch
                      value={notifyOn}
                      onValueChange={(value) => {
                        setNotifyOn(value);
                        void setNotificationsEnabled(value);
                      }}
                      trackColor={{ true: theme.success, false: theme.border }}
                      thumbColor={theme.container}
                    />
                  ) : (
                    settingsEntryIcon(entry.icon, theme.textTertiary)
                  )
                }
                onPress={
                  entry.target === 'notifications'
                    ? undefined
                    : () => {
                        const route = settingsRouteFor(entry.target);
                        if (route) router.push(route as never);
                      }
                }
              />
            </Fragment>
          ))}
        </SettingsSection>
      ))}

      <View style={{ gap: 10 }}>
        {/* 断线只由根布局的全局气泡表达（与首页同一套），这里不再放第二套
            「重新连接并刷新」按钮和成功文案，避免同一个状态两处不同样式。 */}
        <SecondaryButton
          label="换一台电脑（重新配对）"
          onPress={() => {
            void unpair().then(() => router.replace('/pair'));
          }}
          theme={theme}
        />
      </View>

      <Text style={{ color: theme.textTertiary, fontSize: 12, textAlign: 'center' }}>
        CoFellow 手机端 {Constants.expoConfig?.version ?? ''}
      </Text>
    </SettingsPage>
  );
}

/** settingsRouteFor 把共享设置条目映射到手机端路由；通知是开关，没有路由。 */
function settingsRouteFor(target: SettingsTarget): string | null {
  switch (target) {
    case 'appearance':
      return '/settings/appearance';
    case 'model':
      return '/settings/model';
    case 'skills':
      return '/settings/skills';
    case 'plugins':
      return '/settings/plugins';
    case 'memory':
      return '/settings/memory';
    case 'knowledge':
      return '/settings/knowledge';
    case 'automations':
      return '/settings/automations';
    case 'usage':
      return '/settings/usage';
    case 'archives':
      return '/settings/archives';
    case 'instructions':
      return '/settings/instructions';
    case 'mcp':
      return '/settings/mcp';
    case 'market':
      return '/settings/market';
    default:
      return null;
  }
}

/** settingsEntryIcon 把 shared/navigation 的 iconKey 映射成手机端图标。 */
function settingsEntryIcon(key: string, color: string): React.ReactNode {
  switch (key) {
    case 'palette':
      return <Palette color={color} size={18} />;
    case 'bell':
      return <Bell color={color} size={18} />;
    case 'cpu':
      return <Cpu color={color} size={18} />;
    case 'sparkles':
      return <Sparkles color={color} size={18} />;
    case 'plug':
      return <Plug color={color} size={18} />;
    case 'brain':
      return <Brain color={color} size={18} />;
    case 'book-open':
      return <BookOpen color={color} size={18} />;
    case 'calendar-clock':
      return <CalendarClock color={color} size={18} />;
    case 'chart-bar':
      return <ChartBar color={color} size={18} />;
    case 'archive':
      return <Archive color={color} size={18} />;
    case 'scroll-text':
      return <ScrollText color={color} size={18} />;
    case 'server':
      return <Server color={color} size={18} />;
    case 'store':
      return <Store color={color} size={18} />;
    default:
      return null;
  }
}

function lastOkText(ts?: number): string {
  if (!ts) return '尚未连接过';
  const gap = Date.now() - ts;
  if (gap < 60_000) return '刚刚可用';
  if (gap < 3_600_000) return `${Math.floor(gap / 60_000)} 分钟前可用`;
  if (gap < 86_400_000) return `${Math.floor(gap / 3_600_000)} 小时前可用`;
  return `${Math.floor(gap / 86_400_000)} 天前可用`;
}

function DeviceCard({
  theme,
  name,
  online,
  pending,
  version,
  osId,
  os,
  osName,
  arch,
  targetLabelText,
  address,
  workspace,
}: {
  theme: Theme;
  name: string;
  online: boolean;
  pending: boolean;
  version: string;
  osId?: string;
  os?: string;
  osName?: string;
  arch?: string;
  targetLabelText: string;
  address: string;
  workspace: string;
}) {
  return (
    <View style={{ padding: 14, gap: 10 }}>
      <View style={styles.cardHead}>
        <View style={[styles.deviceIcon, { borderColor: theme.border }]}>
          {osId ? (
            <SystemIcon osId={osId} platform={os} theme={theme} size={24} />
          ) : (
            <Smartphone color={theme.textSecondary} size={20} />
          )}
        </View>
        <View style={{ flex: 1 }}>
          <Text numberOfLines={1} style={{ color: theme.text, fontSize: 18, fontWeight: '600' }}>
            {name}
          </Text>
          <Text style={{ color: theme.textTertiary, fontSize: 12, marginTop: 2 }}>
            {online ? '已连接' : pending ? '等待在电脑上允许' : '未连接'}
          </Text>
        </View>
        <View
          style={[
            styles.statusDot,
            {
              backgroundColor: online
                ? theme.success
                : pending
                  ? theme.warning
                  : theme.textTertiary,
            },
          ]}
        />
      </View>

      <View style={[styles.divider, { backgroundColor: theme.border }]} />

      <InfoRow
        label="系统"
        value={[osName, arch].filter(Boolean).join(' · ') || '—'}
        theme={theme}
        numberOfLines={1}
      />
      <InfoRow label="软件版本" value={version} theme={theme} />
      <InfoRow label="连接方式" value={targetLabelText} theme={theme} />
      <InfoRow label="地址" value={address} theme={theme} numberOfLines={1} />
      <InfoRow label="工作区" value={workspace} theme={theme} numberOfLines={1} />
    </View>
  );
}

function InfoRow({
  label,
  value,
  theme,
  numberOfLines,
}: {
  label: string;
  value: string;
  theme: Theme;
  numberOfLines?: number;
}) {
  return (
    <View style={styles.infoRow}>
      <Text style={{ color: theme.textTertiary, fontSize: 13 }}>{label}</Text>
      <Text
        numberOfLines={numberOfLines}
        style={{ color: theme.text, fontSize: 13, flex: 1, textAlign: 'right' }}
      >
        {value}
      </Text>
    </View>
  );
}

const styles = StyleSheet.create({
  cardHead: { flexDirection: 'row', alignItems: 'center', gap: 12 },
  deviceIcon: {
    width: 40,
    height: 40,
    borderRadius: 12,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
  },
  statusDot: { width: 9, height: 9, borderRadius: 5 },
  divider: { height: StyleSheet.hairlineWidth, marginVertical: 2 },
  infoRow: { flexDirection: 'row', alignItems: 'center', gap: 12 },
});

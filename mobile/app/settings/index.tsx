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
  BookOpen,
  Brain,
  CalendarClock,
  ChartBar,
  Check,
  Cpu,
  Palette,
  Plug,
  Plus,
  Smartphone,
  Sparkles,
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

      <SettingsSection title="偏好">
        <SettingsRow
          label="外观"
          description="主题与聊天/代码字号，只影响这台手机"
          value={themeModeLabel(themeMode)}
          right={<Palette color={theme.textTertiary} size={18} />}
          onPress={() => router.push('/settings/appearance')}
        />
        <SettingsDivider />
        <SettingsRow
          label="任务通知"
          description="状态栏显示进行中的任务；完成、失败或需要确认时提醒"
          right={
            <Switch
              value={notifyOn}
              onValueChange={(value) => {
                setNotifyOn(value);
                void setNotificationsEnabled(value);
              }}
              trackColor={{ true: theme.success, false: theme.border }}
              thumbColor={theme.container}
            />
          }
        />
      </SettingsSection>

      <SettingsSection title="Agent">
        <SettingsRow
          label="默认模型"
          description="电脑上新建会话使用的模型与思考档位"
          right={<Cpu color={theme.textTertiary} size={18} />}
          onPress={() => router.push('/settings/model')}
        />
        <SettingsDivider />
        <SettingsRow
          label="技能"
          description="查看桌面端已加载的技能，并启停用户级技能"
          right={<Sparkles color={theme.textTertiary} size={18} />}
          onPress={() => router.push('/settings/skills')}
        />
        <SettingsDivider />
        <SettingsRow
          label="插件"
          description="本机已安装与内置插件的全局启停"
          right={<Plug color={theme.textTertiary} size={18} />}
          onPress={() => router.push('/settings/plugins')}
        />
        <SettingsDivider />
        <SettingsRow
          label="记忆"
          description="工作区记忆开关、自动召回与条目浏览"
          right={<Brain color={theme.textTertiary} size={18} />}
          onPress={() => router.push('/settings/memory')}
        />
        <SettingsDivider />
        <SettingsRow
          label="知识库"
          description="导入资料供模型检索：新建库、导文件、召回测试"
          right={<BookOpen color={theme.textTertiary} size={18} />}
          onPress={() => router.push('/settings/knowledge')}
        />
        <SettingsDivider />
        <SettingsRow
          label="自动化"
          description="查看定时任务、暂停/恢复、立即运行与历史"
          right={<CalendarClock color={theme.textTertiary} size={18} />}
          onPress={() => router.push('/settings/automations')}
        />
      </SettingsSection>

      <SettingsSection title="数据">
        <SettingsRow
          label="使用统计"
          description="Token、缓存命中率、模型与工具用量"
          right={<ChartBar color={theme.textTertiary} size={18} />}
          onPress={() => router.push('/settings/usage')}
        />
        <SettingsDivider />
        <SettingsRow
          label="归档管理"
          description="恢复或永久删除已归档的任务"
          right={<Archive color={theme.textTertiary} size={18} />}
          onPress={() => router.push('/settings/archives')}
        />
      </SettingsSection>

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

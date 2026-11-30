import Constants from 'expo-constants';
import { router } from 'expo-router';
import { useCallback, useEffect, useState } from 'react';
import {
  ActivityIndicator,
  Pressable,
  StyleSheet,
  Switch,
  Text,
  View,
} from 'react-native';
import { Archive, Brain, ChartBar, Cpu, Palette, Plug, Smartphone, Sparkles } from 'lucide-react-native';

import { targetLabel } from '../../src/api/link';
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
import { useTheme, type Theme } from '../../src/ui/theme';
import { PrimaryButton, SecondaryButton } from '../../src/ui/components';

// 设置首页：设备与连接 + 各设置分组入口。
//
// 之前这里只有设备卡片与一个通知开关，用户点「设置」实际看到的是「本机」。
// 现在首页只保留概览与入口，具体配置（外观/技能/用量）各自进子页；
// 设备卡片仍在第一屏，因为手机端最常确认的仍是「我连的是哪台电脑」。

export default function SettingsHomeScreen() {
  const theme = useTheme();
  const target = useAppStore((s) => s.target);
  const system = useAppStore((s) => s.system);
  const status = useAppStore((s) => s.status);
  const connected = useAppStore((s) => s.online);
  const unpair = useAppStore((s) => s.unpair);
  const loadSystem = useAppStore((s) => s.loadSystem);
  const refresh = useAppStore((s) => s.refreshSessions);
  const themeMode = usePreferencesStore((s) => s.themeMode);

  const [busy, setBusy] = useState(false);
  const [checked, setChecked] = useState(false);
  const [notifyOn, setNotifyOn] = useState(true);

  // 进入页面就刷新一次设备信息：用户很可能是刚在电脑上换过版本/改过名。
  useEffect(() => {
    void loadSystem();
  }, [loadSystem]);

  useEffect(() => {
    void getNotificationsEnabled().then(setNotifyOn);
  }, []);

  const reconnect = useCallback(async () => {
    setBusy(true);
    try {
      await useAppStore.getState().hydrate();
      await refresh();
      await loadSystem();
      setChecked(true);
    } finally {
      setBusy(false);
    }
  }, [refresh, loadSystem]);

  const name = system?.hostname?.trim();
  const version = system?.version?.trim();
  const online = status === 'ready' && connected;

  return (
    <SettingsPage title="设置">
      <SettingsSection title="设备">
        <DeviceCard
          theme={theme}
          name={name || '未获取到电脑名称'}
          online={online}
          pending={status === 'pending'}
          version={version || '桌面端需更新后才能读取'}
          targetLabelText={target ? targetLabel(target) : '未配对'}
          address={target ? target.base : '—'}
          workspace={system?.workspacePath || '—'}
        />
      </SettingsSection>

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
        <PrimaryButton
          label={busy ? '检查中…' : '重新连接并刷新'}
          onPress={() => void reconnect()}
          disabled={busy}
          theme={theme}
        />
        {busy ? <ActivityIndicator color={theme.textTertiary} /> : null}
        {checked && !busy ? (
          <Text style={{ color: theme.textTertiary, fontSize: 12, textAlign: 'center' }}>
            已重新检查连接
          </Text>
        ) : null}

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

function DeviceCard({
  theme,
  name,
  online,
  pending,
  version,
  targetLabelText,
  address,
  workspace,
}: {
  theme: Theme;
  name: string;
  online: boolean;
  pending: boolean;
  version: string;
  targetLabelText: string;
  address: string;
  workspace: string;
}) {
  return (
    <View style={{ padding: 14, gap: 10 }}>
      <View style={styles.cardHead}>
        <View style={[styles.deviceIcon, { borderColor: theme.border }]}>
          <Smartphone color={theme.textSecondary} size={20} />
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

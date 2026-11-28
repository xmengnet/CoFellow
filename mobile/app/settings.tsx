import Constants from 'expo-constants';
import { router } from 'expo-router';
import { useCallback, useEffect, useState } from 'react';
import {
  ActivityIndicator,
  Pressable,
  ScrollView,
  StyleSheet,
  Switch,
  Text,
  View,
} from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { ArrowLeft, Smartphone } from 'lucide-react-native';

import { targetLabel } from '../src/api/link';
import {
  getNotificationsEnabled,
  setNotificationsEnabled,
} from '../src/notify/notifications';
import { useAppStore } from '../src/store/app';
import { useTheme, type Theme } from '../src/ui/theme';
import { PrimaryButton, SecondaryButton } from '../src/ui/components';

// 设备与连接页：列表顶部那行「本机 ›」点进来就是这里。
//
// 为什么不是纯设置页：手机端最常要判断的是「我连的是哪台电脑、哪个版本」，
// 而不是改偏好。所以第一屏先是设备卡片（名称/版本/连接方式/地址/工作区），
// 下面才是连接动作（重连、换一台电脑）。

export default function DeviceScreen() {
  const theme = useTheme();
  const target = useAppStore((s) => s.target);
  const system = useAppStore((s) => s.system);
  const status = useAppStore((s) => s.status);
  const connected = useAppStore((s) => s.online);
  const unpair = useAppStore((s) => s.unpair);
  const loadSystem = useAppStore((s) => s.loadSystem);
  const refresh = useAppStore((s) => s.refreshSessions);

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
    <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top', 'bottom']}>
      <View style={[styles.header, { borderBottomColor: theme.border }]}>
        <Pressable accessibilityLabel="返回" onPress={() => router.back()} style={styles.backButton}>
          <ArrowLeft color={theme.text} size={22} />
        </Pressable>
        <Text style={[styles.title, { color: theme.text }]}>设备与连接</Text>
      </View>

      <ScrollView contentContainerStyle={styles.body}>
        <View style={[styles.card, { backgroundColor: theme.container, borderColor: theme.border }]}>
          <View style={styles.cardHead}>
            <View style={[styles.deviceIcon, { borderColor: theme.border }]}>
              <Smartphone color={theme.textSecondary} size={20} />
            </View>
            <View style={{ flex: 1 }}>
              <Text numberOfLines={1} style={{ color: theme.text, fontSize: 18, fontWeight: '600' }}>
                {name || '未获取到电脑名称'}
              </Text>
              <Text style={{ color: theme.textTertiary, fontSize: 12, marginTop: 2 }}>
                {online ? '已连接' : status === 'pending' ? '等待在电脑上允许' : '未连接'}
              </Text>
            </View>
            <View
              style={[
                styles.statusDot,
                {
                  backgroundColor: online
                    ? theme.success
                    : status === 'pending'
                      ? theme.warning
                      : theme.textTertiary,
                },
              ]}
            />
          </View>

          <View style={[styles.divider, { backgroundColor: theme.border }]} />

          <InfoRow label="软件版本" value={version || '桌面端需更新后才能读取'} theme={theme} />
          <InfoRow label="连接方式" value={target ? targetLabel(target) : '未配对'} theme={theme} />
          <InfoRow label="地址" value={target ? target.base : '—'} theme={theme} numberOfLines={1} />
          <InfoRow label="工作区" value={system?.workspacePath || '—'} theme={theme} numberOfLines={1} />
        </View>

        <View style={[styles.card, { backgroundColor: theme.container, borderColor: theme.border }]}>
          <View style={styles.notifyRow}>
            <View style={{ flex: 1, gap: 3 }}>
              <Text style={{ color: theme.text, fontSize: 15 }}>任务通知</Text>
              <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17 }}>
                状态栏显示进行中的任务；完成、失败或需要确认时提醒。厂商「灵动岛」类
                实时通知需要各家 SDK，这里使用系统标准常驻通知。
              </Text>
            </View>
            <Switch
              value={notifyOn}
              onValueChange={(value) => {
                setNotifyOn(value);
                void setNotificationsEnabled(value);
              }}
              trackColor={{ true: theme.success, false: theme.border }}
              thumbColor={theme.container}
            />
          </View>
        </View>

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

        <Text style={{ color: theme.textTertiary, fontSize: 12, textAlign: 'center', marginTop: 8 }}>
          CoFellow 手机端 {Constants.expoConfig?.version ?? ''}
        </Text>
      </ScrollView>
    </SafeAreaView>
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
  root: { flex: 1 },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 4,
    height: 52,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  backButton: { width: 44, height: 44, alignItems: 'center', justifyContent: 'center' },
  title: { fontSize: 16, fontWeight: '600' },
  body: { padding: 18, gap: 14 },
  card: { borderRadius: 14, borderWidth: StyleSheet.hairlineWidth, padding: 14, gap: 10 },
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
  notifyRow: { flexDirection: 'row', alignItems: 'center', gap: 12 },
});

import { useCallback, useEffect, useState, type ReactNode } from 'react';
import { ActivityIndicator, Pressable, StyleSheet, Text, View } from 'react-native';
import { CalendarClock, History, Pause, Play } from 'lucide-react-native';

import type { Automation, AutomationRun } from '../../src/api/types';
import {
  automationCanRun,
  automationCanToggle,
  automationStatusLabel,
  automationSubtitle,
  automationTone,
  formatAutomationTime,
  formatRunSummary,
  runPreview,
} from '../../src/settings/automations';
import { SettingsPage, SettingsSection } from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, SecondaryButton } from '../../src/ui/components';
import { InfoSheet } from '../../src/ui/sheets';
import { useTheme, type Theme } from '../../src/ui/theme';

// 自动化（手机只读视图）：列表、暂停/恢复、立即运行、运行历史。
//
// 新建与编辑调度仍在桌面：手机无法浏览桌面文件系统，编辑 cron/项目归属
// 很容易做出一半。这里只保留「看状态 + 停一下 + 手动跑一次」三条动作。

export default function AutomationsScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);

  const [items, setItems] = useState<Automation[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState<string | null>(null);

  const [historyFor, setHistoryFor] = useState<Automation | null>(null);
  const [runs, setRuns] = useState<AutomationRun[]>([]);
  const [runsLoading, setRunsLoading] = useState(false);
  const [runsError, setRunsError] = useState('');

  const load = useCallback(
    async (mode: 'initial' | 'refresh' = 'initial') => {
      if (!client) {
        setError('还没有连接桌面');
        setLoading(false);
        setRefreshing(false);
        return;
      }
      if (mode === 'initial') setLoading(true);
      else setRefreshing(true);
      setError('');
      try {
        setItems(await client.listAutomations());
      } catch (e) {
        setError(errText(e));
      } finally {
        setLoading(false);
        setRefreshing(false);
      }
    },
    [client],
  );

  useEffect(() => {
    void load('initial');
  }, [load]);

  const toggle = async (item: Automation) => {
    if (!client) return;
    setBusy(`${item.id}:toggle`);
    setError('');
    try {
      await client.toggleAutomation(item.id);
      await load('refresh');
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(null);
    }
  };

  const runNow = async (item: Automation) => {
    if (!client) return;
    setBusy(`${item.id}:run`);
    setError('');
    try {
      await client.runAutomation(item.id);
      await load('refresh');
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(null);
    }
  };

  const openHistory = async (item: Automation) => {
    if (!client) return;
    setHistoryFor(item);
    setRuns([]);
    setRunsError('');
    setRunsLoading(true);
    try {
      setRuns(await client.listAutomationRuns(item.id));
    } catch (e) {
      setRunsError(errText(e));
    } finally {
      setRunsLoading(false);
    }
  };

  return (
    <SettingsPage
      title="自动化"
      onRefresh={() => void load('refresh')}
      refreshing={refreshing}
    >
      <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 18 }}>
        这里只做查看、暂停/恢复、立即运行与历史。新建任务与编辑调度仍在电脑端；
        手机上的「立即运行」不消耗定时配额。
      </Text>

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load('initial')} theme={theme} /> : null}

      {error && items.length === 0 ? null : (
        <SettingsSection title={loading ? '定时任务' : `定时任务 ${items.length} 个`}>
          {loading ? (
            <View style={styles.center}>
              <ActivityIndicator color={theme.textTertiary} />
            </View>
          ) : items.length === 0 ? (
            <View style={styles.center}>
              <CalendarClock color={theme.textTertiary} size={20} />
              <Text style={{ color: theme.textTertiary, fontSize: 13 }}>
                还没有定时任务。可以在电脑端创建任务，或让 Agent 帮你建。
              </Text>
            </View>
          ) : (
            items.map((item, index) => (
              <View key={item.id}>
                {index > 0 ? (
                  <View style={[styles.divider, { backgroundColor: theme.border }]} />
                ) : null}
                <View style={styles.row}>
                  <View style={{ flex: 1, gap: 5 }}>
                    <View style={styles.titleRow}>
                      <Text numberOfLines={1} style={{ color: theme.text, fontSize: 15, flex: 1 }}>
                        {item.title || '未命名任务'}
                      </Text>
                      <Text
                        style={{
                          color: toneColor(automationTone(item), theme),
                          fontSize: 12,
                        }}
                      >
                        {automationStatusLabel(item)}
                      </Text>
                    </View>
                    <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                      {automationSubtitle(item)}
                    </Text>
                    {item.last_error ? (
                      <Text numberOfLines={2} style={{ color: theme.error, fontSize: 12 }}>
                        上次错误：{item.last_error}
                      </Text>
                    ) : null}
                    <View style={styles.actions}>
                      {automationCanToggle(item) ? (
                        <ActionButton
                          label={item.status === 'paused' ? '恢复' : '暂停'}
                          icon={
                            item.status === 'paused' ? (
                              <Play color={theme.text} size={12} />
                            ) : (
                              <Pause color={theme.text} size={12} />
                            )
                          }
                          disabled={busy !== null}
                          theme={theme}
                          onPress={() => void toggle(item)}
                        />
                      ) : null}
                      {automationCanRun(item) ? (
                        <ActionButton
                          label={busy === `${item.id}:run` ? '运行中…' : '立即运行'}
                          icon={<Play color={theme.text} size={12} />}
                          disabled={busy !== null}
                          theme={theme}
                          onPress={() => void runNow(item)}
                        />
                      ) : null}
                      <ActionButton
                        label="历史"
                        icon={<History color={theme.text} size={12} />}
                        disabled={busy !== null}
                        theme={theme}
                        onPress={() => void openHistory(item)}
                      />
                    </View>
                  </View>
                </View>
              </View>
            ))
          )}
        </SettingsSection>
      )}

      <InfoSheet
        visible={historyFor != null}
        title={historyFor ? `运行历史 · ${historyFor.title || '未命名任务'}` : '运行历史'}
        theme={theme}
        onClose={() => setHistoryFor(null)}
      >
        {runsLoading ? (
          <View style={styles.center}>
            <ActivityIndicator color={theme.textTertiary} />
          </View>
        ) : runsError ? (
          <ErrorNote text={runsError} theme={theme} />
        ) : runs.length === 0 ? (
          <Text style={{ color: theme.textTertiary, fontSize: 13, paddingVertical: 8 }}>
            还没有运行记录。
          </Text>
        ) : (
          <View style={{ gap: 10 }}>
            {runs.map((run) => (
              <View key={run.run_id} style={[styles.runRow, { borderColor: theme.border }]}>
                <Text
                  style={{
                    color: run.outcome === 'failed' ? theme.error : theme.textSecondary,
                    fontSize: 12,
                  }}
                >
                  {formatRunSummary(run)}
                  {run.session_id ? ` · 会话 ${run.session_id}` : ''}
                </Text>
                {runPreview(run) ? (
                  <Text selectable style={{ color: theme.textSecondary, fontSize: 12, lineHeight: 17 }}>
                    {runPreview(run)}
                  </Text>
                ) : null}
              </View>
            ))}
          </View>
        )}
      </InfoSheet>
    </SettingsPage>
  );
}

function ActionButton({
  label,
  icon,
  disabled,
  theme,
  onPress,
}: {
  label: string;
  icon: ReactNode;
  disabled: boolean;
  theme: Theme;
  onPress: () => void;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={label}
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [
        styles.action,
        {
          borderColor: theme.border,
          opacity: disabled ? 0.4 : pressed ? 0.6 : 1,
        },
      ]}
    >
      {icon}
      <Text style={{ color: theme.text, fontSize: 12 }}>{label}</Text>
    </Pressable>
  );
}

function toneColor(tone: ReturnType<typeof automationTone>, theme: Theme): string {
  switch (tone) {
    case 'running':
      return theme.primary;
    case 'failed':
      return theme.error;
    case 'done':
      return theme.success;
    case 'paused':
      return theme.textTertiary;
    default:
      return theme.success;
  }
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const styles = StyleSheet.create({
  center: { padding: 24, alignItems: 'center', gap: 8 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  titleRow: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  divider: { height: StyleSheet.hairlineWidth, marginLeft: 14 },
  actions: { flexDirection: 'row', gap: 8, marginTop: 2, flexWrap: 'wrap' },
  action: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 4,
    minHeight: 30,
    paddingHorizontal: 9,
    borderRadius: 8,
    borderWidth: StyleSheet.hairlineWidth,
  },
  runRow: {
    gap: 3,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    paddingHorizontal: 10,
    paddingVertical: 8,
  },
});

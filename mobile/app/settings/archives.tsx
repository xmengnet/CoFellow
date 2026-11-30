import { useCallback, useEffect, useState } from 'react';
import { ActivityIndicator, Alert, Pressable, StyleSheet, Text, View } from 'react-native';

import type { SessionMeta } from '../../src/api/types';
import { formatRelativeTime } from '../../src/chat/time';
import { SettingsPage, SettingsSection } from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

// 归档管理：列表、恢复、永久删除。
//
// 归档只把会话移出列表，不删数据；永久删除不可恢复，必须二次确认。
// 列表来自 ?archived=true，与桌面归档页同一份数据。

export default function ArchivesScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);
  const refreshSessions = useAppStore((s) => s.refreshSessions);

  const [sessions, setSessions] = useState<SessionMeta[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState<string | null>(null);

  const load = useCallback(async () => {
    if (!client) {
      setError('还没有连接桌面');
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      setSessions(await client.listArchivedSessions());
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void load();
  }, [load]);

  const restore = async (session: SessionMeta) => {
    if (!client) return;
    setBusy(`${session.id}:restore`);
    setError('');
    try {
      await client.updateSession(session.id, { archived: false });
      setSessions((prev) => prev.filter((item) => item.id !== session.id));
      void refreshSessions();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(null);
    }
  };

  const confirmDelete = (session: SessionMeta) => {
    Alert.alert(
      '永久删除这个任务？',
      `「${session.title || '未命名任务'}」及其全部消息会被删除，无法恢复。`,
      [
        { text: '取消', style: 'cancel' },
        {
          text: '删除',
          style: 'destructive',
          onPress: () => void remove(session),
        },
      ],
    );
  };

  const remove = async (session: SessionMeta) => {
    if (!client) return;
    setBusy(`${session.id}:delete`);
    setError('');
    try {
      await client.deleteSession(session.id);
      setSessions((prev) => prev.filter((item) => item.id !== session.id));
      void refreshSessions();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(null);
    }
  };

  return (
    <SettingsPage title="归档管理">
      <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 18 }}>
        归档任务不会出现在会话列表；恢复后回到列表。删除会永久移除会话数据，无法恢复。
      </Text>

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load()} theme={theme} /> : null}

      {error && sessions.length === 0 ? null : (
      <SettingsSection title={loading ? '归档任务' : `归档任务 ${sessions.length} 个`}>
        {loading ? (
          <View style={styles.center}>
            <ActivityIndicator color={theme.textTertiary} />
          </View>
        ) : sessions.length === 0 ? (
          <View style={styles.center}>
            <Text style={{ color: theme.textTertiary, fontSize: 13 }}>没有归档的任务</Text>
          </View>
        ) : (
          sessions.map((session, index) => (
            <View key={session.id}>
              {index > 0 ? (
                <View style={[styles.divider, { backgroundColor: theme.border }]} />
              ) : null}
              <View style={styles.row}>
                <View style={{ flex: 1, gap: 4 }}>
                  <Text numberOfLines={1} style={{ color: theme.text, fontSize: 15 }}>
                    {session.title || '未命名任务'}
                  </Text>
                  <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                    {[
                      formatRelativeTime(session.updatedAt),
                      `${session.messageCount ?? 0} 条消息`,
                      workspaceName(session.workspacePath),
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                  </Text>
                </View>
                <View style={styles.actions}>
                  <Pressable
                    accessibilityRole="button"
                    accessibilityLabel={`恢复 ${session.title || '未命名任务'}`}
                    disabled={busy !== null}
                    onPress={() => void restore(session)}
                    style={({ pressed }) => [
                      styles.action,
                      {
                        borderColor: theme.border,
                        opacity: busy !== null ? 0.4 : pressed ? 0.6 : 1,
                      },
                    ]}
                  >
                    <Text style={{ color: theme.text, fontSize: 12 }}>
                      {busy === `${session.id}:restore` ? '恢复中…' : '恢复'}
                    </Text>
                  </Pressable>
                  <Pressable
                    accessibilityRole="button"
                    accessibilityLabel={`永久删除 ${session.title || '未命名任务'}`}
                    disabled={busy !== null}
                    onPress={() => confirmDelete(session)}
                    style={({ pressed }) => [
                      styles.action,
                      {
                        borderColor: theme.error,
                        opacity: busy !== null ? 0.4 : pressed ? 0.6 : 1,
                      },
                    ]}
                  >
                    <Text style={{ color: theme.error, fontSize: 12 }}>
                      {busy === `${session.id}:delete` ? '删除中…' : '删除'}
                    </Text>
                  </Pressable>
                </View>
              </View>
            </View>
          ))
        )}
      </SettingsSection>
      )}
    </SettingsPage>
  );
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

/** workspaceName 取工作区目录名，列表里比原始绝对路径好读。 */
function workspaceName(path: string | undefined): string {
  if (!path) return '';
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts.length ? `工作区 ${parts[parts.length - 1]}` : '';
}

const styles = StyleSheet.create({
  center: { padding: 24, alignItems: 'center' },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  divider: { height: StyleSheet.hairlineWidth, marginLeft: 14 },
  actions: { flexDirection: 'row', gap: 8 },
  action: {
    minHeight: 32,
    minWidth: 52,
    paddingHorizontal: 10,
    borderRadius: 8,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
  },
});

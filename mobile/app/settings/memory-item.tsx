import { router, useLocalSearchParams } from 'expo-router';
import { useCallback, useEffect, useState } from 'react';
import { ActivityIndicator, Alert, StyleSheet, Text, View } from 'react-native';

import type { MemoryEntry } from '../../src/api/types';
import { formatRelativeTime } from '../../src/chat/time';
import { Markdown } from '../../src/chat/markdown';
import { memoryTitle, memoryTypeLabel } from '../../src/settings/memory';
import {
  Badge,
  SecondaryRowButton,
  SettingsDivider,
  SettingsPage,
  SettingsSection,
} from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

// 记忆详情：正文 + 忘记。
//
// 正文用聊天同一个 Markdown 渲染器；删除前二次确认，删完回到列表。
// 这里不提供编辑：记忆由内核沉淀，手改会与 MEMORY.md 索引脱节。

export default function MemoryDetailScreen() {
  const theme = useTheme();
  const params = useLocalSearchParams<{ filename?: string }>();
  const filename = typeof params.filename === 'string' ? params.filename : '';
  const client = useAppStore((s) => s.client);

  const [entry, setEntry] = useState<MemoryEntry | null>(null);
  const [loading, setLoading] = useState(true);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    if (!client || !filename) {
      setError(!filename ? '缺少记忆文件名' : '还没有连接桌面');
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      setEntry(await client.getMemory(filename));
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client, filename]);

  useEffect(() => {
    void load();
  }, [load]);

  const confirmDelete = () => {
    Alert.alert(
      '忘记这条记忆？',
      '会删除记忆文件并从 MEMORY.md 索引移除，无法恢复。',
      [
        { text: '取消', style: 'cancel' },
        {
          text: '删除',
          style: 'destructive',
          onPress: () => void remove(),
        },
      ],
    );
  };

  const remove = async () => {
    if (!client || !entry) return;
    setDeleting(true);
    setError('');
    try {
      await client.deleteMemory(entry.filename);
      router.back();
    } catch (e) {
      setError(errText(e));
    } finally {
      setDeleting(false);
    }
  };

  return (
    <SettingsPage title={entry ? memoryTitle(entry) : '记忆'}>
      {loading ? (
        <View style={styles.center}>
          <ActivityIndicator color={theme.textTertiary} />
        </View>
      ) : null}

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load()} theme={theme} /> : null}

      {entry ? (
        <>
          <SettingsSection>
            <View style={styles.header}>
              <Text style={{ color: theme.text, fontSize: 18, fontWeight: '600' }}>
                {memoryTitle(entry)}
              </Text>
              {entry.description ? (
                <Text style={{ color: theme.textSecondary, fontSize: 13, lineHeight: 19 }}>
                  {entry.description}
                </Text>
              ) : null}
              <View style={styles.badges}>
                <Badge text={memoryTypeLabel(entry.type)} />
                {entry.updatedAt ? (
                  <Text style={{ color: theme.textTertiary, fontSize: 11 }}>
                    更新于 {formatRelativeTime(entry.updatedAt)}
                  </Text>
                ) : null}
              </View>
            </View>

            <SettingsDivider />

            <View style={styles.pathBlock}>
              <Text style={{ color: theme.textTertiary, fontSize: 12 }}>文件</Text>
              <Text selectable style={{ color: theme.textSecondary, fontSize: 12, lineHeight: 17 }}>
                {entry.path || entry.filename}
              </Text>
            </View>
          </SettingsSection>

          <SettingsSection title="正文" description="内核在召回时读取的就是这段 Markdown。">
            <View style={{ padding: 14 }}>
              {entry.content.trim() ? (
                <Markdown text={entry.content} theme={theme} />
              ) : (
                <Text style={{ color: theme.textTertiary, fontSize: 13 }}>没有正文内容</Text>
              )}
            </View>
          </SettingsSection>

          <SecondaryRowButton
            label={deleting ? '删除中…' : '忘记这条记忆'}
            danger
            disabled={deleting}
            onPress={confirmDelete}
          />
        </>
      ) : null}
    </SettingsPage>
  );
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const styles = StyleSheet.create({
  center: { padding: 24, alignItems: 'center' },
  header: { padding: 14, gap: 6 },
  badges: { flexDirection: 'row', alignItems: 'center', gap: 8, marginTop: 2 },
  pathBlock: { paddingHorizontal: 14, paddingVertical: 12, gap: 4 },
});

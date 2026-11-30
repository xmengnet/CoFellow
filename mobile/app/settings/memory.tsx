import { router } from 'expo-router';
import { Search } from 'lucide-react-native';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ActivityIndicator,
  Pressable,
  StyleSheet,
  Switch,
  Text,
  TextInput,
  View,
} from 'react-native';

import type { MemoryItem, MemorySettings } from '../../src/api/types';
import { formatRelativeTime } from '../../src/chat/time';
import {
  filterMemories,
  memorySubtitle,
  memoryTitle,
  memoryTypeLabel,
} from '../../src/settings/memory';
import {
  Badge,
  SettingsDivider,
  SettingsPage,
  SettingsRow,
  SettingsSection,
} from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

// 记忆：开关 + 浏览 + 忘记。
//
// 开关只改 desktop config 的 memory 段，服务端保存后立即热应用；浏览与删除
// 走 /api/memory，作用域是桌面当前工作区（手机不跨项目读别人的记忆）。
// 记忆关闭时仍允许浏览与删除：文件还在，只是不再召回与沉淀。

export default function MemoryScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);

  const [settings, setSettings] = useState<MemorySettings | null>(null);
  const [items, setItems] = useState<MemoryItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [saving, setSaving] = useState<'enabled' | 'semanticRecall' | null>(null);

  const load = useCallback(async () => {
    if (!client) {
      setError('还没有连接桌面');
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      const [nextSettings, nextItems] = await Promise.all([
        client.getMemorySettings(),
        client.listMemories(),
      ]);
      setSettings(nextSettings);
      setItems(nextItems);
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void load();
  }, [load]);

  const shown = useMemo(() => filterMemories(items, query), [items, query]);

  const apply = async (patch: Partial<MemorySettings>, key: 'enabled' | 'semanticRecall') => {
    if (!client || !settings) return;
    const before = settings;
    // 开关立即响应；保存失败回滚并展示服务端原因。
    setSettings({ ...settings, ...patch });
    setSaving(key);
    setError('');
    try {
      setSettings(await client.updateMemorySettings(patch));
    } catch (e) {
      setSettings(before);
      setError(errText(e));
    } finally {
      setSaving(null);
    }
  };

  return (
    <SettingsPage title="记忆">
      {error && !settings ? null : (
      <SettingsSection
        title="偏好"
        description="记忆按项目保存在电脑上，只在本机召回，不会上传到远端。"
      >
        <SettingsRow
          label="工作区记忆"
          description="开启后从下一轮开始召回并沉淀记忆，可能增加模型调用与 Token 成本。"
          right={
            <Switch
              value={settings?.enabled ?? false}
              disabled={!settings || saving !== null}
              onValueChange={(value) => void apply({ enabled: value }, 'enabled')}
              trackColor={{ true: theme.success, false: theme.border }}
              thumbColor={theme.container}
            />
          }
        />
        <SettingsDivider />
        <SettingsRow
          label="自动语义召回"
          description={
            settings?.enabled
              ? '每轮开始前自动挑出相关记忆注入提示词；关闭时只注入 MEMORY.md 索引。'
              : '随工作区记忆关闭'
          }
          disabled={!settings?.enabled}
          right={
            <Switch
              value={settings?.semanticRecall ?? false}
              disabled={!settings?.enabled || saving !== null}
              onValueChange={(value) => void apply({ semanticRecall: value }, 'semanticRecall')}
              trackColor={{ true: theme.success, false: theme.border }}
              thumbColor={theme.container}
            />
          }
        />
      </SettingsSection>
      )}

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load()} theme={theme} /> : null}

      {settings && !settings.enabled ? (
        <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 18 }}>
          记忆已关闭：已保存的条目仍会保留，可以继续浏览或删除；重新开启后立即恢复召回与沉淀。
        </Text>
      ) : null}

      {error && items.length === 0 ? null : (
      <>
      <View style={[styles.search, { backgroundColor: theme.fillSecondary }]}>
        <Search color={theme.textTertiary} size={16} />
        <TextInput
          value={query}
          onChangeText={setQuery}
          placeholder="搜索标题、描述或分类"
          placeholderTextColor={theme.textTertiary}
          autoCapitalize="none"
          autoCorrect={false}
          style={{ color: theme.text, fontSize: 14, flex: 1, paddingVertical: 10 }}
        />
      </View>

      <SettingsSection
        title={loading ? '记忆' : `记忆 ${items.length} 条`}
        description="点击查看正文；删除会同时从 MEMORY.md 索引移除。"
      >
        {loading ? (
          <View style={styles.center}>
            <ActivityIndicator color={theme.textTertiary} />
          </View>
        ) : shown.length === 0 ? (
          <View style={styles.center}>
            <Text style={{ color: theme.textTertiary, fontSize: 13 }}>
              {items.length === 0 ? '这个工作区还没有记忆' : '没有匹配的记忆'}
            </Text>
          </View>
        ) : (
          shown.map((item, index) => (
            <View key={item.filename}>
              {index > 0 ? (
                <View style={[styles.divider, { backgroundColor: theme.border }]} />
              ) : null}
              <Pressable
                accessibilityRole="button"
                accessibilityLabel={`查看记忆 ${memoryTitle(item)}`}
                onPress={() =>
                  router.push({
                    pathname: '/settings/memory-item',
                    params: { filename: item.filename },
                  })
                }
                style={({ pressed }) => [
                  styles.row,
                  { backgroundColor: pressed ? theme.fillSecondary : 'transparent' },
                ]}
              >
                <View style={{ flex: 1, gap: 4 }}>
                  <Text numberOfLines={1} style={{ color: theme.text, fontSize: 15 }}>
                    {memoryTitle(item)}
                  </Text>
                  <Text
                    numberOfLines={2}
                    style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17 }}
                  >
                    {memorySubtitle(item)}
                  </Text>
                  <View style={styles.badges}>
                    <Badge text={memoryTypeLabel(item.type)} />
                    {item.updatedAt ? (
                      <Text style={{ color: theme.textTertiary, fontSize: 11 }}>
                        {formatRelativeTime(item.updatedAt)}
                      </Text>
                    ) : null}
                  </View>
                </View>
              </Pressable>
            </View>
          ))
        )}
      </SettingsSection>
      </>
      )}
    </SettingsPage>
  );
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const styles = StyleSheet.create({
  search: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 12,
    borderRadius: 10,
  },
  center: { padding: 24, alignItems: 'center' },
  row: {
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  divider: { height: StyleSheet.hairlineWidth, marginLeft: 14 },
  badges: { flexDirection: 'row', alignItems: 'center', gap: 8, marginTop: 2 },
});

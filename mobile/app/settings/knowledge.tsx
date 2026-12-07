// 知识库列表页：新建库 + 每个库的条目统计与索引状态。
//
// 与桌面「知识库」页同源（都读 knowledge.Service），但手机端只放高频操作：
// 新建、进入详情。参数调优（分块、TopK、重排阈值）留在桌面端——手机上
// 调这些值既看不清效果，也不必背一套表单。

import { router } from 'expo-router';
import { BookOpen, Plus } from 'lucide-react-native';
import { useCallback, useEffect, useState } from 'react';
import {
  ActivityIndicator,
  Alert,
  Pressable,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';

import type { KnowledgeBaseEntry } from '../../src/api/types';
import { SettingsPage, SettingsRow, SettingsSection } from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { PrimaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

export default function KnowledgeListScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);
  const online = useAppStore((s) => s.online);

  const [bases, setBases] = useState<KnowledgeBaseEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState('');
  const [creatingBusy, setCreatingBusy] = useState(false);

  const load = useCallback(async () => {
    if (!client) return;
    setError(null);
    try {
      setBases(await client.listKnowledgeBases());
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void load();
  }, [load]);

  // 连上桌面后自动重拉一次：列表页经常是「配对后第一眼看到的东西」。
  useEffect(() => {
    if (online) void load();
  }, [online, load]);

  async function submitCreate() {
    if (!client) return;
    const name = newName.trim();
    if (!name) return;
    setCreatingBusy(true);
    try {
      const created = await client.createKnowledgeBase(name);
      if (created) {
        setBases((prev) => [...prev, { ...created.base, stats: { total: 0, ready: 0, indexing: 0, failed: 0 } }]);
      }
      setNewName('');
      setCreating(false);
    } catch (e) {
      Alert.alert('新建失败', e instanceof Error ? e.message : String(e));
    } finally {
      setCreatingBusy(false);
    }
  }

  return (
    <SettingsPage title="知识库" onRefresh={load} refreshing={loading}>
      <SettingsSection
        description="导入的资料可被模型用 kb_search 检索。资料只保存在你这台电脑上。"
      >
        {loading && bases.length === 0 ? (
          <View style={styles.center}>
            <ActivityIndicator color={theme.textTertiary} />
          </View>
        ) : error ? (
          <View style={styles.center}>
            <Text style={{ color: theme.error, fontSize: 13, textAlign: 'center' }}>{error}</Text>
            <Pressable onPress={() => void load()} style={styles.retry}>
              <Text style={{ color: theme.link, fontSize: 13 }}>重试</Text>
            </Pressable>
          </View>
        ) : bases.length === 0 ? (
          <View style={styles.center}>
            <BookOpen color={theme.textTertiary} size={28} />
            <Text style={{ color: theme.textSecondary, fontSize: 14, marginTop: 10 }}>
              还没有知识库
            </Text>
            <Text style={{ color: theme.textTertiary, fontSize: 12, marginTop: 4 }}>
              新建一个，再往里导入笔记或文件
            </Text>
          </View>
        ) : (
          bases.map((base) => (
            <SettingsRow
              key={base.id}
              label={base.name}
              description={knowledgeSubtitle(base)}
              onPress={() =>
                router.push({ pathname: '/settings/knowledge-item', params: { id: base.id } })
              }
            />
          ))
        )}
      </SettingsSection>

      {creating ? (
        <View
          style={[
            styles.createCard,
            { backgroundColor: theme.container, borderColor: theme.border },
          ]}
        >
          <TextInput
            autoFocus
            placeholder="知识库名称"
            placeholderTextColor={theme.textTertiary}
            value={newName}
            onChangeText={setNewName}
            onSubmitEditing={() => void submitCreate()}
            style={[
              styles.input,
              { color: theme.text, backgroundColor: theme.fillSecondary, borderColor: theme.border },
            ]}
          />
          <View style={styles.createActions}>
            <Pressable onPress={() => setCreating(false)} style={styles.cancel}>
              <Text style={{ color: theme.textSecondary, fontSize: 14 }}>取消</Text>
            </Pressable>
            <PrimaryButton
              label={creatingBusy ? '创建中…' : '创建'}
              onPress={() => void submitCreate()}
              disabled={creatingBusy || !newName.trim()}
              theme={theme}
            />
          </View>
        </View>
      ) : (
        <Pressable
          onPress={() => setCreating(true)}
          style={({ pressed }) => [
            styles.addRow,
            {
              backgroundColor: theme.container,
              borderColor: theme.border,
              opacity: pressed ? 0.7 : 1,
            },
          ]}
        >
          <Plus color={theme.link} size={18} />
          <Text style={{ color: theme.link, fontSize: 14 }}>新建知识库</Text>
        </Pressable>
      )}
    </SettingsPage>
  );
}

/** knowledgeSubtitle 把统计折成一句话：「12 条 · 2 索引中」/「空库」。 */
export function knowledgeSubtitle(base: {
  stats?: { total: number; ready: number; indexing: number; failed: number };
}): string {
  const st = base.stats;
  if (!st || st.total === 0) return '空库';
  const parts = [`${st.total} 条`];
  if (st.indexing > 0) parts.push(`${st.indexing} 条索引中`);
  if (st.failed > 0) parts.push(`${st.failed} 条失败`);
  return parts.join(' · ');
}

const styles = StyleSheet.create({
  center: { alignItems: 'center', paddingVertical: 36, paddingHorizontal: 24 },
  retry: { marginTop: 10 },
  createCard: {
    marginTop: 14,
    borderRadius: 12,
    borderWidth: StyleSheet.hairlineWidth,
    padding: 14,
    gap: 12,
  },
  input: {
    borderRadius: 9,
    borderWidth: StyleSheet.hairlineWidth,
    fontSize: 15,
    paddingHorizontal: 12,
    paddingVertical: 10,
  },
  createActions: { flexDirection: 'row', alignItems: 'center', justifyContent: 'flex-end', gap: 14 },
  cancel: { paddingVertical: 8, paddingHorizontal: 6 },
  addRow: {
    marginTop: 14,
    borderRadius: 12,
    borderWidth: StyleSheet.hairlineWidth,
    paddingVertical: 14,
    paddingHorizontal: 16,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
});

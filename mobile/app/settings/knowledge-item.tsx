// 知识库详情页：资料列表（导入/查看/删除）+ 召回测试 + 重建索引 + 删库。
//
// 页面结构照搬桌面「知识库详情」的三件事（资料 / 召回测试 / 参数），
// 但参数编辑留在桌面：手机端只读展示分块与 Top K，避免屏幕上摆一堆
// 调参输入框却看不到检索效果。

import * as DocumentPicker from 'expo-document-picker';
import { router, useLocalSearchParams } from 'expo-router';
import { FileText, RefreshCw, Search, Trash2 } from 'lucide-react-native';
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

import type {
  KnowledgeBaseDetail,
  KnowledgeHit,
  KnowledgeItem,
} from '../../src/api/types';
import {
  SettingsPage,
  SettingsRow,
  SettingsSection,
} from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { PrimaryButton, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

export default function KnowledgeDetailScreen() {
  const theme = useTheme();
  const { id } = useLocalSearchParams<{ id: string }>();
  const client = useAppStore((s) => s.client);

  const [detail, setDetail] = useState<KnowledgeBaseDetail | null>(null);
  const [items, setItems] = useState<KnowledgeItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [importing, setImporting] = useState(false);
  const [reindexing, setReindexing] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  // 召回测试
  const [query, setQuery] = useState('');
  const [lexical, setLexical] = useState(false);
  const [searching, setSearching] = useState(false);
  const [hits, setHits] = useState<KnowledgeHit[] | null>(null);

  // 手写笔记
  const [noteOpen, setNoteOpen] = useState(false);
  const [noteTitle, setNoteTitle] = useState('');
  const [noteContent, setNoteContent] = useState('');
  const [noteBusy, setNoteBusy] = useState(false);

  const load = useCallback(async () => {
    if (!client || !id) return;
    setError(null);
    try {
      const [d, list] = await Promise.all([
        client.getKnowledgeBase(id),
        client.listKnowledgeItems(id),
      ]);
      setDetail(d);
      setItems(list);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, [client, id]);

  useEffect(() => {
    void load();
  }, [load]);

  async function importFile() {
    if (!client || !id) return;
    const picked = await DocumentPicker.getDocumentAsync({ copyToCacheDirectory: true });
    if (picked.canceled || !picked.assets?.length) return;
    const asset = picked.assets[0];
    setImporting(true);
    setNotice(null);
    try {
      const result = await client.importKnowledgeFile(id, {
        uri: asset.uri,
        name: asset.name || '未命名文件',
        mimeType: asset.mimeType || 'application/octet-stream',
      });
      if (result.failed.length > 0) {
        setNotice(`导入 ${result.added} 个，失败 ${result.failed.length} 个：${result.failed[0]}`);
      } else {
        setNotice(`已导入 ${result.added} 个文件`);
      }
      await load();
    } catch (e) {
      Alert.alert('导入失败', e instanceof Error ? e.message : String(e));
    } finally {
      setImporting(false);
    }
  }

  async function submitNote() {
    if (!client || !id) return;
    const title = noteTitle.trim();
    const content = noteContent.trim();
    if (!title || !content) return;
    setNoteBusy(true);
    try {
      await client.importKnowledgeText(id, title, content);
      setNoteTitle('');
      setNoteContent('');
      setNoteOpen(false);
      setNotice('笔记已加入知识库');
      await load();
    } catch (e) {
      Alert.alert('保存失败', e instanceof Error ? e.message : String(e));
    } finally {
      setNoteBusy(false);
    }
  }

  async function runSearch() {
    if (!client || !id || !query.trim()) return;
    setSearching(true);
    try {
      setHits(await client.searchKnowledgeBase(id, query.trim(), { lexical }));
    } catch (e) {
      Alert.alert('检索失败', e instanceof Error ? e.message : String(e));
    } finally {
      setSearching(false);
    }
  }

  async function reindex() {
    if (!client || !id) return;
    setReindexing(true);
    setNotice(null);
    try {
      const res = await client.reindexKnowledgeBase(id);
      setNotice(res.message ?? (res.skipped ? '无需重建' : '已重建向量索引'));
      await load();
    } catch (e) {
      Alert.alert('重建失败', e instanceof Error ? e.message : String(e));
    } finally {
      setReindexing(false);
    }
  }

  function confirmDeleteItem(item: KnowledgeItem) {
    Alert.alert('删除资料', `确定删除「${item.title}」？分块与向量会一并清除。`, [
      { text: '取消', style: 'cancel' },
      {
        text: '删除',
        style: 'destructive',
        onPress: () => {
          if (!client) return;
          void client
            .deleteKnowledgeItem(item.id)
            .then(load)
            .catch((e: unknown) =>
              Alert.alert('删除失败', e instanceof Error ? e.message : String(e)),
            );
        },
      },
    ]);
  }

  function confirmDeleteBase() {
    if (!id || !client) return;
    Alert.alert('删除知识库', '库内全部资料与索引都会被删除，且不可恢复。', [
      { text: '取消', style: 'cancel' },
      {
        text: '删除',
        style: 'destructive',
        onPress: () => {
          void client
            .deleteKnowledgeBase(id)
            .then(() => router.back())
            .catch((e: unknown) =>
              Alert.alert('删除失败', e instanceof Error ? e.message : String(e)),
            );
        },
      },
    ]);
  }

  const base = detail?.base;
  const emb = detail?.embedding;

  return (
    <SettingsPage title={base?.name ?? '知识库'} onRefresh={load} refreshing={loading}>
      {loading && !base ? (
        <View style={styles.center}>
          <ActivityIndicator color={theme.textTertiary} />
        </View>
      ) : error ? (
        <View style={styles.center}>
          <Text style={{ color: theme.error, fontSize: 13, textAlign: 'center' }}>{error}</Text>
        </View>
      ) : null}

      {base ? (
        <>
          <SettingsSection title="概览" description={base.description || undefined}>
            <SettingsRow
              label="分块"
              value={`${base.chunk_size} tokens · 重叠 ${base.chunk_overlap}`}
            />
            <SettingsRow label="默认召回" value={`Top ${base.top_k}`} />
            <SettingsRow
              label="向量索引"
              value={
                base.embedding_model
                  ? `${emb?.indexed ?? 0}/${emb?.total ?? 0} · ${base.embedding_model}`
                  : '未配置嵌入模型（纯全文检索）'
              }
            />
          </SettingsSection>

          {notice ? (
            <Text style={{ color: theme.textSecondary, fontSize: 12, paddingHorizontal: 4 }}>
              {notice}
            </Text>
          ) : null}

          <SettingsSection title="资料">
            {items.length === 0 ? (
              <View style={styles.center}>
                <FileText color={theme.textTertiary} size={26} />
                <Text style={{ color: theme.textTertiary, fontSize: 12, marginTop: 8 }}>
                  还没有资料，导入文件或写一条笔记
                </Text>
              </View>
            ) : (
              items.map((item) => (
                <Pressable
                  key={item.id}
                  onLongPress={() => confirmDeleteItem(item)}
                  style={styles.itemRow}
                >
                  <View style={{ flex: 1, gap: 3 }}>
                    <Text numberOfLines={1} style={{ color: theme.text, fontSize: 15 }}>
                      {item.title}
                    </Text>
                    <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                      {itemSubtitle(item)}
                    </Text>
                  </View>
                  <Pressable
                    accessibilityLabel={`删除 ${item.title}`}
                    onPress={() => confirmDeleteItem(item)}
                    hitSlop={10}
                  >
                    <Trash2 color={theme.textTertiary} size={17} />
                  </Pressable>
                </Pressable>
              ))
            )}
          </SettingsSection>

          <View style={styles.actionRow}>
            <SecondaryButton
              label={importing ? '导入中…' : '导入文件'}
              onPress={() => void importFile()}
              disabled={importing}
              theme={theme}
            />
            <SecondaryButton
              label="写笔记"
              onPress={() => setNoteOpen((v) => !v)}
              theme={theme}
            />
            <SecondaryButton
              label={reindexing ? '重建中…' : '重建索引'}
              onPress={() => void reindex()}
              disabled={reindexing}
              theme={theme}
            />
          </View>

          {noteOpen ? (
            <View
              style={[
                styles.noteCard,
                { backgroundColor: theme.container, borderColor: theme.border },
              ]}
            >
              <TextInput
                placeholder="笔记标题"
                placeholderTextColor={theme.textTertiary}
                value={noteTitle}
                onChangeText={setNoteTitle}
                style={[
                  styles.input,
                  { color: theme.text, backgroundColor: theme.fillSecondary, borderColor: theme.border },
                ]}
              />
              <TextInput
                multiline
                placeholder="正文（纯文本，会按库的分块设置切片）"
                placeholderTextColor={theme.textTertiary}
                value={noteContent}
                onChangeText={setNoteContent}
                style={[
                  styles.input,
                  styles.noteInput,
                  { color: theme.text, backgroundColor: theme.fillSecondary, borderColor: theme.border },
                ]}
              />
              <View style={styles.noteActions}>
                <Pressable onPress={() => setNoteOpen(false)} style={styles.cancel}>
                  <Text style={{ color: theme.textSecondary, fontSize: 14 }}>取消</Text>
                </Pressable>
                <PrimaryButton
                  label={noteBusy ? '保存中…' : '保存'}
                  onPress={() => void submitNote()}
                  disabled={noteBusy || !noteTitle.trim() || !noteContent.trim()}
                  theme={theme}
                />
              </View>
            </View>
          ) : null}

          <SettingsSection
            title="召回测试"
            description="查一次看看模型会拿到什么片段；纯检索对照会跳过向量召回。"
          >
            <View style={styles.searchRow}>
              <TextInput
                placeholder="输入问题或关键词"
                placeholderTextColor={theme.textTertiary}
                value={query}
                onChangeText={setQuery}
                onSubmitEditing={() => void runSearch()}
                returnKeyType="search"
                style={[
                  styles.input,
                  styles.searchInput,
                  { color: theme.text, backgroundColor: theme.fillSecondary, borderColor: theme.border },
                ]}
              />
              <Pressable
                accessibilityLabel="执行检索"
                onPress={() => void runSearch()}
                disabled={searching || !query.trim()}
                style={({ pressed }) => [styles.searchButton, pressed && { opacity: 0.6 }]}
              >
                {searching ? (
                  <ActivityIndicator size="small" color={theme.textSecondary} />
                ) : (
                  <Search color={theme.textSecondary} size={19} />
                )}
              </Pressable>
            </View>
            <Pressable onPress={() => setLexical((v) => !v)} style={styles.toggleRow}>
              <Text style={{ color: theme.textSecondary, fontSize: 13 }}>
                仅全文检索（BM25 对照）
              </Text>
              <RefreshCw
                color={lexical ? theme.link : theme.textTertiary}
                size={15}
                opacity={lexical ? 1 : 0.45}
              />
            </Pressable>

            {hits ? (
              hits.length === 0 ? (
                <Text style={{ color: theme.textTertiary, fontSize: 12, padding: 14 }}>
                  没有命中。
                </Text>
              ) : (
                hits.map((hit) => (
                  <View key={hit.chunk_id} style={styles.hitRow}>
                    <View style={styles.hitMeta}>
                      <Text numberOfLines={1} style={{ color: theme.text, fontSize: 13, flex: 1 }}>
                        {hit.title}
                      </Text>
                      <Text style={{ color: theme.textTertiary, fontSize: 11 }}>
                        #{hit.index} · {hit.score.toFixed(3)}
                        {hit.source ? ` · ${hit.source}` : ''}
                      </Text>
                    </View>
                    <Text style={{ color: theme.textSecondary, fontSize: 12, lineHeight: 18 }}>
                      {hit.text.slice(0, 240)}
                      {hit.text.length > 240 ? '…' : ''}
                    </Text>
                  </View>
                ))
              )
            ) : null}
          </SettingsSection>

          <Pressable onPress={confirmDeleteBase} style={styles.deleteBase}>
            <Text style={{ color: theme.error, fontSize: 14 }}>删除这个知识库</Text>
          </Pressable>
        </>
      ) : null}
    </SettingsPage>
  );
}

/** itemSubtitle 把条目折成一句话状态。 */
export function itemSubtitle(item: KnowledgeItem): string {
  const size = item.size_bytes > 0 ? formatBytes(item.size_bytes) : '';
  const kind = item.item_type === 'note' ? '笔记' : item.item_type === 'text' ? '文本' : '文件';
  let status = '';
  if (item.embedding_error) status = '索引失败';
  else if (item.status !== 'ready') status = item.status;
  else if (item.progress < 100) status = `索引 ${item.progress}%`;
  return [kind, size, status].filter(Boolean).join(' · ');
}

/** formatBytes 是文件大小的简短表示。 */
export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

const styles = StyleSheet.create({
  center: { alignItems: 'center', paddingVertical: 30, paddingHorizontal: 24 },
  itemRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  actionRow: { flexDirection: 'row', gap: 10, flexWrap: 'wrap' },
  noteCard: {
    borderRadius: 12,
    borderWidth: StyleSheet.hairlineWidth,
    padding: 12,
    gap: 10,
  },
  input: {
    borderRadius: 9,
    borderWidth: StyleSheet.hairlineWidth,
    fontSize: 15,
    paddingHorizontal: 12,
    paddingVertical: 10,
  },
  noteInput: { minHeight: 110, textAlignVertical: 'top' },
  noteActions: { flexDirection: 'row', justifyContent: 'flex-end', alignItems: 'center', gap: 14 },
  cancel: { paddingVertical: 8, paddingHorizontal: 6 },
  searchRow: { flexDirection: 'row', alignItems: 'center', gap: 8, padding: 12 },
  searchInput: { flex: 1 },
  searchButton: { padding: 9 },
  toggleRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 14,
    paddingBottom: 12,
  },
  hitRow: {
    paddingHorizontal: 14,
    paddingVertical: 11,
    borderTopWidth: StyleSheet.hairlineWidth,
    borderTopColor: 'rgba(128,128,128,0.25)',
    gap: 6,
  },
  hitMeta: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  deleteBase: { alignItems: 'center', paddingVertical: 22 },
});

import { useEffect, useState } from 'react';
import { Modal, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';

import { collectKnowledgeCitations, referencedKnowledgeCitations } from '@shared/knowledge-citations';
import type { RowPart } from '@shared/history';

import type { KnowledgeChunk } from '../api/types';
import { useAppStore } from '../store/app';
import type { Theme } from '../ui/theme';

/**
 * KnowledgeSources 在回答正文下方渲染「引用来源」列表，点来源打开片段原文弹层。
 *
 * 与桌面 renderKnowledgeSources / Web KnowledgeSources 同语义：只列正文真正引用到、
 * 且有 kb_search 工具结果支撑的片段。解析逻辑在 @shared/knowledge-citations，两端复用；
 * 片段原文走后端 `GET /api/knowledge/chunks/{id}`（与桌面 OpenKnowledgeCitation 同源）。
 */
export function KnowledgeSources({ parts, theme }: { parts: RowPart[]; theme: Theme }) {
  const client = useAppStore((s) => s.client);
  const [active, setActive] = useState<{ id: string; title: string } | null>(null);

  const tools = parts
    .filter((p): p is Extract<RowPart, { kind: 'tool' }> => p.kind === 'tool')
    .map((p) => ({ toolName: p.tool.name, output: p.tool.output }));
  const refs = collectKnowledgeCitations(tools);
  const texts = parts
    .filter((p): p is Extract<RowPart, { kind: 'text' }> => p.kind === 'text')
    .map((p) => p.text);
  const cites = referencedKnowledgeCitations(texts, refs);
  if (cites.length === 0) return null;

  return (
    <View style={styles.wrap}>
      <Text style={[styles.label, { color: theme.textTertiary }]}>引用来源</Text>
      <View style={styles.chips}>
        {cites.map((cite) => (
          <Pressable
            key={cite.id}
            onPress={() => setActive({ id: cite.id, title: cite.title })}
            style={({ pressed }) => [
              styles.chip,
              {
                backgroundColor: theme.fillSecondary,
                borderColor: theme.border,
                // 按压反馈用透明度：不依赖主题 token 的深浅差，任意主题下都可见。
                opacity: pressed ? 0.6 : 1,
              },
            ]}
          >
            <Text numberOfLines={1} style={[styles.chipText, { color: theme.textSecondary }]}>
              {cite.title ? `${cite.num}. ${cite.title}` : String(cite.num)}
            </Text>
          </Pressable>
        ))}
      </View>
      <KnowledgeChunkModal client={client} active={active} onClose={() => setActive(null)} theme={theme} />
    </View>
  );
}

function KnowledgeChunkModal({
  client,
  active,
  onClose,
  theme,
}: {
  client: ReturnType<typeof useAppStore.getState>['client'];
  active: { id: string; title: string } | null;
  onClose: () => void;
  theme: Theme;
}) {
  const [chunk, setChunk] = useState<KnowledgeChunk | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!active || !client) return;
    let cancelled = false;
    setChunk(null);
    setError(null);
    client
      .getKnowledgeChunk(active.id)
      .then((value) => {
        if (cancelled) return;
        if (value) setChunk(value);
        else setError('片段已不存在（资料可能被删除或重建过索引）');
      })
      .catch(() => {
        if (!cancelled) setError('片段已不存在（资料可能被删除或重建过索引）');
      });
    return () => {
      cancelled = true;
    };
  }, [active, client]);

  return (
    <Modal visible={active != null} transparent animationType="fade" onRequestClose={onClose}>
      <Pressable style={styles.overlay} onPress={onClose}>
        <Pressable
          style={[styles.popup, { backgroundColor: theme.container, borderColor: theme.border }]}
          onPress={() => {}}
        >
          <View style={[styles.popupHeader, { borderColor: theme.border }]}>
            <Text numberOfLines={1} style={[styles.popupTitle, { color: theme.text }]}>
              {active?.title || '知识库片段'}
            </Text>
            <Pressable onPress={onClose} hitSlop={10}>
              <Text style={{ color: theme.textSecondary, fontSize: 16 }}>✕</Text>
            </Pressable>
          </View>
          {chunk ? (
            <Text style={[styles.meta, { color: theme.textTertiary }]}>
              {`片段 #${chunk.index} · 字节 ${chunk.char_start}-${chunk.char_end}`}
            </Text>
          ) : null}
          <ScrollView style={styles.popupBody} contentContainerStyle={styles.popupBodyContent}>
            {error ? (
              <Text style={{ color: theme.error, fontSize: 13 }}>{error}</Text>
            ) : chunk ? (
              <Text style={[styles.chunkText, { color: theme.text }]}>{chunk.text}</Text>
            ) : (
              <Text style={{ color: theme.textTertiary, fontSize: 13 }}>加载中…</Text>
            )}
          </ScrollView>
        </Pressable>
      </Pressable>
    </Modal>
  );
}

const styles = StyleSheet.create({
  wrap: {
    marginTop: 6,
    gap: 6,
  },
  label: {
    fontSize: 12,
    fontWeight: '600',
  },
  chips: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: 6,
  },
  chip: {
    maxWidth: 240,
    paddingHorizontal: 8,
    paddingVertical: 2,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 11,
  },
  chipText: {
    fontSize: 12,
  },
  overlay: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
    padding: 20,
    backgroundColor: 'rgba(0,0,0,0.45)',
  },
  popup: {
    width: '100%',
    maxHeight: '78%',
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 14,
    overflow: 'hidden',
  },
  popupHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 12,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  popupTitle: {
    flex: 1,
    minWidth: 0,
    fontSize: 14,
    fontWeight: '600',
  },
  meta: {
    paddingHorizontal: 14,
    paddingTop: 8,
    fontSize: 12,
  },
  popupBody: {
    maxHeight: 420,
  },
  popupBodyContent: {
    paddingHorizontal: 14,
    paddingTop: 8,
    paddingBottom: 14,
  },
  chunkText: {
    fontSize: 13,
    lineHeight: 20,
  },
});

// Composer 触发面板：/、$、@、# 共用一个分组列表。
//
// 面板在输入卡上方按内容高度展开，限高滚动；点击行即应用候选。移动端没有
// 方向键，所以不实现桌面那套 clamp/循环选中，只保留第一行的视觉高亮。

import { File, Folder, MessageSquare, Sparkles, Terminal, X } from 'lucide-react-native';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';

import type { TriggerKind } from '../chat/composer-trigger';
import type { Theme } from './theme';

export type ComposerRowKind = 'app' | 'command' | 'skill' | 'file' | 'folder' | 'session';

export interface ComposerRow {
  key: string;
  kind: ComposerRowKind;
  label: string;
  description?: string;
  tag?: string;
  /** 应用候选时使用的原始值（名称 / 路径 / sessionId）。 */
  value: string;
}

export interface ComposerSection {
  title: string;
  rows: ComposerRow[];
}

export interface ComposerPanelProps {
  kind: TriggerKind;
  query: string;
  sections: ComposerSection[];
  theme: Theme;
  loading?: boolean;
  error?: string | null;
  onSelect: (row: ComposerRow) => void;
  onDismiss: () => void;
}

export function ComposerPanel({
  kind,
  query,
  sections,
  theme,
  loading,
  error,
  onSelect,
  onDismiss,
}: ComposerPanelProps) {
  const total = sections.reduce((sum, section) => sum + section.rows.length, 0);
  return (
    <View
      style={[
        styles.panel,
        { backgroundColor: theme.container, borderColor: theme.border },
      ]}
    >
      <View style={styles.header}>
        <Text style={{ color: theme.textSecondary, fontSize: 12, fontWeight: '600' }}>
          {panelTitle(kind)}
        </Text>
        <View style={{ flex: 1 }} />
        <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 11, maxWidth: 180 }}>
          {query ? `搜索：${query}` : '输入内容以搜索'}
        </Text>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="关闭面板"
          onPress={onDismiss}
          hitSlop={8}
          style={styles.close}
        >
          <X color={theme.textTertiary} size={15} />
        </Pressable>
      </View>

      {loading && total === 0 ? (
        <Text style={{ color: theme.textTertiary, fontSize: 12, padding: 12 }}>正在加载…</Text>
      ) : error && total === 0 ? (
        <Text style={{ color: theme.error, fontSize: 12, padding: 12 }}>{error}</Text>
      ) : total === 0 ? (
        <Text style={{ color: theme.textTertiary, fontSize: 12, padding: 12 }}>
          {emptyText(kind)}
        </Text>
      ) : (
        <ScrollView
          style={styles.list}
          keyboardShouldPersistTaps="handled"
          showsVerticalScrollIndicator={false}
        >
          {sections.map((section) =>
            section.rows.length === 0 ? null : (
              <View key={section.title}>
                <Text style={[styles.sectionTitle, { color: theme.textTertiary }]}>
                  {section.title}
                </Text>
                {section.rows.map((row, index) => (
                  <Pressable
                    key={row.key}
                    accessibilityRole="button"
                    accessibilityLabel={row.label}
                    onPress={() => onSelect(row)}
                    style={({ pressed }) => [
                      styles.row,
                      index > 0 ? { borderTopColor: theme.border, borderTopWidth: StyleSheet.hairlineWidth } : null,
                      { backgroundColor: pressed ? theme.fillSecondary : 'transparent' },
                    ]}
                  >
                    <RowIcon kind={row.kind} theme={theme} />
                    <View style={{ flex: 1, gap: 2 }}>
                      <Text numberOfLines={1} style={{ color: theme.text, fontSize: 14 }}>
                        {row.label}
                      </Text>
                      {row.description ? (
                        <Text
                          numberOfLines={1}
                          style={{ color: theme.textTertiary, fontSize: 11 }}
                        >
                          {row.description}
                        </Text>
                      ) : null}
                    </View>
                    {row.tag ? (
                      <View style={[styles.tag, { borderColor: theme.border }]}>
                        <Text style={{ color: theme.textSecondary, fontSize: 10 }}>{row.tag}</Text>
                      </View>
                    ) : null}
                  </Pressable>
                ))}
              </View>
            ),
          )}
        </ScrollView>
      )}
    </View>
  );
}

function RowIcon({ kind, theme }: { kind: ComposerRowKind; theme: Theme }) {
  switch (kind) {
    case 'skill':
      return <Sparkles color={theme.purple} size={16} />;
    case 'file':
      return <File color={theme.link} size={16} />;
    case 'folder':
      return <Folder color={theme.link} size={16} />;
    case 'session':
      return <MessageSquare color={theme.cyan} size={16} />;
    default:
      return <Terminal color={theme.textSecondary} size={16} />;
  }
}

function panelTitle(kind: TriggerKind): string {
  switch (kind) {
    case 'slash':
      return '命令与技能';
    case 'skill':
      return '技能';
    case 'mention':
      return '文件与对话';
    default:
      return '对话';
  }
}

function emptyText(kind: TriggerKind): string {
  switch (kind) {
    case 'slash':
      return '没有匹配的命令或技能';
    case 'skill':
      return '没有匹配的技能';
    case 'mention':
      return '没有匹配的文件或对话';
    default:
      return '没有匹配的对话';
  }
}

const styles = StyleSheet.create({
  panel: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 14,
    marginBottom: 6,
    overflow: 'hidden',
  },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 12,
    paddingTop: 8,
    paddingBottom: 6,
  },
  close: {
    width: 24,
    height: 24,
    alignItems: 'center',
    justifyContent: 'center',
  },
  list: { maxHeight: 260 },
  sectionTitle: {
    fontSize: 10,
    fontWeight: '600',
    paddingHorizontal: 12,
    paddingTop: 6,
    paddingBottom: 2,
  },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 12,
    paddingVertical: 9,
  },
  tag: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 6,
    paddingHorizontal: 6,
    paddingVertical: 1,
  },
});

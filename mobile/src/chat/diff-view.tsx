// Diff 渲染：逐行着色，纵向限高 + 横向滚动。
//
// 工具卡里限高 320，文件查看器里占满剩余空间；解析逻辑在 diff.ts。

import { useMemo } from 'react';
import { Platform, ScrollView, StyleSheet, Text, View } from 'react-native';

import { parseUnifiedDiff, type DiffLineKind } from '@shared/diff';
import type { Theme } from '../ui/theme';

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

function colorOf(kind: DiffLineKind, theme: Theme): string {
  switch (kind) {
    case 'add':
      return theme.success;
    case 'del':
      return theme.error;
    case 'hunk':
      return theme.link;
    case 'meta':
      return theme.textTertiary;
    default:
      return theme.textSecondary;
  }
}

export function DiffView({
  diff,
  theme,
  maxHeight,
  fontSize = 12,
}: {
  diff: string;
  theme: Theme;
  maxHeight?: number;
  fontSize?: number;
}) {
  const lines = useMemo(() => parseUnifiedDiff(diff), [diff]);
  return (
    <ScrollView
      style={maxHeight ? { maxHeight } : styles.fill}
      nestedScrollEnabled
      showsVerticalScrollIndicator={false}
    >
      <ScrollView horizontal nestedScrollEnabled showsHorizontalScrollIndicator={false}>
        <View style={styles.lines}>
          {lines.map((line, index) => (
            <Text
              key={`${index}:${line.kind}`}
              selectable
              style={{
                fontFamily: MONO,
                fontSize,
                lineHeight: Math.round(fontSize * 1.5),
                color: colorOf(line.kind, theme),
              }}
            >
              {line.text || ' '}
            </Text>
          ))}
        </View>
      </ScrollView>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  fill: { flex: 1 },
  lines: { paddingHorizontal: 10, paddingVertical: 8 },
});

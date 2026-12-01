// Bash / 终端专用工具卡：命令摘要 + ANSI 清理后的逐行输出 + 复制。
//
// 之前 Bash 输出只是通用工具卡里的等宽文本，彩色转义会原样出现，
// 长行只能横向拖。这里改为纵向换行、限高滚动，并给错误/警告着色。

import * as Clipboard from 'expo-clipboard';
import * as Haptics from 'expo-haptics';
import { useMemo, useState } from 'react';
import { Platform, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { ChevronDown, Copy, Terminal } from 'lucide-react-native';

import { bashInfo, bashLines } from './bash';
import { DiffView } from './diff-view';
import { isUnifiedDiffText } from './diff';
import type { ToolView } from './history';
import type { Theme } from '../ui/theme';

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

export function BashCard({ tool, theme }: { tool: ToolView; theme: Theme }) {
  const [open, setOpen] = useState(false);
  const info = useMemo(() => bashInfo(tool.input), [tool.input]);
  const lines = useMemo(() => bashLines(tool.output), [tool.output]);
  const failed = tool.status === 'error' || tool.isError;
  const running = tool.status === 'running' || (!tool.output && !failed);
  const label = running ? '运行中' : failed ? '失败' : '完成';
  const color = failed ? theme.error : running ? theme.textTertiary : theme.success;

  const copy = () => {
    if (!tool.output) return;
    void Clipboard.setStringAsync(tool.output).then(() =>
      Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light),
    );
  };

  return (
    <View style={[styles.card, { backgroundColor: theme.fillSecondary, borderColor: theme.border }]}>
      <Pressable style={styles.head} onPress={() => setOpen((v) => !v)}>
        <Terminal color={theme.textSecondary} size={13} />
        <View style={styles.headBody}>
          <Text numberOfLines={1} style={[styles.command, { color: theme.text }]}>
            {info.command ? `$ ${info.command}` : tool.name}
          </Text>
          {info.description ? (
            <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 11 }}>
              {info.description}
            </Text>
          ) : null}
        </View>
        <Text style={{ color, fontSize: 12 }}>{label}</Text>
        <ChevronDown
          color={theme.textTertiary}
          size={14}
          style={{ transform: [{ rotate: open ? '180deg' : '0deg' }] }}
        />
      </Pressable>
      {open ? (
        <View style={[styles.body, { borderTopColor: theme.border }]}>
          {info.cwd ? (
            <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 11, fontFamily: MONO }}>
              cwd: {info.cwd}
            </Text>
          ) : null}
          <View style={styles.outputHead}>
            <Text style={{ color: theme.textTertiary, fontSize: 11 }}>输出</Text>
            <Pressable onPress={copy} hitSlop={8} style={styles.copy}>
              <Copy color={theme.textTertiary} size={12} />
              <Text style={{ color: theme.textSecondary, fontSize: 11 }}>复制</Text>
            </Pressable>
          </View>
          {isUnifiedDiffText(tool.output, tool.name) ? (
            <DiffView diff={tool.output} theme={theme} maxHeight={320} fontSize={11} />
          ) : lines.length ? (
            <ScrollView style={styles.outputScroll} nestedScrollEnabled showsVerticalScrollIndicator={false}>
              {lines.map((line, index) => (
                <Text
                  key={`${index}:${line.kind}`}
                  selectable
                  style={{
                    fontFamily: MONO,
                    fontSize: 11,
                    lineHeight: 17,
                    color:
                      line.kind === 'error'
                        ? theme.error
                        : line.kind === 'warning'
                          ? theme.warning
                          : line.kind === 'command'
                            ? theme.link
                            : theme.textSecondary,
                  }}
                >
                  {line.text || ' '}
                </Text>
              ))}
            </ScrollView>
          ) : (
            <Text style={{ color: theme.textTertiary, fontSize: 12 }}>没有输出</Text>
          )}
        </View>
      ) : null}
    </View>
  );
}

const styles = StyleSheet.create({
  card: { borderWidth: StyleSheet.hairlineWidth, borderRadius: 8, overflow: 'hidden' },
  head: { flexDirection: 'row', alignItems: 'center', gap: 8, paddingHorizontal: 10, paddingVertical: 8 },
  headBody: { flex: 1, gap: 2 },
  command: { fontSize: 12, fontFamily: MONO },
  body: { borderTopWidth: StyleSheet.hairlineWidth, padding: 10, gap: 6 },
  outputHead: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  copy: { flexDirection: 'row', alignItems: 'center', gap: 4 },
  outputScroll: { maxHeight: 320 },
});

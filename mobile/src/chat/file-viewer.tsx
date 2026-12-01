// 工作区文件 / Diff 查看器：变更文件行、工具卡文件按钮与 Markdown 本地链接共用。

import * as Clipboard from 'expo-clipboard';
import * as Haptics from 'expo-haptics';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ActivityIndicator,
  Modal,
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
} from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { X } from 'lucide-react-native';

import { DiffView } from './diff-view';
import { colorFor } from './markdown';
import { highlightCode } from './highlight';
import type { GitDiffResponse, WorkspaceFileResponse } from '../api/types';
import { useAppStore } from '../store/app';
import type { Theme } from '../ui/theme';

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

export type FileViewerTab = 'diff' | 'file';

export function FileViewer({
  visible,
  sessionId,
  path,
  initialTab = 'file',
  theme,
  onClose,
}: {
  visible: boolean;
  sessionId: string;
  path: string;
  initialTab?: FileViewerTab;
  theme: Theme;
  onClose: () => void;
}) {
  const client = useAppStore((s) => s.client);
  const [tab, setTab] = useState<FileViewerTab>(initialTab);
  const [diff, setDiff] = useState<GitDiffResponse | null>(null);
  const [file, setFile] = useState<WorkspaceFileResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(
    async (next: FileViewerTab) => {
      if (!client || !sessionId || !path) return;
      setLoading(true);
      setError(null);
      try {
        if (next === 'diff') {
          setDiff(await client.getGitDiff(sessionId, path));
        } else {
          setFile(await client.getWorkspaceFile(sessionId, path));
        }
      } catch (e) {
        const message = e instanceof Error ? e.message : String(e);
        setError(
          message.includes('不是 git 仓库')
            ? '当前工作区不是 Git 仓库，无法查看 Diff'
            : message,
        );
      } finally {
        setLoading(false);
      }
    },
    [client, path, sessionId],
  );

  useEffect(() => {
    if (!visible) return;
    setTab(initialTab);
    setDiff(null);
    setFile(null);
    setError(null);
    void load(initialTab);
  }, [visible, path, initialTab, load]);

  const selectTab = (next: FileViewerTab) => {
    if (next === tab) return;
    setTab(next);
    if (next === 'diff' && !diff) void load('diff');
    if (next === 'file' && !file) void load('file');
  };

  const code = file?.content ?? '';
  const spans = useMemo(() => highlightCode(code, extensionOf(path)), [code, path]);

  const copy = async () => {
    const text = tab === 'diff' ? diff?.diff ?? '' : code;
    if (!text) return;
    await Clipboard.setStringAsync(text);
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light);
  };

  return (
    <Modal visible={visible} transparent animationType="slide" onRequestClose={onClose}>
      <View style={[styles.root, { backgroundColor: theme.layout }]}>
        <SafeAreaView style={styles.safe} edges={['top', 'bottom']}>
          <View style={[styles.header, { borderBottomColor: theme.border }]}>
            <View style={styles.flex}>
              <Text numberOfLines={1} style={{ color: theme.text, fontSize: 15, fontWeight: '600' }}>
                {baseName(path)}
              </Text>
              <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 11 }}>
                {path}
              </Text>
            </View>
            <Pressable onPress={() => void copy()} hitSlop={8} style={styles.action}>
              <Text style={{ color: theme.textSecondary, fontSize: 13 }}>复制</Text>
            </Pressable>
            <Pressable onPress={onClose} hitSlop={10} style={styles.action} accessibilityLabel="关闭">
              <X color={theme.textSecondary} size={20} />
            </Pressable>
          </View>

          <View style={styles.tabs}>
            {(['diff', 'file'] as const).map((item) => {
              const active = tab === item;
              return (
                <Pressable
                  key={item}
                  onPress={() => selectTab(item)}
                  style={[
                    styles.tab,
                    {
                      borderColor: active ? theme.primary : theme.border,
                      backgroundColor: active ? theme.fillSecondary : 'transparent',
                    },
                  ]}
                >
                  <Text style={{ color: active ? theme.primary : theme.textSecondary, fontSize: 12 }}>
                    {item === 'diff' ? 'Diff' : '文件'}
                  </Text>
                </Pressable>
              );
            })}
          </View>

          {loading ? (
            <View style={styles.center}>
              <ActivityIndicator color={theme.textTertiary} />
            </View>
          ) : error ? (
            <View style={styles.center}>
              <Text style={{ color: theme.error, fontSize: 13, textAlign: 'center' }}>{error}</Text>
            </View>
          ) : tab === 'diff' ? (
            diff?.diff ? (
              <DiffView diff={diff.diff} theme={theme} fontSize={12} />
            ) : (
              <View style={styles.center}>
                <Text style={{ color: theme.textTertiary, fontSize: 13 }}>没有未提交的 diff</Text>
              </View>
            )
          ) : (
            <ScrollView style={styles.flex} nestedScrollEnabled>
              {file?.truncated ? (
                <Text style={{ color: theme.warning, fontSize: 11, paddingHorizontal: 12, paddingTop: 8 }}>
                  文件超过 2MB，仅显示前 2MB
                </Text>
              ) : null}
              <ScrollView horizontal nestedScrollEnabled showsHorizontalScrollIndicator={false}>
                <Text
                  selectable
                  style={[
                    styles.code,
                    { color: theme.text, fontSize: 12, lineHeight: 18 },
                  ]}
                >
                  {spans.map((span, index) => (
                    <Text key={index} style={{ color: colorFor(span.cls, theme) }}>
                      {span.text}
                    </Text>
                  ))}
                </Text>
              </ScrollView>
            </ScrollView>
          )}
        </SafeAreaView>
      </View>
    </Modal>
  );
}

function baseName(path: string): string {
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts.length ? parts[parts.length - 1] : path;
}

function extensionOf(path: string): string {
  const name = baseName(path);
  const idx = name.lastIndexOf('.');
  return idx >= 0 ? name.slice(idx + 1) : '';
}

const styles = StyleSheet.create({
  root: { flex: 1 },
  safe: { flex: 1 },
  flex: { flex: 1 },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 12,
    height: 56,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  action: { paddingHorizontal: 4, paddingVertical: 6 },
  tabs: { flexDirection: 'row', gap: 8, paddingHorizontal: 12, paddingVertical: 8 },
  tab: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 999,
    paddingHorizontal: 12,
    paddingVertical: 5,
  },
  center: { flex: 1, alignItems: 'center', justifyContent: 'center', padding: 24 },
  code: { fontFamily: MONO, padding: 12, minWidth: '100%' },
});

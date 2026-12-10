// 目录浏览面板：选「电脑上的文件夹」（新建项目用）。
//
// 数据来自桌面接口 GET /api/fs/dirs（只返回子目录）。为什么不复用 @ 提及的
// /api/workspace/files：那组接口把路径锁死在工作区内，而新建项目恰恰要选
// 工作区之外的目录。
//
// 这里只做内容，不带 Modal：宿主（CreateProjectSheet）已经是一个 Modal，
// 再叠一个透明 Modal 在部分机型上会出层级/动画问题。宿主切换「表单 / 浏览」
// 两种内容即可。

import { useCallback, useEffect, useRef, useState } from 'react';
import {
  ActivityIndicator,
  FlatList,
  Pressable,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import { ArrowUp, ChevronRight, Eye, EyeOff, Folder, X } from 'lucide-react-native';

import type { Client } from '../api/client';
import { APIError } from '../api/client';
import type { FsDirEntry } from '../api/types';
import {
  abbreviateHome,
  canGoUp,
  expandHome,
  parentDirectory,
} from '../chat/directory-path';
import type { Theme } from './theme';

export interface DirectoryPickerPanelProps {
  /** 面板打开期间为 true：由它触发首次加载与重置。 */
  visible: boolean;
  client: Client | null;
  theme: Theme;
  /** 起始路径（留空时桌面从家目录起步）。 */
  initialPath?: string;
  selectLabel: string;
  onCancel: () => void;
  onSelect: (path: string) => void;
}

export function DirectoryPickerPanel({
  visible,
  client,
  theme,
  initialPath,
  selectLabel,
  onCancel,
  onSelect,
}: DirectoryPickerPanelProps) {
  const [path, setPath] = useState('');
  const [parent, setParent] = useState('');
  const [home, setHome] = useState('');
  const [entries, setEntries] = useState<FsDirEntry[]>([]);
  const [input, setInput] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [showHidden, setShowHidden] = useState(false);
  // 请求序号：快速换目录时，早发出的请求可能后返回，迟到结果不能覆盖当前目录。
  const reqRef = useRef(0);

  const load = useCallback(
    async (target: string, hidden: boolean) => {
      if (!client) {
        setError('未连接电脑');
        return;
      }
      const id = ++reqRef.current;
      setLoading(true);
      setError(null);
      try {
        const res = await client.listDirectories({ path: target, hidden });
        if (id !== reqRef.current) return;
        setPath(res.path);
        setParent(res.parent || parentDirectory(res.path));
        setHome(res.home);
        setEntries(res.entries ?? []);
        setInput(abbreviateHome(res.path || target, res.home));
      } catch (e) {
        if (id !== reqRef.current) return;
        const msg = e instanceof APIError ? e.message : '无法读取该目录';
        setError(msg);
      } finally {
        if (id === reqRef.current) setLoading(false);
      }
    },
    [client],
  );

  // 每次打开都重置并从起始路径加载；关闭时作废在途请求。
  useEffect(() => {
    if (!visible) {
      reqRef.current += 1;
      return;
    }
    setEntries([]);
    setError(null);
    setShowHidden(false);
    setPath('');
    setParent('');
    setInput('');
    void load(initialPath?.trim() ?? '', false);
    // initialPath 只在打开那一刻有意义，切换目录不该重新触发首次加载。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visible]);

  const submitInput = () => {
    const expanded = expandHome(input, home).trim();
    if (!expanded) return;
    void load(expanded, showHidden);
  };

  const goUp = () => {
    const up = parent || parentDirectory(path);
    if (up) void load(up, showHidden);
  };

  const goHome = () => {
    if (home) void load(home, showHidden);
  };

  const toggleHidden = () => {
    const next = !showHidden;
    setShowHidden(next);
    void load(path || home, next);
  };

  const confirm = () => {
    if (!path || loading) return;
    onSelect(path);
  };

  const displayPath = abbreviateHome(path, home);
  const upAllowed = Boolean(parent || canGoUp(path));

  return (
    <View style={styles.root}>
      <View style={styles.header}>
        <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>选择文件夹</Text>
        <View style={styles.headerActions}>
          <Pressable
            onPress={toggleHidden}
            style={styles.iconButton}
            accessibilityLabel={showHidden ? '隐藏隐藏目录' : '显示隐藏目录'}
          >
            {showHidden ? (
              <Eye color={theme.textSecondary} size={18} />
            ) : (
              <EyeOff color={theme.textTertiary} size={18} />
            )}
          </Pressable>
          <Pressable onPress={onCancel} style={styles.iconButton} accessibilityLabel="关闭">
            <X color={theme.textSecondary} size={18} />
          </Pressable>
        </View>
      </View>

      <View style={styles.pathRow}>
        <TextInput
          value={input}
          onChangeText={setInput}
          onSubmitEditing={submitInput}
          placeholder="电脑上的目录，可输入 ~ 或绝对路径"
          placeholderTextColor={theme.textTertiary}
          autoCapitalize="none"
          autoCorrect={false}
          returnKeyType="go"
          style={[
            styles.pathInput,
            { color: theme.text, backgroundColor: theme.fillSecondary, borderColor: theme.border },
          ]}
        />
        <Pressable
          onPress={submitInput}
          style={({ pressed }) => [
            styles.goButton,
            { borderColor: theme.border, opacity: pressed ? 0.7 : 1 },
          ]}
        >
          <Text style={{ color: theme.text, fontSize: 14 }}>进入</Text>
        </Pressable>
      </View>

      <View style={styles.toolbar}>
        <Pressable
          onPress={goUp}
          disabled={!upAllowed}
          style={({ pressed }) => [
            styles.chip,
            { borderColor: theme.border, opacity: !upAllowed ? 0.35 : pressed ? 0.7 : 1 },
          ]}
        >
          <ArrowUp color={theme.textSecondary} size={14} />
          <Text style={{ color: theme.textSecondary, fontSize: 13 }}>上一级</Text>
        </Pressable>
        {home ? (
          <Pressable
            onPress={goHome}
            style={({ pressed }) => [
              styles.chip,
              { borderColor: theme.border, opacity: pressed ? 0.7 : 1 },
            ]}
          >
            <Text style={{ color: theme.textSecondary, fontSize: 13 }}>家目录</Text>
          </Pressable>
        ) : null}
        <View style={styles.flex} />
        <Text numberOfLines={1} style={[styles.currentPath, { color: theme.textTertiary }]}>
          {displayPath}
        </Text>
      </View>

      <View style={[styles.listBox, { borderColor: theme.border }]}>
        {loading ? (
          <View style={styles.center}>
            <ActivityIndicator color={theme.textTertiary} />
          </View>
        ) : error ? (
          <View style={styles.center}>
            <Text style={{ color: theme.error, fontSize: 13, textAlign: 'center' }}>{error}</Text>
          </View>
        ) : (
          <FlatList
            data={entries}
            keyExtractor={(item) => item.path}
            keyboardShouldPersistTaps="handled"
            renderItem={({ item }) => (
              <Pressable
                onPress={() => void load(item.path, showHidden)}
                style={({ pressed }) => [
                  styles.row,
                  { backgroundColor: pressed ? theme.fillSecondary : 'transparent' },
                ]}
              >
                <Folder color={theme.textTertiary} size={16} />
                <Text numberOfLines={1} style={{ color: theme.text, fontSize: 14, flex: 1 }}>
                  {item.name}
                </Text>
                <ChevronRight color={theme.textTertiary} size={16} />
              </Pressable>
            )}
            ListEmptyComponent={
              <View style={styles.center}>
                <Text style={{ color: theme.textTertiary, fontSize: 13 }}>
                  没有子文件夹。可以直接点「{selectLabel}」选当前目录。
                </Text>
              </View>
            }
          />
        )}
      </View>

      <View style={styles.buttons}>
        <Pressable
          onPress={onCancel}
          style={({ pressed }) => [
            styles.button,
            { borderColor: theme.border, opacity: pressed ? 0.7 : 1 },
          ]}
        >
          <Text style={{ color: theme.textSecondary, fontSize: 15 }}>取消</Text>
        </Pressable>
        <Pressable
          onPress={confirm}
          disabled={!path || loading}
          style={({ pressed }) => [
            styles.button,
            {
              backgroundColor: theme.primary,
              borderColor: theme.primary,
              opacity: !path || loading ? 0.4 : pressed ? 0.8 : 1,
            },
          ]}
        >
          <Text
            numberOfLines={1}
            style={{ color: theme.onPrimary, fontSize: 15, fontWeight: '600' }}
          >
            {selectLabel}
          </Text>
        </Pressable>
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  root: { gap: 10 },
  flex: { flex: 1 },
  header: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  headerActions: { flexDirection: 'row', alignItems: 'center', gap: 2 },
  iconButton: { width: 34, height: 34, alignItems: 'center', justifyContent: 'center' },
  pathRow: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  pathInput: {
    flex: 1,
    minHeight: 44,
    maxHeight: 44,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 12,
    fontSize: 14,
  },
  goButton: {
    minHeight: 44,
    paddingHorizontal: 14,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
  },
  toolbar: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  chip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 4,
    paddingHorizontal: 10,
    paddingVertical: 5,
    borderRadius: 8,
    borderWidth: StyleSheet.hairlineWidth,
  },
  currentPath: { fontSize: 12, maxWidth: '45%' },
  listBox: {
    minHeight: 160,
    maxHeight: 300,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  center: { flex: 1, minHeight: 100, alignItems: 'center', justifyContent: 'center', padding: 16 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 12,
    paddingVertical: 12,
  },
  buttons: { flexDirection: 'row', gap: 10 },
  button: {
    flex: 1,
    minHeight: 44,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
    paddingHorizontal: 8,
  },
});

// 通用底部菜单与文本输入弹窗。
//
// 手机端没有桌面那种右键菜单：长按/「⋯」统一弹出 ActionSheet。
// 只做两件事（菜单项、单行输入），具体动作由调用方执行。

import { useEffect, useState, type ReactNode } from 'react';
import {
  FlatList,
  Modal,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { Check, FolderOpen, X } from 'lucide-react-native';

import type { Client } from '../api/client';
import { directoryBaseName } from '../chat/directory-path';
import { DirectoryPickerPanel } from './directory-picker';
import type { Theme } from './theme';
import { floatingRadiusOverrides, useSheetLayout } from './sheet-layout';
import { SHEET_MAX_WIDTH } from './breakpoints';

export interface MenuAction {
  key: string;
  label: string;
  danger?: boolean;
  /** 可选第二行说明（权限档位等需要解释后果的菜单）。 */
  description?: string;
  /** 当前选中项：右侧显示对勾。 */
  selected?: boolean;
  /** 在这一项前画一条分隔线（计划开关与权限档位是两组语义）。 */
  dividerBefore?: boolean;
}

export function MenuSheet({
  visible,
  title,
  actions,
  theme,
  onClose,
  onSelect,
}: {
  visible: boolean;
  title?: string;
  actions: MenuAction[];
  theme: Theme;
  onClose: () => void;
  onSelect: (key: string) => void;
}) {
  const insets = useSafeAreaInsets();
  const layout = useSheetLayout();
  return (
    <Modal visible={visible} transparent animationType="slide" onRequestClose={onClose}>
      <View style={layout.backdrop}>
        <Pressable style={StyleSheet.absoluteFill} onPress={onClose} accessibilityLabel="关闭" />
        <View
          style={[
            styles.sheet,
            layout.sheet,
            layout.floating && floatingRadiusOverrides.sheet,
            {
              backgroundColor: theme.container,
              borderColor: theme.border,
              // 浮卡不在屏幕边缘上，手势条不再压住内容，避免多出无意义的底部留白。
              paddingBottom: layout.floating ? 12 : Math.max(insets.bottom, 12) + 8,
            },
          ]}
        >
          <View style={styles.header}>
            <Text numberOfLines={1} style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>
              {title ?? '操作'}
            </Text>
            <Pressable onPress={onClose} style={styles.closeButton} accessibilityLabel="关闭">
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>
          <FlatList
            data={actions}
            keyExtractor={(item) => item.key}
            style={styles.list}
            renderItem={({ item }) => (
              <>
                {item.dividerBefore ? (
                  <View style={[styles.menuDivider, { backgroundColor: theme.border }]} />
                ) : null}
                <Pressable
                  onPress={() => onSelect(item.key)}
                  style={({ pressed }) => [
                    styles.row,
                    {
                      borderColor: theme.border,
                      backgroundColor: pressed ? theme.fillSecondary : 'transparent',
                    },
                  ]}
                >
                  <View style={styles.rowBody}>
                    <Text style={{ color: item.danger ? theme.error : theme.text, fontSize: 15 }}>
                      {item.label}
                    </Text>
                    {item.description ? (
                      <Text style={{ color: theme.textTertiary, fontSize: 12, marginTop: 2 }}>
                        {item.description}
                      </Text>
                    ) : null}
                  </View>
                  {item.selected ? <Check color={theme.textSecondary} size={16} /> : null}
                </Pressable>
              </>
            )}
          />
        </View>
      </View>
    </Modal>
  );
}

/**
 * InfoSheet 是只读信息的底部面板（上下文容量等）。
 *
 * 与 MenuSheet 分开：菜单是「点一项就执行」，信息面板的交互只有关闭；
 * 后续待办/修改记录/子智能体悬浮框也可以复用这个外壳。
 */
export function InfoSheet({
  visible,
  title,
  theme,
  onClose,
  children,
}: {
  visible: boolean;
  title: string;
  theme: Theme;
  onClose: () => void;
  children: ReactNode;
}) {
  const insets = useSafeAreaInsets();
  const layout = useSheetLayout();
  return (
    <Modal visible={visible} transparent animationType="slide" onRequestClose={onClose}>
      <View style={layout.backdrop}>
        <Pressable style={StyleSheet.absoluteFill} onPress={onClose} accessibilityLabel="关闭" />
        <View
          style={[
            styles.sheet,
            layout.sheet,
            layout.floating && floatingRadiusOverrides.sheet,
            {
              backgroundColor: theme.container,
              borderColor: theme.border,
              paddingBottom: layout.floating ? 12 : Math.max(insets.bottom, 12) + 8,
            },
          ]}
        >
          <View style={styles.header}>
            <Text numberOfLines={1} style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>
              {title}
            </Text>
            <Pressable onPress={onClose} style={styles.closeButton} accessibilityLabel="关闭">
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>
          {/* 内容可能超过 70% 高度（子智能体/文件列表），必须可滚动，
              否则末尾条目会被容器裁掉且无法查看。 */}
          <ScrollView
            showsVerticalScrollIndicator={false}
            style={styles.sheetScroll}
            contentContainerStyle={styles.sheetBody}
          >
            {children}
          </ScrollView>
        </View>
      </View>
    </Modal>
  );
}

export function PromptSheet({
  visible,
  title,
  placeholder,
  initial,
  theme,
  onCancel,
  onSubmit,
}: {
  visible: boolean;
  title: string;
  placeholder?: string;
  initial: string;
  theme: Theme;
  onCancel: () => void;
  onSubmit: (text: string) => void;
}) {
  const insets = useSafeAreaInsets();
  const layout = useSheetLayout();
  const [text, setText] = useState(initial);

  // 每次打开用最新初值（同一弹窗会被不同行复用）。
  useEffect(() => {
    if (visible) setText(initial);
  }, [visible, initial]);

  return (
    <Modal visible={visible} transparent animationType="fade" onRequestClose={onCancel}>
      <View style={styles.backdropCenter}>
        <Pressable style={StyleSheet.absoluteFill} onPress={onCancel} accessibilityLabel="关闭" />
        <View
          style={[
            styles.dialog,
            {
              backgroundColor: theme.container,
              borderColor: theme.border,
              marginBottom: layout.floating ? 0 : Math.max(insets.bottom, 12),
              // 居中对话框永远不需要横贯平板：限宽后仍居中，长文本换行更自然。
              width: '100%',
              maxWidth: SHEET_MAX_WIDTH,
            },
          ]}
        >
          <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>{title}</Text>
          <TextInput
            value={text}
            onChangeText={setText}
            placeholder={placeholder}
            placeholderTextColor={theme.textTertiary}
            multiline
            autoFocus
            style={[styles.input, { color: theme.text, backgroundColor: theme.fillSecondary }]}
          />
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
              onPress={() => onSubmit(text.trim())}
              disabled={!text.trim()}
              style={({ pressed }) => [
                styles.button,
                {
                  backgroundColor: theme.primary,
                  borderColor: theme.primary,
                  opacity: !text.trim() ? 0.4 : pressed ? 0.8 : 1,
                },
              ]}
            >
              <Text style={{ color: theme.onPrimary, fontSize: 15, fontWeight: '600' }}>保存</Text>
            </Pressable>
          </View>
        </View>
      </View>
    </Modal>
  );
}

/**
 * CreateProjectSheet 新建项目：名称必填，路径选填。
 *
 * 路径是**电脑上的目录**（不是手机目录）。桌面在运行时可以点「浏览」调起
 * 目录浏览器（GET /api/fs/dirs）逐级挑选，选中后自动补项目名称；旧桌面
 * 没有这条接口时仍可手填，或留空让服务端使用当前工作区。
 */
export function CreateProjectSheet({
  visible,
  theme,
  client,
  submitting,
  onCancel,
  onSubmit,
}: {
  visible: boolean;
  theme: Theme;
  /** 目前连着的桌面；为空时「浏览」不可用，只能手填。 */
  client?: Client | null;
  submitting?: boolean;
  onCancel: () => void;
  onSubmit: (input: { name: string; path: string }) => void;
}) {
  const insets = useSafeAreaInsets();
  const [name, setName] = useState('');
  const [path, setPath] = useState('');
  const [browsing, setBrowsing] = useState(false);

  useEffect(() => {
    if (visible) {
      setName('');
      setPath('');
      setBrowsing(false);
    }
  }, [visible]);

  return (
    <Modal visible={visible} transparent animationType="fade" onRequestClose={onCancel}>
      <View style={styles.backdropCenter}>
        <Pressable style={StyleSheet.absoluteFill} onPress={onCancel} accessibilityLabel="关闭" />
        <View
          style={[
            styles.dialog,
            {
              backgroundColor: theme.container,
              borderColor: theme.border,
              marginBottom: Math.max(insets.bottom, 12),
            },
          ]}
        >
          {browsing ? (
            <DirectoryPickerPanel
              visible={browsing}
              client={client ?? null}
              theme={theme}
              initialPath={path}
              selectLabel="选择此文件夹"
              onCancel={() => setBrowsing(false)}
              onSelect={(chosen) => {
                setPath(chosen);
                setBrowsing(false);
                // 名称为空时用最后一级目录名预填，和桌面「名称为空取目录名」一致。
                if (!name.trim()) setName(directoryBaseName(chosen));
              }}
            />
          ) : (
            <>
              <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>新建项目</Text>
              <TextInput
                value={name}
                onChangeText={setName}
                placeholder="项目名称（例如 CoFellow）"
                placeholderTextColor={theme.textTertiary}
                autoFocus
                style={[
                  styles.input,
                  styles.singleLineInput,
                  { color: theme.text, backgroundColor: theme.fillSecondary },
                ]}
              />
              <View style={styles.pathRow}>
                <TextInput
                  value={path}
                  onChangeText={setPath}
                  placeholder="电脑上的目录（可留空）"
                  placeholderTextColor={theme.textTertiary}
                  autoCapitalize="none"
                  autoCorrect={false}
                  style={[
                    styles.input,
                    styles.singleLineInput,
                    styles.pathInputFlex,
                    { color: theme.text, backgroundColor: theme.fillSecondary },
                  ]}
                />
                <Pressable
                  onPress={() => setBrowsing(true)}
                  disabled={!client}
                  accessibilityLabel="浏览电脑文件夹"
                  style={({ pressed }) => [
                    styles.browseButton,
                    {
                      borderColor: theme.border,
                      opacity: !client ? 0.4 : pressed ? 0.7 : 1,
                    },
                  ]}
                >
                  <FolderOpen color={theme.textSecondary} size={16} />
                  <Text style={{ color: theme.textSecondary, fontSize: 14 }}>浏览</Text>
                </Pressable>
              </View>
              <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17 }}>
                路径是电脑上的目录；留空时使用桌面当前工作区。目录不存在会自动创建。
              </Text>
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
                  onPress={() => onSubmit({ name: name.trim(), path: path.trim() })}
                  disabled={!name.trim() || submitting}
                  style={({ pressed }) => [
                    styles.button,
                    {
                      backgroundColor: theme.primary,
                      borderColor: theme.primary,
                      opacity: !name.trim() || submitting ? 0.4 : pressed ? 0.8 : 1,
                    },
                  ]}
                >
                  <Text style={{ color: theme.onPrimary, fontSize: 15, fontWeight: '600' }}>
                    {submitting ? '创建中…' : '创建'}
                  </Text>
                </Pressable>
              </View>
            </>
          )}
        </View>
      </View>
    </Modal>
  );
}

const styles = StyleSheet.create({
  backdrop: { flex: 1, justifyContent: 'flex-end', backgroundColor: 'rgba(0,0,0,0.45)' },
  backdropCenter: {
    flex: 1,
    justifyContent: 'flex-end',
    backgroundColor: 'rgba(0,0,0,0.45)',
    paddingHorizontal: 16,
  },
  sheet: {
    maxHeight: '70%',
    borderTopLeftRadius: 16,
    borderTopRightRadius: 16,
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 14,
    paddingTop: 12,
    gap: 10,
  },
  // 滚动容器必须能收缩，否则内容过长会顶破 70% 高度上限而不是滚动。
  sheetScroll: { flexShrink: 1 },
  // 滚动内容沿用外层 10 的纵向间距。
  sheetBody: { gap: 10 },
  header: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  closeButton: { width: 32, height: 32, alignItems: 'center', justifyContent: 'center' },
  list: { maxHeight: 360 },
  menuDivider: { height: StyleSheet.hairlineWidth, marginVertical: 4 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    paddingHorizontal: 14,
    paddingVertical: 12,
    marginBottom: 6,
  },
  rowBody: { flex: 1 },
  dialog: {
    borderRadius: 14,
    borderWidth: StyleSheet.hairlineWidth,
    padding: 16,
    gap: 12,
    marginHorizontal: 8,
    // 目录浏览器比表单高：限制整卡高度，避免小屏上顶出屏幕。
    maxHeight: '92%',
  },
  input: {
    minHeight: 88,
    maxHeight: 200,
    borderRadius: 10,
    paddingHorizontal: 12,
    paddingVertical: 10,
    fontSize: 15,
    textAlignVertical: 'top',
  },
  singleLineInput: { minHeight: 44, maxHeight: 44, textAlignVertical: 'center' },
  // 路径输入与「浏览」按钮同排：按钮固定宽度，输入占满剩余。
  pathRow: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  pathInputFlex: { flex: 1 },
  browseButton: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 5,
    minHeight: 44,
    paddingHorizontal: 12,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
  },
  buttons: { flexDirection: 'row', gap: 10 },
  button: {
    flex: 1,
    minHeight: 44,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
  },
});
